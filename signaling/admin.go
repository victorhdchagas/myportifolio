// Admin: sessões em memória, rate limit de login e a API HTTP que o painel
// /reuniao/admin consome. Todas as rotas ficam sob /reuniao/admin/api/.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Sessões (token em cookie HttpOnly; expira sozinho).

const sessionCookie = "ss_admin"

type Sessions struct {
	mu     sync.Mutex
	expiry map[string]time.Time
	ttl    time.Duration
}

func NewSessions(ttl time.Duration) *Sessions {
	return &Sessions{expiry: make(map[string]time.Time), ttl: ttl}
}

func (s *Sessions) Create() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	tok := hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	// limpa expiradas de passagem (poucas sessões, barato)
	now := time.Now()
	for t, exp := range s.expiry {
		if exp.Before(now) {
			delete(s.expiry, t)
		}
	}
	s.expiry[tok] = now.Add(s.ttl)
	return tok
}

func (s *Sessions) Valid(token string) bool {
	if token == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.expiry[token]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(s.expiry, token)
		return false
	}
	return true
}

func (s *Sessions) Invalidate(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.expiry, token)
}

func tokenFromRequest(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

// ---------------------------------------------------------------------------
// Rate limit por IP: 5 tentativas de login por minuto (janela deslizante).

const (
	rateMax    = 5
	rateWindow = time.Minute
)

type RateLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

func NewRateLimiter() *RateLimiter {
	return &RateLimiter{hits: make(map[string][]time.Time)}
}

func (rl *RateLimiter) Allow(ip string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	fresh := rl.hits[ip][:0]
	for _, t := range rl.hits[ip] {
		if now.Sub(t) < rateWindow {
			fresh = append(fresh, t)
		}
	}
	if len(fresh) >= rateMax {
		rl.hits[ip] = fresh
		return false
	}
	rl.hits[ip] = append(fresh, now)
	return true
}

// clientIP confia no X-Real-IP que o nginx seta; sem ele usa o RemoteAddr.
func clientIP(r *http.Request) string {
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}
	return r.RemoteAddr
}

// ---------------------------------------------------------------------------
// API.

type AdminAPI struct {
	store    *Store
	hub      *Hub
	sessions *Sessions
	loginRL  *RateLimiter
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func jsonDecodeBody(w http.ResponseWriter, r *http.Request, v any) error {
	defer r.Body.Close()
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(v)
}

func (a *AdminAPI) authed(r *http.Request) bool {
	return a.sessions.Valid(tokenFromRequest(r))
}

func (a *AdminAPI) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	secure := r.Header.Get("X-Forwarded-Proto") == "https"
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(a.sessions.ttl.Seconds()),
	})
}

// handle cobre todas as rotas da API (roteamento por método+path).
func (a *AdminAPI) handle(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/reuniao/admin/api")

	switch {
	case path == "/status" && r.Method == http.MethodGet:
		writeJSON(w, 200, map[string]any{
			"setup":  a.store.AdminConfigured(),
			"authed": a.authed(r),
		})

	case path == "/setup" && r.Method == http.MethodPost:
		if a.store.AdminConfigured() {
			writeJSON(w, 409, map[string]any{"error": "admin já configurado"})
			return
		}
		var body struct {
			Password string `json:"password"`
		}
		if err := jsonDecodeBody(w, r, &body); err != nil || body.Password == "" {
			writeJSON(w, 400, map[string]any{"error": "password obrigatório"})
			return
		}
		if err := a.store.SetAdmin(body.Password); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		tok := a.sessions.Create()
		a.setSessionCookie(w, r, tok)
		writeJSON(w, 200, map[string]any{"authed": true})

	case path == "/login" && r.Method == http.MethodPost:
		ip := clientIP(r)
		if !a.loginRL.Allow(ip) {
			writeJSON(w, 429, map[string]any{"error": "muitas tentativas, espere um minuto"})
			return
		}
		var body struct {
			Password string `json:"password"`
		}
		if err := jsonDecodeBody(w, r, &body); err != nil {
			writeJSON(w, 400, map[string]any{"error": "corpo inválido"})
			return
		}
		if !a.store.CheckAdmin(body.Password) {
			writeJSON(w, 401, map[string]any{"error": "senha incorreta"})
			return
		}
		tok := a.sessions.Create()
		a.setSessionCookie(w, r, tok)
		writeJSON(w, 200, map[string]any{"authed": true})

	case path == "/logout" && r.Method == http.MethodPost:
		a.sessions.Invalidate(tokenFromRequest(r))
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1})
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/reuniao", MaxAge: -1})
		w.WriteHeader(204)

	case path == "/keys" || strings.HasPrefix(path, "/keys/"):
		if !a.authed(r) {
			writeJSON(w, 401, map[string]any{"error": "não autenticado"})
			return
		}
		a.handleKeys(w, r, path)

	case path == "/rooms" && r.Method == http.MethodGet:
		if !a.authed(r) {
			writeJSON(w, 401, map[string]any{"error": "não autenticado"})
			return
		}
		writeJSON(w, 200, map[string]any{"rooms": a.hub.Rooms()})

	default:
		writeJSON(w, 404, map[string]any{"error": "rota desconhecida"})
	}
}

func (a *AdminAPI) handleKeys(w http.ResponseWriter, r *http.Request, path string) {
	switch {
	case path == "/keys" && r.Method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"keys": a.store.ListKeys()})

	case path == "/keys" && r.Method == http.MethodPost:
		var body struct {
			Name string `json:"name"`
		}
		if err := jsonDecodeBody(w, r, &body); err != nil {
			writeJSON(w, 400, map[string]any{"error": "corpo inválido"})
			return
		}
		secret, id, err := a.store.CreateKey(body.Name)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		// secret aparece UMA vez, aqui — depois só existe o bcrypt no store
		writeJSON(w, 200, map[string]any{"id": id, "name": body.Name, "secret": secret})

	case strings.HasPrefix(path, "/keys/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/keys/")
		if !a.store.RevokeKey(id) {
			writeJSON(w, 404, map[string]any{"error": "chave não encontrada"})
			return
		}
		w.WriteHeader(204)

	default:
		writeJSON(w, 404, map[string]any{"error": "rota desconhecida"})
	}
}
