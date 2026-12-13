// HTTP handlers da API genérica de transparência e métricas públicas:
//   - Público (CORS para domínios do Victor):
//       GET /api/public/stats
//       GET /api/public/projects/{slug}/stats
//   - Push autenticado por token Bearer (para APIs externas: TapIn, Publiquei, etc.):
//       POST /api/metrics/{slug}
//   - Admin (sessão ss_admin compartilhada):
//       GET    /tapin/admin/api/metrics
//       PUT    /tapin/admin/api/metrics/{slug}
//       DELETE /tapin/admin/api/metrics/{slug}
//       POST   /tapin/admin/api/metrics/{slug}/token
package main

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type MetricsAPI struct {
	store *MetricsStore
	admin *AdminAPI
}

// applyPublicCORS libera leitura pública para os domínios do Victor e localhost.
func applyPublicCORS(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return
	}
	if isAllowedMetricsOrigin(origin) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	}
}

func isAllowedMetricsOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" {
		return true
	}
	for _, root := range []string{"victorhugo.info", "publiquei.online", "comtapin.com"} {
		if host == root || strings.HasSuffix(host, "."+root) {
			return true
		}
	}
	return false
}

// handlePublic serve GET /api/public/stats e GET /api/public/projects/{slug}/stats.
func (m *MetricsAPI) handlePublic(w http.ResponseWriter, r *http.Request) {
	applyPublicCORS(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(204)
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "método não permitido"})
		return
	}

	w.Header().Set("Cache-Control", "no-cache")

	if r.URL.Path == "/api/public/stats" {
		writeJSON(w, 200, map[string]any{"projects": m.store.PublicAll()})
		return
	}

	if strings.HasPrefix(r.URL.Path, "/api/public/projects/") && strings.HasSuffix(r.URL.Path, "/stats") {
		slug := strings.TrimPrefix(r.URL.Path, "/api/public/projects/")
		slug = strings.TrimSuffix(slug, "/stats")
		p, ok := m.store.PublicBySlug(slug)
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "projeto não encontrado"})
			return
		}
		writeJSON(w, 200, p)
		return
	}

	writeJSON(w, 404, map[string]any{"error": "rota desconhecida"})
}

// handlePush serve POST /api/metrics/{slug} com Authorization: Bearer <token>.
func (m *MetricsAPI) handlePush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "use POST"})
		return
	}
	slug := strings.TrimPrefix(r.URL.Path, "/api/metrics/")
	token := strings.TrimSpace(r.Header.Get("X-Metrics-Token"))
	if token == "" {
		if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			token = strings.TrimSpace(auth[7:])
		}
	}

	var payload PushPayload
	if err := jsonDecodeBody(w, r, &payload); err != nil {
		writeJSON(w, 400, map[string]any{"error": "corpo inválido"})
		return
	}

	updated, err := m.store.ApplyPush(slug, token, payload)
	if err != nil {
		switch {
		case errors.Is(err, errMetricsUnauthorized):
			writeJSON(w, 401, map[string]any{"error": err.Error()})
		case errors.Is(err, errMetricsNotFound):
			writeJSON(w, 404, map[string]any{"error": err.Error()})
		default:
			writeJSON(w, 500, map[string]any{"error": "falha ao atualizar métricas"})
		}
		return
	}
	writeJSON(w, 200, updated)
}

// handleAdmin serve /tapin/admin/api/metrics* (chamado pelo CRMAPI quando autenticado).
func (m *MetricsAPI) handleAdmin(w http.ResponseWriter, r *http.Request, subpath string) bool {
	if subpath != "/metrics" && !strings.HasPrefix(subpath, "/metrics/") {
		return false
	}

	switch {
	case subpath == "/metrics" && r.Method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"projects": m.store.AdminList()})
		return true

	case strings.HasPrefix(subpath, "/metrics/") && strings.HasSuffix(subpath, "/token") && r.Method == http.MethodPost:
		slug := strings.TrimSuffix(strings.TrimPrefix(subpath, "/metrics/"), "/token")
		tok, err := m.store.RotateToken(slug)
		if err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return true
		}
		writeJSON(w, 200, map[string]any{"slug": CleanSlug(slug), "token": tok})
		return true

	case strings.HasPrefix(subpath, "/metrics/") && r.Method == http.MethodPut:
		slug := strings.TrimPrefix(subpath, "/metrics/")
		var body ProjectMetrics
		if err := jsonDecodeBody(w, r, &body); err != nil {
			writeJSON(w, 400, map[string]any{"error": "corpo inválido"})
			return true
		}
		body.Slug = slug
		rec, err := m.store.Upsert(body)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return true
		}
		writeJSON(w, 200, rec)
		return true

	case strings.HasPrefix(subpath, "/metrics/") && r.Method == http.MethodDelete:
		slug := strings.TrimPrefix(subpath, "/metrics/")
		if err := m.store.Delete(slug); err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return true
		}
		w.WriteHeader(204)
		return true
	}

	writeJSON(w, 405, map[string]any{"error": "método não permitido"})
	return true
}
