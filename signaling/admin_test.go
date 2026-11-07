package main

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRateLimitBloqueiaApos5Tentativas(t *testing.T) {
	rl := NewRateLimiter()
	ip := "1.2.3.4"
	for i := 0; i < 5; i++ {
		if !rl.Allow(ip) {
			t.Fatalf("tentativa %d deveria passar", i+1)
		}
	}
	if rl.Allow(ip) {
		t.Fatal("6ª tentativa deveria ser bloqueada")
	}
	if !rl.Allow("5.6.7.8") {
		t.Fatal("outro IP não pode ser afetado")
	}

	// janela deslizante: tentativa antiga expira
	rl.mu.Lock()
	rl.hits[ip] = []time.Time{time.Now().Add(-2 * time.Minute)}
	rl.mu.Unlock()
	if !rl.Allow(ip) {
		t.Fatal("após expirar a janela, deveria permitir de novo")
	}
}

func TestSessoesCriamValidamEExpiram(t *testing.T) {
	sess := NewSessions(time.Minute)
	tok := sess.Create()
	if !sess.Valid(tok) {
		t.Fatal("token recém-criado deveria validar")
	}
	sess.Invalidate(tok)
	if sess.Valid(tok) {
		t.Fatal("token invalidado não deveria passar")
	}

	tok2 := sess.Create()
	sess.expiry[tok2] = time.Now().Add(-time.Second) // expira manualmente
	if sess.Valid(tok2) {
		t.Fatal("token expirado não deveria passar")
	}
}

func newTestAdminServer(t *testing.T) (*httptest.Server, *Store, *Hub) {
	t.Helper()
	store, err := OpenStore(t.TempDir() + "/keys.json")
	if err != nil {
		t.Fatal(err)
	}
	hub := newHub()
	mux := buildMux(store, hub)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, store, hub
}

// cliente com jar de cookies pra sessão persistir entre requests
func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar}
}

func apiCall(t *testing.T, c *http.Client, method, url, body string) (int, map[string]any) {
	t.Helper()
	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	} else {
		rd = strings.NewReader("")
	}
	req, _ := http.NewRequest(method, url, rd)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	if resp.StatusCode != 204 {
		json.NewDecoder(resp.Body).Decode(&m)
	}
	return resp.StatusCode, m
}

func TestFluxoAdminCompleto(t *testing.T) {
	srv, store, _ := newTestAdminServer(t)
	base := srv.URL + "/reuniao/admin/api"
	c := newClient(t)

	// status: setup pendente, sem auth
	code, m := apiCall(t, c, "GET", base+"/status", "")
	if code != 200 || m["setup"] != false || m["authed"] != false {
		t.Fatalf("status inicial: %d %v", code, m)
	}

	// sem estar logado, keys é negado
	if code, _ := apiCall(t, c, "GET", base+"/keys", ""); code != 401 {
		t.Fatalf("keys sem login: %d", code)
	}

	// setup cria o admin e loga
	code, m = apiCall(t, c, "POST", base+"/setup", `{"password":"senha-do-victor"}`)
	if code != 200 || m["authed"] != true {
		t.Fatalf("setup: %d %v", code, m)
	}
	// setup de novo: recusado (já configurado), não derruba a sessão atual
	if code, _ := apiCall(t, c, "POST", base+"/setup", `{"password":"hacker"}`); code != 409 {
		t.Fatalf("setup repetido: %d", code)
	}

	// logado: cria chave
	code, m = apiCall(t, c, "POST", base+"/keys", `{"name":"João"}`)
	if code != 200 || m["secret"] == "" || m["id"] == "" {
		t.Fatalf("create key: %d %v", code, m)
	}
	secret := m["secret"].(string)
	keyID := m["id"].(string)

	// lista sem segredos
	code, m = apiCall(t, c, "GET", base+"/keys", "")
	if code != 200 {
		t.Fatalf("list: %d", code)
	}
	keys := m["keys"].([]any)
	if len(keys) != 1 {
		t.Fatalf("esperava 1 chave: %v", keys)
	}
	k0 := keys[0].(map[string]any)
	if _, has := k0["secret"]; has {
		t.Fatal("lista não deveria expor o secret")
	}
	if k0["name"] != "João" {
		t.Fatalf("nome: %v", k0["name"])
	}

	// a chave criada valida no store (fluxo do WS join)
	if rec, ok := store.CheckKey(secret); !ok || rec.Name != "João" {
		t.Fatal("secret criado via API deveria validar no store")
	}

	// revoga
	if code, _ = apiCall(t, c, "DELETE", base+"/keys/"+keyID, ""); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	if _, ok := store.CheckKey(secret); ok {
		t.Fatal("chave revogada não deveria validar")
	}
	if code, _ = apiCall(t, c, "DELETE", base+"/keys/"+keyID, ""); code != 404 {
		t.Fatalf("revoke 2x: %d", code)
	}

	// logout invalida a sessão
	if code, _ := apiCall(t, c, "POST", base+"/logout", ""); code != 204 {
		t.Fatalf("logout: %d", code)
	}
	if code, _ := apiCall(t, c, "GET", base+"/keys", ""); code != 401 {
		t.Fatalf("keys após logout: %d", code)
	}
}

func TestLoginErradoEspecificaErro(t *testing.T) {
	srv, store, _ := newTestAdminServer(t)
	store.SetAdmin("senha-do-victor")
	base := srv.URL + "/reuniao/admin/api"
	c := newClient(t)

	if code, m := apiCall(t, c, "POST", base+"/login", `{"password":"errada"}`); code != 401 || m["error"] == nil {
		t.Fatalf("login errado: %d %v", code, m)
	}
	if code, _ := apiCall(t, c, "POST", base+"/login", `{"password":"senha-do-victor"}`); code != 200 {
		t.Fatal("login certo deveria funcionar")
	}
}

func TestRoomsEndpointMostraSalasAtivas(t *testing.T) {
	srv, store, hub := newTestAdminServer(t)
	store.SetAdmin("admin-senha-xx")
	hub.Join("poker", "a", &fakeSender{})
	hub.Join("poker", "b", &fakeSender{})

	base := srv.URL + "/reuniao/admin/api"
	c := newClient(t)
	apiCall(t, c, "POST", base+"/login", `{"password":"admin-senha-xx"}`)
	code, m := apiCall(t, c, "GET", base+"/rooms", "")
	if code != 200 {
		t.Fatalf("rooms: %d", code)
	}
	rooms := m["rooms"].([]any)
	if len(rooms) != 1 {
		t.Fatalf("esperava 1 sala: %v", rooms)
	}
	r0 := rooms[0].(map[string]any)
	if r0["name"] != "poker" || r0["peers"] != float64(2) {
		t.Fatalf("sala errada: %v", r0)
	}
}
