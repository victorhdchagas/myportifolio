package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCRMStoreIPRetentionAndMasking(t *testing.T) {
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	crm, err := OpenCRMStore(filepath.Join(t.TempDir(), "crm.json"))
	if err != nil {
		t.Fatal(err)
	}
	crm.now = func() time.Time { return base }

	vid, _, _, err := crm.RecordVisit("", "cartao", "177.42.19.8", "Mozilla/5.0 Android", "")
	if err != nil {
		t.Fatal(err)
	}
	ov := crm.Overview("")
	if len(ov.Visitors) != 1 || ov.Visitors[0].ID != vid || ov.Visitors[0].IP != "177.42.19.8" || ov.Visitors[0].IPMasked != "177.42.*.*" {
		t.Fatalf("visitante recém-criado inesperado: %+v", ov.Visitors)
	}

	// Avança 31 dias: IP completo é anonimizado automaticamente, mantendo IPMasked
	crm.now = func() time.Time { return base.Add(31 * 24 * time.Hour) }
	pruned := crm.PruneOldIPs()
	if pruned != 1 {
		t.Fatalf("esperava 1 IP anonimizado, got %d", pruned)
	}
	ov = crm.Overview("")
	if ov.Visitors[0].IP != "" || ov.Visitors[0].IPMasked != "177.42.*.*" {
		t.Errorf("após 31 dias IP deveria estar vazio e masked preservado: %+v", ov.Visitors[0])
	}
}

