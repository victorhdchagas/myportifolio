// CRM de links e esteira de prospecção (persistido em /data/crm.json).
//
// Registra scans de QR Code (/tapin), links personalizados por loja
// (/tapin/<slug> ou /tapin?l=<slug>), cliques na demo, cliques no WhatsApp e
// tempo de permanência na página.
//
// Privacidade do IP: o IP completo é mantido por 30 dias a partir do último
// acesso do visitante (para o admin rotular a loja); após 30 dias, PruneOldIPs
// substitui pelo prefixo anonimizado (177.42.*.* ou /48 em IPv6).
package main

import (
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultTapinDemoURL = "https://comtapin.publiquei.online"
	defaultLinkSlug     = "cartao"
	ipRetention         = 30 * 24 * time.Hour
	maxCRMEvents        = 5000
	maxCRMVisitors      = 5000
)

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// botUA filtra crawlers e previews de link (WhatsApp, Telegram, bots de IA):
// eles abrem o link sem serem gente e inflariam "visitas".
var botUA = regexp.MustCompile(`(?i)bot|crawler|spider|slurp|curl|wget|python|go-http-client|headless|whatsapp|telegram|facebookexternalhit|preview|lighthouse|scrapy|httpclient|okhttp|java/|libwww|fetcher|monitoring|uptime`)

type CRMSettings struct {
	TapinDemoURL  string `json:"tapinDemoUrl"`
	WhatsAppPhone string `json:"whatsappPhone,omitempty"` // só dígitos, ex.: 5521999990000
}

type CampaignLink struct {
	Slug      string    `json:"slug"`
	Label     string    `json:"label"`
	TargetURL string    `json:"targetUrl,omitempty"` // vazio = usa TapinDemoURL
	Notes     string    `json:"notes,omitempty"`
	Status    string    `json:"status,omitempty"` // ativo | visitada | negociando | fechou | arquivada
	CreatedAt time.Time `json:"createdAt"`
}

