package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestMetricsAPI_PublicAdminAndTokenPush(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(filepath.Join(dir, "keys.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetAdmin("senha-admin-123"); err != nil {
		t.Fatal(err)
	}
	crm, err := OpenCRMStore(filepath.Join(dir, "crm.json"))
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := OpenMetricsStore(filepath.Join(dir, "metrics.json"))
	if err != nil {
		t.Fatal(err)
	}

	hub := &Hub{rooms: map[string]map[string]*peer{}}
	ts := httptest.NewServer(buildFullMuxWithMetrics(store, hub, crm, metrics, "5521999990000"))
	defer ts.Close()

	// 1. Endpoint público já nasce com tapin e publiquei + CORS liberado para domínios do Victor
	req, _ := http.NewRequest("GET", ts.URL+"/api/public/projects/tapin/stats", nil)
	req.Header.Set("Origin", "https://comtapin.publiquei.online")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET public tapin = %v %d", err, resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "https://comtapin.publiquei.online" {
		t.Fatalf("CORS esperado para comtapin.publiquei.online, obtido %q", got)
	}
	var pub ProjectMetrics
	_ = json.NewDecoder(resp.Body).Decode(&pub)
	resp.Body.Close()
	if pub.Slug != "tapin" || pub.FounderGoal != 10 {
		t.Fatalf("seed tapin inesperado: %+v", pub)
	}

	// Origem desconhecida não recebe Access-Control-Allow-Origin
	reqBad, _ := http.NewRequest("GET", ts.URL+"/api/public/stats", nil)
	reqBad.Header.Set("Origin", "https://evil.example")
	respBad, _ := http.DefaultClient.Do(reqBad)
	if got := respBad.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("CORS não deveria liberar origem externa, obtido %q", got)
	}
	respBad.Body.Close()

	// 2. Push sem token é bloqueado com 401
	pushNoTok, _ := http.Post(ts.URL+"/api/metrics/tapin", "application/json", bytes.NewReader([]byte(`{"subscribers":1}`)))
	if pushNoTok.StatusCode != 401 {
		t.Fatalf("push sem token esperado 401, obtido %d", pushNoTok.StatusCode)
	}
	pushNoTok.Body.Close()

	// 3. Admin loga, cria um 3º projeto genérico e rotaciona token do TapIn
	jar, _ := cookiejar.New(nil)
	ac := &http.Client{Jar: jar}
	loginBody, _ := json.Marshal(map[string]string{"password": "senha-admin-123"})
	r, err := ac.Post(ts.URL+"/reuniao/admin/api/login", "application/json", bytes.NewReader(loginBody))
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("login admin falhou: %v %d", err, r.StatusCode)
	}
	r.Body.Close()

	// Cria projeto novo genérico "radar"
	putBody, _ := json.Marshal(map[string]any{
		"name":        "Radar Local",
		"public":      true,
		"subscribers": 3,
		"founderGoal": 20,
		"unitLabel":   "usuários",
	})
	putReq, _ := http.NewRequest("PUT", ts.URL+"/tapin/admin/api/metrics/radar", bytes.NewReader(putBody))
	putReq.Header.Set("Content-Type", "application/json")
	r, err = ac.Do(putReq)
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("PUT metrics/radar falhou: %v %d", err, r.StatusCode)
	}
	r.Body.Close()

	// Gera token Bearer para tapin
	r, err = ac.Post(ts.URL+"/tapin/admin/api/metrics/tapin/token", "application/json", nil)
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("POST token tapin falhou: %v %d", err, r.StatusCode)
	}
	var tokResp struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(r.Body).Decode(&tokResp)
	r.Body.Close()
	if tokResp.Token == "" {
		t.Fatal("token vazio retornado")
	}

	// 4. API externa do TapIn envia deltaSubscribers +1 com Bearer token
	pushReq, _ := http.NewRequest("POST", ts.URL+"/api/metrics/tapin", bytes.NewReader([]byte(`{"deltaSubscribers":1,"extra":{"alertsSent":42}}`)))
	pushReq.Header.Set("Content-Type", "application/json")
	pushReq.Header.Set("Authorization", "Bearer "+tokResp.Token)
	r, err = http.DefaultClient.Do(pushReq)
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("POST /api/metrics/tapin com token falhou: %v %d", err, r.StatusCode)
	}
	r.Body.Close()

	// 5. Confirma no endpoint público que TapIn agora mostra 1 assinante e extra.alertsSent = 42
	r, _ = http.Get(ts.URL + "/api/public/projects/tapin/stats")
	var updated ProjectMetrics
	_ = json.NewDecoder(r.Body).Decode(&updated)
	r.Body.Close()
	if updated.Subscribers != 1 {
		t.Fatalf("esperado subscribers=1, obtido %d", updated.Subscribers)
	}
	if updated.Extra["alertsSent"] != float64(42) {
		t.Fatalf("esperado extra.alertsSent=42, obtido %#v", updated.Extra)
	}

	// 6. Reabre do disco para garantir persistência atômica
	reopened, err := OpenMetricsStore(filepath.Join(dir, "metrics.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := reopened.PublicBySlug("tapin"); !ok || got.Subscribers != 1 {
		t.Fatalf("persistência falhou: ok=%v got=%+v", ok, got)
	}
	if got, ok := reopened.PublicBySlug("radar"); !ok || got.Subscribers != 3 {
		t.Fatalf("projeto genérico radar não persistiu: ok=%v got=%+v", ok, got)
	}
}
