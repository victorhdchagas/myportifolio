// HTTP handlers da esteira CRM de links (/api/crm/*, /api/contact/whatsapp e
// /tapin/admin/api/*). Reaproveita a autenticação admin (AdminAPI) do servidor.
package main

import (
	"bytes"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const visitorCookie = "vh_vid"

type CRMAPI struct {
	crm         *CRMStore
	admin       *AdminAPI
	metrics     *MetricsAPI
	whatsappEnv string
	zapRL       *RateLimiter
}

// realClientIP prioriza CF-Connecting-IP (túnel Cloudflare), depois X-Real-IP
// (nginx), X-Forwarded-For e RemoteAddr.
func realClientIP(r *http.Request) string {
	for _, h := range []string{"CF-Connecting-IP", "X-Real-IP"} {
		if v := strings.TrimSpace(r.Header.Get(h)); v != "" {
			return v
		}
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if first, _, ok := strings.Cut(xff, ","); ok {
			return strings.TrimSpace(first)
		}
		return xff
	}
	return r.RemoteAddr
}

func visitorFromRequest(r *http.Request) string {
	c, err := r.Cookie(visitorCookie)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(c.Value)
}

func setVisitorCookie(w http.ResponseWriter, r *http.Request, vid string) {
	secure := r.Header.Get("X-Forwarded-Proto") == "https"
	http.SetCookie(w, &http.Cookie{
		Name:     visitorCookie,
		Value:    vid,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((365 * 24 * time.Hour).Seconds()),
	})
}

// handlePublic cobre /api/crm/visit, /api/crm/event e /api/contact/whatsapp.
func (c *CRMAPI) handlePublic(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/api/crm/visit" && r.Method == http.MethodPost:
		// Preview de link (WhatsApp/Telegram) e crawler não são visita de gente.
		if IsBotUA(r.UserAgent()) {
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
		var body struct {
			Slug    string `json:"slug"`
			Referer string `json:"referer"`
		}
		_ = jsonDecodeBody(w, r, &body)
		vid, evID, _, err := c.crm.RecordVisit(
			visitorFromRequest(r),
			body.Slug,
			realClientIP(r),
			r.UserAgent(),
			body.Referer,
		)
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": "falha ao registrar visita"})
			return
		}
		setVisitorCookie(w, r, vid)
		writeJSON(w, 200, map[string]any{
			"visitorId": vid,
			"visitId":   evID,
		})

	case r.URL.Path == "/api/crm/event" && r.Method == http.MethodPost:
		var body struct {
			Slug        string `json:"slug"`
			Kind        string `json:"kind"`
			DurationSec int    `json:"durationSec"`
			Text        string `json:"text"`
			StoreName   string `json:"storeName"`
		}
		if err := jsonDecodeBody(w, r, &body); err != nil {
			writeJSON(w, 400, map[string]any{"error": "corpo inválido"})
			return
		}
		if IsBotUA(r.UserAgent()) {
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
		ip := realClientIP(r)
		if body.Kind == "whatsapp_click" && !c.zapRL.Allow(ip) {
			writeJSON(w, 429, map[string]any{"error": "muitas tentativas, aguarde um instante"})
			return
		}
		vid, target, err := c.crm.RecordEvent(
			visitorFromRequest(r),
			body.Slug,
			body.Kind,
			body.DurationSec,
			ip,
			r.UserAgent(),
		)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		if sn := strings.TrimSpace(body.StoreName); sn != "" && vid != "" {
			c.crm.SetVisitorLabelIfEmpty(vid, sn)
		}
		setVisitorCookie(w, r, vid)
		resp := map[string]any{"ok": true, "visitorId": vid}
		if body.Kind == "demo_click" {
			resp["url"] = target
		}
		if body.Kind == "whatsapp_click" {
			msg := strings.TrimSpace(body.Text)
			if msg == "" {
				msg = "Olá Victor! Vi o cartão do TapIn e quero saber mais."
			}
			u, ok := c.crm.WhatsAppURL(c.whatsappEnv, msg)
			if !ok {
				writeJSON(w, 503, map[string]any{"error": "WhatsApp não configurado no servidor"})
				return
			}
			resp["url"] = u
		}
		writeJSON(w, 200, resp)

	case r.URL.Path == "/api/contact/whatsapp" && r.Method == http.MethodPost:
		if IsBotUA(r.UserAgent()) {
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
		ip := realClientIP(r)
		if !c.zapRL.Allow(ip) {
			writeJSON(w, 429, map[string]any{"error": "muitas tentativas, aguarde um minuto"})
			return
		}
		var body struct {
			Source string `json:"source"`
			Text   string `json:"text"`
		}
		_ = jsonDecodeBody(w, r, &body)
		slug := CleanSlug(body.Source)
		if slug == "" {
			slug = "portfolio"
		}
		msg := strings.TrimSpace(body.Text)
		if msg == "" {
			msg = "Olá Victor! Vim pelo seu site victorhugo.info."
		}
		u, ok := c.crm.WhatsAppURL(c.whatsappEnv, msg)
		if !ok {
			writeJSON(w, 503, map[string]any{"error": "WhatsApp não configurado"})
			return
		}
		vid, _, _ := c.crm.RecordEvent(visitorFromRequest(r), slug, "whatsapp_click", 0, ip, r.UserAgent())
		if vid != "" {
			setVisitorCookie(w, r, vid)
		}
		writeJSON(w, 200, map[string]any{"url": u})

	default:
		writeJSON(w, 404, map[string]any{"error": "rota desconhecida"})
	}
}

// handleAdmin cobre /tapin/admin/api/* (exige a mesma sessão admin do /reuniao/admin).
func (c *CRMAPI) handleAdmin(w http.ResponseWriter, r *http.Request) {
	if !c.admin.authed(r) {
		writeJSON(w, 401, map[string]any{"error": "não autenticado"})
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/tapin/admin/api")
	if c.metrics != nil && c.metrics.handleAdmin(w, r, path) {
		return
	}

	switch {
	case path == "/overview" && r.Method == http.MethodGet:
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		if days < 0 || days > 3650 {
			days = 0
		}
		writeJSON(w, 200, c.crm.OverviewFiltered(c.whatsappEnv, days))

	case path == "/export.csv" && r.Method == http.MethodGet:
		kind := strings.TrimSpace(r.URL.Query().Get("type"))
		if kind == "" {
			kind = "links"
		}
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		if days < 0 || days > 3650 {
			days = 0
		}
		var buf bytes.Buffer
		if err := c.crm.ExportCSV(&buf, kind, days); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="tapin-crm-`+kind+`.csv"`)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(200)
		_, _ = w.Write(buf.Bytes())

	case path == "/qr-custom.svg" && r.Method == http.MethodGet:
		target := strings.TrimSpace(r.URL.Query().Get("url"))
		if target == "" || !validHTTPURL(target) {
			writeJSON(w, 400, map[string]any{"error": "URL inválida (deve começar com http:// ou https://)"})
			return
		}
		svg, err := RenderQRSVG(target)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(svg))

	case strings.HasPrefix(path, "/qr/") && strings.HasSuffix(path, ".svg") && r.Method == http.MethodGet:
		slug := CleanSlug(strings.TrimSuffix(strings.TrimPrefix(path, "/qr/"), ".svg"))
		if slug == "" {
			writeJSON(w, 400, map[string]any{"error": "slug inválido"})
			return
		}
		baseURL := "https://victorhugo.info"
		if host := strings.TrimSpace(r.Host); host != "" && !strings.HasPrefix(host, "127.0.0.1") && !strings.HasPrefix(host, "localhost") {
			scheme := "https"
			if proto := r.Header.Get("X-Forwarded-Proto"); proto == "http" || proto == "https" {
				scheme = proto
			}
			baseURL = scheme + "://" + host
		}
		target := baseURL + "/tapin"
		if slug != defaultLinkSlug {
			target += "?l=" + url.QueryEscape(slug)
		}
		svg, err := RenderQRSVG(target)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(svg))

	case path == "/links" && r.Method == http.MethodPost:
		var body struct {
			Slug      string `json:"slug"`
			Label     string `json:"label"`
			TargetURL string `json:"targetUrl"`
			Notes     string `json:"notes"`
		}
		if err := jsonDecodeBody(w, r, &body); err != nil {
			writeJSON(w, 400, map[string]any{"error": "corpo inválido"})
			return
		}
		rec, err := c.crm.CreateLink(body.Slug, body.Label, body.TargetURL, body.Notes)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, rec)

	case strings.HasPrefix(path, "/links/") && r.Method == http.MethodPatch:
		slug := strings.TrimPrefix(path, "/links/")
		var body struct {
			Label     string `json:"label"`
			TargetURL string `json:"targetUrl"`
			Notes     string `json:"notes"`
			Status    string `json:"status"`
		}
		if err := jsonDecodeBody(w, r, &body); err != nil {
			writeJSON(w, 400, map[string]any{"error": "corpo inválido"})
			return
		}
		rec, err := c.crm.UpdateLink(slug, body.Label, body.TargetURL, body.Notes, body.Status)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, rec)

	case strings.HasPrefix(path, "/links/") && r.Method == http.MethodDelete:
		slug := strings.TrimPrefix(path, "/links/")
		if err := c.crm.DeleteLink(slug); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		w.WriteHeader(204)

	case strings.HasPrefix(path, "/visitors/") && r.Method == http.MethodPatch:
		id := strings.TrimPrefix(path, "/visitors/")
		var body struct {
			Label  string `json:"label"`
			Notes  string `json:"notes"`
			Status string `json:"status"`
		}
		if err := jsonDecodeBody(w, r, &body); err != nil {
			writeJSON(w, 400, map[string]any{"error": "corpo inválido"})
			return
		}
		v, err := c.crm.UpdateVisitor(id, body.Label, body.Notes, body.Status)
		if err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, v)

	case path == "/settings" && r.Method == http.MethodPost:
		var body struct {
			TapinDemoURL  string `json:"tapinDemoUrl"`
			WhatsAppPhone string `json:"whatsappPhone"`
			ClearWhatsApp bool   `json:"clearWhatsApp"`
		}
		if err := jsonDecodeBody(w, r, &body); err != nil {
			writeJSON(w, 400, map[string]any{"error": "corpo inválido"})
			return
		}
		if err := c.crm.UpdateSettings(body.TapinDemoURL, body.WhatsAppPhone, body.ClearWhatsApp); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})

	default:
		writeJSON(w, 404, map[string]any{"error": "rota desconhecida"})
	}
}