type Visitor struct {
	ID        string    `json:"id"`
	Label     string    `json:"label,omitempty"`
	Notes     string    `json:"notes,omitempty"`
	Status    string    `json:"status"` // novo | interessado | contato | cliente | descartado
	IP        string    `json:"ip,omitempty"`
	IPMasked  string    `json:"ipMasked"`
	Device    string    `json:"device"`
	FirstLink string    `json:"firstLink"`
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`
}

type TrackEvent struct {
	ID          string    `json:"id"`
	VisitorID   string    `json:"visitorId"`
	LinkSlug    string    `json:"linkSlug"`
	Kind        string    `json:"kind"` // view | demo_click | whatsapp_click | leave
	DurationSec int       `json:"durationSec,omitempty"`
	IPMasked    string    `json:"ipMasked,omitempty"`
	Referer     string    `json:"referer,omitempty"`
	At          time.Time `json:"at"`
}

type crmData struct {
	Settings CRMSettings    `json:"settings"`
	Links    []CampaignLink `json:"links"`
	Visitors []Visitor      `json:"visitors"`
	Events   []TrackEvent   `json:"events"`
}

// LinkStats agrega métricas por link/campanha para o ranking do painel.
type LinkStats struct {
	Slug           string    `json:"slug"`
	Label          string    `json:"label"`
	TargetURL      string    `json:"targetUrl,omitempty"`
	Notes          string    `json:"notes,omitempty"`
	Status         string    `json:"status,omitempty"`
	Views          int       `json:"views"`
	UniqueVisitors int       `json:"uniqueVisitors"`
	DemoClicks     int       `json:"demoClicks"`
	WhatsAppClicks int       `json:"whatsappClicks"`
	AvgDurationSec int       `json:"avgDurationSec"`
	LastAt         time.Time `json:"lastAt,omitempty"`
	CreatedAt      time.Time `json:"createdAt,omitempty"`
}

// VisitorSummary junta o registro do visitante/loja com o resumo das ações.
type VisitorSummary struct {
	Visitor
	Views          int `json:"views"`
	DemoClicks     int `json:"demoClicks"`
	WhatsAppClicks int `json:"whatsappClicks"`
	TotalSec       int `json:"totalSec"`
}

// CRMOverview é o payload principal do painel /tapin/admin.
type CRMOverview struct {
	Settings struct {
		TapinDemoURL       string `json:"tapinDemoUrl"`
		WhatsAppConfigured bool   `json:"whatsappConfigured"`
		WhatsAppHint       string `json:"whatsappHint,omitempty"`
	} `json:"settings"`
	Totals struct {
		Views          int `json:"views"`
		UniqueVisitors int `json:"uniqueVisitors"`
		DemoClicks     int `json:"demoClicks"`
		WhatsAppClicks int `json:"whatsappClicks"`
		AvgDurationSec int `json:"avgDurationSec"`
	} `json:"totals"`
	Links    []LinkStats      `json:"links"`
	Visitors []VisitorSummary `json:"visitors"`
	Recent   []TrackEvent     `json:"recent"`
}

type CRMStore struct {
	mu   sync.Mutex
	path string
	data crmData
	now  func() time.Time
}

// OpenCRMStore abre (ou cria) o crm.json no diretório /data.
func OpenCRMStore(path string) (*CRMStore, error) {
	s := &CRMStore{path: path, now: func() time.Time { return time.Now().UTC() }}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		s.data = defaultCRMData(s.now())
		return s, s.persistLocked()
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, fmt.Errorf("crm.json corrompido: %w", err)
	}
	if s.data.Settings.TapinDemoURL == "" {
		s.data.Settings.TapinDemoURL = defaultTapinDemoURL
	}
	s.ensureDefaultLinkLocked()
	if s.pruneOldIPsLocked(s.now()) {
		_ = s.persistLocked()
	}
	return s, nil
}

func defaultCRMData(now time.Time) crmData {
	return crmData{
		Settings: CRMSettings{TapinDemoURL: defaultTapinDemoURL},
		Links: []CampaignLink{
			{
				Slug:      defaultLinkSlug,
				Label:     "Cartão de visita (QR geral)",
				Notes:     "QR impresso no verso do cartão físico (/tapin)",
				CreatedAt: now,
			},
		},
		Visitors: []Visitor{},
		Events:   []TrackEvent{},
	}
}

func (s *CRMStore) ensureDefaultLinkLocked() {
	for _, l := range s.data.Links {
		if l.Slug == defaultLinkSlug {
			return
		}
	}
	s.data.Links = append([]CampaignLink{{
		Slug:      defaultLinkSlug,
		Label:     "Cartão de visita (QR geral)",
		Notes:     "QR impresso no verso do cartão físico (/tapin)",
		CreatedAt: s.now(),
	}}, s.data.Links...)
}

func (s *CRMStore) persistLocked() error {
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// pruneOldIPsLocked remove IPs completos cuja última atividade tem mais de 30 dias,
// preservando sempre IPMasked para as estatísticas agregadas.
func (s *CRMStore) pruneOldIPsLocked(now time.Time) bool {
	cutoff := now.Add(-ipRetention)
	changed := false
	for i := range s.data.Visitors {
		v := &s.data.Visitors[i]
		if v.IP != "" && v.LastSeen.Before(cutoff) {
			if v.IPMasked == "" {
				v.IPMasked = maskIP(v.IP)
			}
			v.IP = ""
			changed = true
		}
	}
	return changed
}

// PruneOldIPs dispara manualmente a anonimização de IPs com mais de 30 dias.
func (s *CRMStore) PruneOldIPs() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := 0
	for _, v := range s.data.Visitors {
		if v.IP != "" {
			before++
		}
	}
	if s.pruneOldIPsLocked(s.now()) {
		_ = s.persistLocked()
	}
	after := 0
	for _, v := range s.data.Visitors {
		if v.IP != "" {
			after++
		}
	}
	return before - after
}

// CleanSlug normaliza um slug de campanha/loja ("Padaria Sol!" -> "padaria-sol").
func CleanSlug(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := true
	for _, r := range raw {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case r == 'á' || r == 'à' || r == 'ã' || r == 'â':
			b.WriteByte('a')
			prevDash = false
		case r == 'é' || r == 'ê':
			b.WriteByte('e')
			prevDash = false
		case r == 'í':
			b.WriteByte('i')
			prevDash = false
		case r == 'ó' || r == 'õ' || r == 'ô':
			b.WriteByte('o')
			prevDash = false
		case r == 'ú' || r == 'ü':
			b.WriteByte('u')
			prevDash = false
		case r == 'ç':
			b.WriteByte('c')
			prevDash = false
		case !prevDash:
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 48 {
		out = strings.TrimRight(out[:48], "-")
	}
	return out
}

// maskIP anonimiza IPv4 ("177.42.19.8" -> "177.42.*.*") e IPv6 ("2804:14c:1234::1" -> "2804:14c:1234::*").
func maskIP(raw string) string {
	host := strings.TrimSpace(raw)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return ""
	}
	if v4 := ip.To4(); v4 != nil {
		return fmt.Sprintf("%d.%d.*.*", v4[0], v4[1])
	}
	parts := strings.Split(ip.String(), ":")
	if len(parts) >= 3 {
		return strings.Join(parts[:3], ":") + "::*"
	}
	return "::*"
}

func cleanRawIP(raw string) string {
	host := strings.TrimSpace(raw)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return ""
	}
	return ip.String()
}

func detectDevice(ua string) string {
	u := strings.ToLower(ua)
	switch {
	case strings.Contains(u, "iphone") || strings.Contains(u, "ipad"):
		return "iPhone"
	case strings.Contains(u, "android"):
		return "Android"
	case u == "":
		return "Desconhecido"
	default:
		return "Desktop"
	}
}

func shortID(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return prefix + "-" + hex.EncodeToString(b[:])
}

func cleanPhone(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func validHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

// RecordVisit registra a abertura de /tapin (ou /tapin/<slug>), identificando
// ou criando o visitante/loja e devolvendo (visitorID, eventID, demoURL).
func (s *CRMStore) RecordVisit(visitorID, slug, ipRaw, ua, referer string) (string, string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	s.pruneOldIPsLocked(now)

	slug = CleanSlug(slug)
	if slug == "" {
		slug = defaultLinkSlug
	}
	ip := cleanRawIP(ipRaw)
	masked := maskIP(ip)
	dev := detectDevice(ua)

	// Encontra visitante existente pelo cookie (ID) ou pelo mesmo IP ativo recente
	idx := -1
	if visitorID != "" {
		for i, v := range s.data.Visitors {
			if v.ID == visitorID {
				idx = i
				break
			}
		}
	}
	if idx < 0 && ip != "" {
		for i, v := range s.data.Visitors {
			if v.IP == ip {
				idx = i
				break
			}
		}
	}

	if idx < 0 {
		visitorID = shortID("L")
		s.data.Visitors = append(s.data.Visitors, Visitor{
			ID:        visitorID,
			Status:    "novo",
			IP:        ip,
			IPMasked:  masked,
			Device:    dev,
			FirstLink: slug,
			FirstSeen: now,
			LastSeen:  now,
		})
	} else {
		v := &s.data.Visitors[idx]
		visitorID = v.ID
		v.LastSeen = now
		if ip != "" {
			v.IP = ip
			v.IPMasked = masked
		}
		if dev != "Desconhecido" {
			v.Device = dev
		}
	}

	evID := shortID("E")
	if len(referer) > 200 {
		referer = referer[:200]
	}
	s.appendEventLocked(TrackEvent{
		ID:        evID,
		VisitorID: visitorID,
		LinkSlug:  slug,
		Kind:      "view",
		IPMasked:  masked,
		Referer:   strings.TrimSpace(referer),
		At:        now,
	})
	s.trimVisitorsLocked()

	target := s.resolveTargetLocked(slug)
	if err := s.persistLocked(); err != nil {
		return visitorID, evID, target, err
	}
	return visitorID, evID, target, nil
}

// RecordEvent registra cliques ("demo_click", "whatsapp_click") ou tempo na
// página ("leave" com durationSec). Devolve o targetURL resolvido quando útil.
func (s *CRMStore) RecordEvent(visitorID, slug, kind string, durationSec int, ipRaw, ua string) (string, string, error) {
	switch kind {
	case "demo_click", "whatsapp_click", "leave":
	default:
		return "", "", errors.New("tipo de evento inválido")
	}
	if durationSec < 0 {
		durationSec = 0
	}
	if durationSec > 3600 {
		durationSec = 3600 // cap 1 hora para aba esquecida aberta
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	slug = CleanSlug(slug)
	if slug == "" {
		slug = defaultLinkSlug
	}
	ip := cleanRawIP(ipRaw)
	masked := maskIP(ip)

	// Garante visitante caso o evento venha do botão WhatsApp do portfólio sem /tapin prévio
	idx := -1
	if visitorID != "" {
		for i, v := range s.data.Visitors {
			if v.ID == visitorID {
				idx = i
				break
			}
		}
	}
	if idx < 0 && ip != "" {
		for i, v := range s.data.Visitors {
			if v.IP == ip {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		visitorID = shortID("L")
		s.data.Visitors = append(s.data.Visitors, Visitor{
			ID:        visitorID,
			Status:    "novo",
			IP:        ip,
			IPMasked:  masked,
			Device:    detectDevice(ua),
			FirstLink: slug,
			FirstSeen: now,
			LastSeen:  now,
		})
	} else {
		s.data.Visitors[idx].LastSeen = now
		visitorID = s.data.Visitors[idx].ID
		// se clicou em whatsapp e ainda estava como "novo", sobe para "interessado"
		if kind == "whatsapp_click" && s.data.Visitors[idx].Status == "novo" {
			s.data.Visitors[idx].Status = "interessado"
		}
	}

	s.appendEventLocked(TrackEvent{
		ID:          shortID("E"),
		VisitorID:   visitorID,
		LinkSlug:    slug,
		Kind:        kind,
		DurationSec: durationSec,
		IPMasked:    masked,
		At:          now,
	})
	target := s.resolveTargetLocked(slug)
	return visitorID, target, s.persistLocked()
}

func (s *CRMStore) appendEventLocked(ev TrackEvent) {
	s.data.Events = append(s.data.Events, ev)
	if len(s.data.Events) > maxCRMEvents {
		s.data.Events = s.data.Events[len(s.data.Events)-maxCRMEvents:]
	}
}

// IsBotUA informa se o User-Agent parece automatizado (crawlers e geradores
// de preview de link). Esses acessos não entram no CRM.
func IsBotUA(ua string) bool {
	return strings.TrimSpace(ua) == "" || botUA.MatchString(ua)
}

// trimVisitorsLocked limita o cadastro de visitantes: acima do teto, sai o
// mais antigo que nunca foi rotulado. Chamador segura o lock.
func (s *CRMStore) trimVisitorsLocked() {
	for len(s.data.Visitors) > maxCRMVisitors {
		oldest := -1
		for i, v := range s.data.Visitors {
			if v.Label != "" || v.Status == "cliente" {
				continue
			}
			if oldest < 0 || v.LastSeen.Before(s.data.Visitors[oldest].LastSeen) {
				oldest = i
			}
		}
		if oldest < 0 {
			return // todos rotulados: não descarta nada
		}
		s.data.Visitors = append(s.data.Visitors[:oldest], s.data.Visitors[oldest+1:]...)
	}
}

func (s *CRMStore) resolveTargetLocked(slug string) string {
	for _, l := range s.data.Links {
		if l.Slug == slug && l.TargetURL != "" {
			return l.TargetURL
		}
	}
	if s.data.Settings.TapinDemoURL != "" {
		return s.data.Settings.TapinDemoURL
	}
	return defaultTapinDemoURL
}

// WhatsAppURL devolve a URL wa.me pronta (usando CRMSettings ou fallback env).
func (s *CRMStore) WhatsAppURL(envFallback, text string) (string, bool) {
	s.mu.Lock()
	phone := s.data.Settings.WhatsAppPhone
	s.mu.Unlock()
	if phone == "" {
		phone = cleanPhone(envFallback)
	}
	if len(phone) < 10 {
		return "", false
	}
	u := "https://wa.me/" + phone
	if t := strings.TrimSpace(text); t != "" {
		u += "?text=" + url.QueryEscape(t)
	}
	return u, true
}

// CreateLink cria ou atualiza um link rastreado (/tapin/<slug>).
func (s *CRMStore) CreateLink(slug, label, targetURL, notes string) (CampaignLink, error) {
	slug = CleanSlug(slug)
	if slug == "" || !slugRe.MatchString(slug) {
		return CampaignLink{}, errors.New("slug inválido (use letras, números e hífen)")
	}
	label = strings.TrimSpace(label)
	if label == "" {
		label = slug
	}
	targetURL = strings.TrimSpace(targetURL)
	if targetURL != "" && !validHTTPURL(targetURL) {
		return CampaignLink{}, errors.New("URL de destino deve começar com http:// ou https://")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for i, l := range s.data.Links {
		if l.Slug == slug {
			s.data.Links[i].Label = label
			s.data.Links[i].TargetURL = targetURL
			s.data.Links[i].Notes = strings.TrimSpace(notes)
			return s.data.Links[i], s.persistLocked()
		}
	}
	rec := CampaignLink{
		Slug:      slug,
		Label:     label,
		TargetURL: targetURL,
		Notes:     strings.TrimSpace(notes),
		Status:    "ativo",
		CreatedAt: s.now(),
	}
	s.data.Links = append(s.data.Links, rec)
	return rec, s.persistLocked()
}

// UpdateLink atualiza nome, notas, destino e status do pipeline de um link/loja.
func (s *CRMStore) UpdateLink(slug, label, targetURL, notes, status string) (CampaignLink, error) {
	slug = CleanSlug(slug)
	if slug == "" {
		return CampaignLink{}, errors.New("slug inválido")
	}
	switch status {
	case "", "ativo", "visitada", "negociando", "fechou", "arquivada":
	default:
		return CampaignLink{}, errors.New("status de link inválido")
	}
	targetURL = strings.TrimSpace(targetURL)
	if targetURL != "" && !validHTTPURL(targetURL) {
		return CampaignLink{}, errors.New("URL de destino deve começar com http:// ou https://")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Links {
		if s.data.Links[i].Slug == slug {
			if l := strings.TrimSpace(label); l != "" {
				s.data.Links[i].Label = l
			}
			s.data.Links[i].TargetURL = targetURL
			s.data.Links[i].Notes = strings.TrimSpace(notes)
			if status != "" {
				s.data.Links[i].Status = status
			} else if s.data.Links[i].Status == "" {
				s.data.Links[i].Status = "ativo"
			}
			return s.data.Links[i], s.persistLocked()
		}
	}
	return CampaignLink{}, errors.New("link não encontrado")
}

// DeleteLink remove um link cadastrado (não permite apagar o padrão "cartao").
func (s *CRMStore) DeleteLink(slug string) error {
	if slug == defaultLinkSlug {
		return errors.New("o link padrão do cartão não pode ser removido")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, l := range s.data.Links {
		if l.Slug == slug {
			s.data.Links = append(s.data.Links[:i], s.data.Links[i+1:]...)
			return s.persistLocked()
		}
	}
	return errors.New("link não encontrado")
}

// SetVisitorLabelIfEmpty registra o nome voluntário informado pelo lojista no
// formulário opcional sem sobrescrever rótulos já editados pelo admin.
func (s *CRMStore) SetVisitorLabelIfEmpty(id, label string) {
	label = strings.TrimSpace(label)
	if label == "" {
		return
	}
	if len(label) > 80 {
		label = label[:80]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Visitors {
		if s.data.Visitors[i].ID == id && s.data.Visitors[i].Label == "" {
			s.data.Visitors[i].Label = label
			_ = s.persistLocked()
			return
		}
	}
}

// UpdateVisitor permite ao admin rotular a loja/visitante, anotar observações e atualizar o status.
func (s *CRMStore) UpdateVisitor(id, label, notes, status string) (Visitor, error) {
	switch status {
	case "", "novo", "interessado", "contato", "cliente", "descartado":
	default:
		return Visitor{}, errors.New("status inválido")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Visitors {
		if s.data.Visitors[i].ID == id {
			s.data.Visitors[i].Label = strings.TrimSpace(label)
			s.data.Visitors[i].Notes = strings.TrimSpace(notes)
			if status != "" {
				s.data.Visitors[i].Status = status
			}
			return s.data.Visitors[i], s.persistLocked()
		}
	}
	return Visitor{}, errors.New("visitante não encontrado")
}

// UpdateSettings atualiza a URL padrão da demo do TapIn e/ou o WhatsApp.
func (s *CRMStore) UpdateSettings(demoURL, whatsappPhone string, clearWhatsApp bool) error {
	demoURL = strings.TrimSpace(demoURL)
	if demoURL != "" && !validHTTPURL(demoURL) {
		return errors.New("URL da demo deve começar com http:// ou https://")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if demoURL != "" {
		s.data.Settings.TapinDemoURL = demoURL
	}
	if clearWhatsApp {
		s.data.Settings.WhatsAppPhone = ""
	} else if p := cleanPhone(whatsappPhone); p != "" {
		if len(p) < 10 {
			return errors.New("WhatsApp deve incluir DDI + DDD + número (ex.: 5521999990000)")
		}
		s.data.Settings.WhatsAppPhone = p
	}
	return s.persistLocked()
}

// Overview devolve o ranking de links, lista de lojas/visitantes e eventos recentes (todo o período).
func (s *CRMStore) Overview(envWhatsApp string) CRMOverview {
	return s.OverviewFiltered(envWhatsApp, 0)
}

// OverviewFiltered devolve o painel filtrado pelos últimos N dias (days <= 0 = todo o período).
func (s *CRMStore) OverviewFiltered(envWhatsApp string, days int) CRMOverview {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.pruneOldIPsLocked(now) {
		_ = s.persistLocked()
	}

	var cutoff time.Time
	if days > 0 {
		cutoff = now.Add(-time.Duration(days) * 24 * time.Hour)
	}

	var out CRMOverview
	out.Settings.TapinDemoURL = s.data.Settings.TapinDemoURL
	phone := s.data.Settings.WhatsAppPhone
	if phone == "" {
		phone = cleanPhone(envWhatsApp)
	}
	if len(phone) >= 10 {
		out.Settings.WhatsAppConfigured = true
		out.Settings.WhatsAppHint = "••••" + phone[len(phone)-4:]
	}

	// Inicializa mapa com os links cadastrados
	linkMap := make(map[string]*LinkStats, len(s.data.Links))
	linkVisitors := make(map[string]map[string]bool)
	linkDurSum := make(map[string]int)
	linkDurCnt := make(map[string]int)
	for _, l := range s.data.Links {
		st := l.Status
		if st == "" {
			st = "ativo"
		}
		linkMap[l.Slug] = &LinkStats{
			Slug:      l.Slug,
			Label:     l.Label,
			TargetURL: l.TargetURL,
			Notes:     l.Notes,
			Status:    st,
			CreatedAt: l.CreatedAt,
		}
		linkVisitors[l.Slug] = map[string]bool{}
	}

	// Agrega eventos dentro da janela escolhida
	visViews := map[string]int{}
	visDemo := map[string]int{}
	visZap := map[string]int{}
	visDur := map[string]int{}
	allUnique := map[string]bool{}
	totalDurSum, totalDurCnt := 0, 0
	filteredEvents := make([]TrackEvent, 0, len(s.data.Events))

	for _, ev := range s.data.Events {
		if !cutoff.IsZero() && ev.At.Before(cutoff) {
			continue
		}
		filteredEvents = append(filteredEvents, ev)

		slug := ev.LinkSlug
		if slug == "" {
			slug = defaultLinkSlug
		}
		ls, ok := linkMap[slug]
		if !ok {
			ls = &LinkStats{Slug: slug, Label: slug, Status: "ativo"}
			linkMap[slug] = ls
			linkVisitors[slug] = map[string]bool{}
		}
		if ev.At.After(ls.LastAt) {
			ls.LastAt = ev.At
		}
		if ev.VisitorID != "" {
			linkVisitors[slug][ev.VisitorID] = true
			allUnique[ev.VisitorID] = true
		}
		switch ev.Kind {
		case "view":
			ls.Views++
			out.Totals.Views++
			visViews[ev.VisitorID]++
		case "demo_click":
			ls.DemoClicks++
			out.Totals.DemoClicks++
			visDemo[ev.VisitorID]++
		case "whatsapp_click":
			ls.WhatsAppClicks++
			out.Totals.WhatsAppClicks++
			visZap[ev.VisitorID]++
		case "leave":
			if ev.DurationSec > 0 {
				linkDurSum[slug] += ev.DurationSec
				linkDurCnt[slug]++
				visDur[ev.VisitorID] += ev.DurationSec
				totalDurSum += ev.DurationSec
				totalDurCnt++
			}
		}
	}

	out.Totals.UniqueVisitors = len(allUnique)
	if totalDurCnt > 0 {
		out.Totals.AvgDurationSec = totalDurSum / totalDurCnt
	}

	out.Links = make([]LinkStats, 0, len(linkMap))
	for slug, ls := range linkMap {
		ls.UniqueVisitors = len(linkVisitors[slug])
		if c := linkDurCnt[slug]; c > 0 {
			ls.AvgDurationSec = linkDurSum[slug] / c
		}
		out.Links = append(out.Links, *ls)
	}
	sort.Slice(out.Links, func(i, j int) bool {
		// Mais conversões + views no topo
		si := out.Links[i].WhatsAppClicks*5 + out.Links[i].DemoClicks*3 + out.Links[i].Views
		sj := out.Links[j].WhatsAppClicks*5 + out.Links[j].DemoClicks*3 + out.Links[j].Views
		if si != sj {
			return si > sj
		}
		return out.Links[i].Slug < out.Links[j].Slug
	})

	out.Visitors = make([]VisitorSummary, 0, len(s.data.Visitors))
	for _, v := range s.data.Visitors {
		if !cutoff.IsZero() && v.LastSeen.Before(cutoff) {
			continue
		}
		out.Visitors = append(out.Visitors, VisitorSummary{
			Visitor:        v,
			Views:          visViews[v.ID],
			DemoClicks:     visDemo[v.ID],
			WhatsAppClicks: visZap[v.ID],
			TotalSec:       visDur[v.ID],
		})
	}
	sort.Slice(out.Visitors, func(i, j int) bool {
		return out.Visitors[i].LastSeen.After(out.Visitors[j].LastSeen)
	})

	// Últimos 30 eventos (mais recentes primeiro)
	start := len(filteredEvents) - 30
	if start < 0 {
		start = 0
	}
	out.Recent = make([]TrackEvent, 0, len(filteredEvents)-start)
	for i := len(filteredEvents) - 1; i >= start; i-- {
		out.Recent = append(out.Recent, filteredEvents[i])
	}
	return out
}

// ExportCSV escreve links, visitors ou events em CSV UTF-8 (com BOM para Excel).
func (s *CRMStore) ExportCSV(w io.Writer, kind string, days int) error {
	if _, err := io.WriteString(w, "\xef\xbb\xbf"); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	ov := s.OverviewFiltered("", days)

	switch kind {
	case "", "links":
		_ = cw.Write([]string{"slug", "nome", "status", "visitas", "unicos", "demo", "whatsapp", "tempo_medio_seg", "anotacoes", "ultimo_acesso"})
		for _, l := range ov.Links {
			last := ""
			if !l.LastAt.IsZero() {
				last = l.LastAt.Format(time.RFC3339)
			}
			_ = cw.Write([]string{
				l.Slug,
				l.Label,
				l.Status,
				strconv.Itoa(l.Views),
				strconv.Itoa(l.UniqueVisitors),
				strconv.Itoa(l.DemoClicks),
				strconv.Itoa(l.WhatsAppClicks),
				strconv.Itoa(l.AvgDurationSec),
				l.Notes,
				last,
			})
		}
	case "visitors":
		_ = cw.Write([]string{"id", "nome", "status", "origem", "dispositivo", "ip_mascarado", "visitas", "demo", "whatsapp", "tempo_total_seg", "anotacoes", "ultimo_acesso"})
		for _, v := range ov.Visitors {
			_ = cw.Write([]string{
				v.ID,
				v.Label,
				v.Status,
				v.FirstLink,
				v.Device,
				v.IPMasked,
				strconv.Itoa(v.Views),
				strconv.Itoa(v.DemoClicks),
				strconv.Itoa(v.WhatsAppClicks),
				strconv.Itoa(v.TotalSec),
				v.Notes,
				v.LastSeen.Format(time.RFC3339),
			})
		}
	case "events":
		s.mu.Lock()
		now := s.now()
		var cutoff time.Time
		if days > 0 {
			cutoff = now.Add(-time.Duration(days) * 24 * time.Hour)
		}
		events := make([]TrackEvent, 0, len(s.data.Events))
		for _, ev := range s.data.Events {
			if !cutoff.IsZero() && ev.At.Before(cutoff) {
				continue
			}
			events = append(events, ev)
		}
		s.mu.Unlock()

		_ = cw.Write([]string{"data_utc", "tipo", "slug", "visitante_id", "duracao_seg", "ip_mascarado", "referer"})
		for i := len(events) - 1; i >= 0; i-- {
			ev := events[i]
			_ = cw.Write([]string{
				ev.At.Format(time.RFC3339),
				ev.Kind,
				ev.LinkSlug,
				ev.VisitorID,
				strconv.Itoa(ev.DurationSec),
				ev.IPMasked,
				ev.Referer,
			})
		}
	default:
		return errors.New("tipo de exportação inválido (use links, visitors ou events)")
	}

	cw.Flush()
	return cw.Error()
}