func TestCRMHTTPFunnelAuthAndWhatsAppProtection(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenStore(filepath.Join(dir, "keys.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetAdmin("senha-forte-123"); err != nil {
		t.Fatal(err)
	}
	crm, err := OpenCRMStore(filepath.Join(dir, "crm.json"))
	if err != nil {
		t.Fatal(err)
	}
	hub := &Hub{}
	ts := httptest.NewServer(buildFullMux(st, hub, crm, "5521999990000"))
	defer ts.Close()

	// 1. Admin sem sessão recebe 401
	resp, err := http.Get(ts.URL + "/tapin/admin/api/overview")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("overview sem sessão = %d, esperado 401", resp.StatusCode)
	}

	// 2. Visitante escaneia o QR (/tapin), fica 42s na página, abre a demo e clica no WhatsApp
	vJar, _ := cookiejar.New(nil)
	vClient := &http.Client{Jar: vJar}

	postJSON := func(c *http.Client, path string, body any, ip string) *http.Response {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", ts.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if ip != "" {
			req.Header.Set("CF-Connecting-IP", ip)
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 14)")
		r, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	r := postJSON(vClient, "/api/crm/visit", map[string]any{"slug": "padaria-sol"}, "189.10.20.30")
	var vResp struct {
		VisitorID string `json:"visitorId"`
	}
	_ = json.NewDecoder(r.Body).Decode(&vResp)
	r.Body.Close()
	if r.StatusCode != 200 || !strings.HasPrefix(vResp.VisitorID, "L-") {
		t.Fatalf("visit falhou: status=%d %+v", r.StatusCode, vResp)
	}

	// Clique na demo devolve URL atual configurada
	r = postJSON(vClient, "/api/crm/event", map[string]any{"slug": "padaria-sol", "kind": "demo_click"}, "189.10.20.30")
	var dResp struct {
		URL string `json:"url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&dResp)
	r.Body.Close()
	if dResp.URL != defaultTapinDemoURL {
		t.Errorf("demo url = %q, esperado %q", dResp.URL, defaultTapinDemoURL)
	}

	// Tempo de página (leave)
	r = postJSON(vClient, "/api/crm/event", map[string]any{"slug": "padaria-sol", "kind": "leave", "durationSec": 42}, "189.10.20.30")
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("leave = %d", r.StatusCode)
	}

	// Botão WhatsApp do portfólio revela link apenas via POST
	r = postJSON(vClient, "/api/contact/whatsapp", map[string]any{"source": "portfolio"}, "189.10.20.30")
	var zResp struct {
		URL string `json:"url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&zResp)
	r.Body.Close()
	if !strings.HasPrefix(zResp.URL, "https://wa.me/5521999990000") {
		t.Fatalf("whatsapp url inesperada: %q", zResp.URL)
	}

	// 3. Bot UA é ignorado (preview de WhatsApp/Telegram não infla visitas)
	botReq, _ := http.NewRequest("POST", ts.URL+"/api/crm/visit", strings.NewReader(`{"slug":"padaria-sol"}`))
	botReq.Header.Set("Content-Type", "application/json")
	botReq.Header.Set("User-Agent", "WhatsApp/2.24.0 A")
	botResp, err := http.DefaultClient.Do(botReq)
	if err != nil || botResp.StatusCode != 200 {
		t.Fatalf("bot visit = %v %d", err, botResp.StatusCode)
	}
	botResp.Body.Close()

	// 4. Admin faz login pela rota existente (/reuniao/admin/api/login) e acessa o CRM!
	aJar, _ := cookiejar.New(nil)
	aClient := &http.Client{Jar: aJar}
	r = postJSON(aClient, "/reuniao/admin/api/login", map[string]any{"password": "senha-forte-123"}, "127.0.0.1")
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("login admin = %d", r.StatusCode)
	}

	// Cria link para uma loja, troca URL da demo e rotula o visitante
	r = postJSON(aClient, "/tapin/admin/api/links", map[string]any{"slug": "Padaria Sol", "label": "Padaria Sol — Penha"}, "")
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("criar link = %d", r.StatusCode)
	}
	r = postJSON(aClient, "/tapin/admin/api/settings", map[string]any{"tapinDemoUrl": "https://comtapin.com/demo"}, "")
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("settings = %d", r.StatusCode)
	}
	patchBody, _ := json.Marshal(map[string]any{"label": "Padaria Sol (cartão 13/12)", "status": "contato"})
	req, _ := http.NewRequest("PATCH", ts.URL+"/tapin/admin/api/visitors/"+vResp.VisitorID, bytes.NewReader(patchBody))
	req.Header.Set("Content-Type", "application/json")
	r, err = aClient.Do(req)
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("patch visitor = %v %d", err, r.StatusCode)
	}
	r.Body.Close()

	// Confere overview consolidado
	r, err = aClient.Get(ts.URL + "/tapin/admin/api/overview")
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("overview authed = %v %d", err, r.StatusCode)
	}
	var ov CRMOverview
	_ = json.NewDecoder(r.Body).Decode(&ov)
	r.Body.Close()
	if ov.Totals.Views != 1 || ov.Totals.DemoClicks != 1 || ov.Totals.WhatsAppClicks != 1 || ov.Totals.AvgDurationSec != 42 {
		t.Errorf("totais inesperados: %+v", ov.Totals)
	}
	if ov.Settings.TapinDemoURL != "https://comtapin.com/demo" || !ov.Settings.WhatsAppConfigured {
		t.Errorf("settings inesperadas: %+v", ov.Settings)
	}
	if len(ov.Visitors) != 1 || ov.Visitors[0].Label != "Padaria Sol (cartão 13/12)" || ov.Visitors[0].Status != "contato" {
		t.Errorf("visitante não atualizado: %+v", ov.Visitors)
	}

	// Atualiza status e notas do link da loja
	linkPatch, _ := json.Marshal(map[string]any{
		"label":  "Padaria Sol — Penha",
		"notes":  "Falei com dona Maria, voltar terça",
		"status": "negociando",
	})
	req2, _ := http.NewRequest("PATCH", ts.URL+"/tapin/admin/api/links/padaria-sol", bytes.NewReader(linkPatch))
	req2.Header.Set("Content-Type", "application/json")
	r, err = aClient.Do(req2)
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("patch link = %v %d", err, r.StatusCode)
	}
	r.Body.Close()

	// Exportação CSV (links + events)
	r, err = aClient.Get(ts.URL + "/tapin/admin/api/export.csv?type=links")
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("export csv = %v %d", err, r.StatusCode)
	}
	var csvBuf bytes.Buffer
	_, _ = csvBuf.ReadFrom(r.Body)
	r.Body.Close()
	csvText := csvBuf.String()
	if !strings.Contains(csvText, "padaria-sol") || !strings.Contains(csvText, "negociando") || !strings.Contains(csvText, "dona Maria") {
		t.Errorf("CSV links sem dados esperados: %s", csvText)
	}

	// QR SVG por loja
	r, err = aClient.Get(ts.URL + "/tapin/admin/api/qr/padaria-sol.svg")
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("qr svg = %v %d", err, r.StatusCode)
	}
	if ct := r.Header.Get("Content-Type"); !strings.Contains(ct, "image/svg+xml") {
		t.Errorf("content-type QR inesperado: %s", ct)
	}
	var svgBuf bytes.Buffer
	_, _ = svgBuf.ReadFrom(r.Body)
	r.Body.Close()
	if !strings.Contains(svgBuf.String(), "<svg ") {
		t.Errorf("resposta QR não é SVG")
	}
}

func TestCRMStore_PeriodFilter(t *testing.T) {
	dir := t.TempDir()
	crm, err := OpenCRMStore(filepath.Join(dir, "crm.json"))
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	// Evento antigo (há 15 dias)
	crm.now = func() time.Time { return base.Add(-15 * 24 * time.Hour) }
	_, _, _, err = crm.RecordVisit("", "loja-antiga", "177.42.1.1", "Mozilla/5.0 Chrome/120", "")
	if err != nil {
		t.Fatal(err)
	}

	// Evento recente (hoje)
	crm.now = func() time.Time { return base }
	_, _, _, err = crm.RecordVisit("", "loja-nova", "177.42.1.2", "Mozilla/5.0 Chrome/120", "")
	if err != nil {
		t.Fatal(err)
	}

	ov7 := crm.OverviewFiltered("", 7)
	if ov7.Totals.Views != 1 || ov7.Totals.UniqueVisitors != 1 {
		t.Errorf("overview 7d esperado 1/1, obtido %+v", ov7.Totals)
	}
	ovAll := crm.OverviewFiltered("", 0)
	if ovAll.Totals.Views != 2 || ovAll.Totals.UniqueVisitors != 2 {
		t.Errorf("overview total esperado 2/2, obtido %+v", ovAll.Totals)
	}
}
