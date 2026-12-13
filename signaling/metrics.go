// Métricas públicas e transparência multi-projetos (persistido em /data/metrics.json).
//
// Permite centralizar contadores públicos de qualquer produto (TapIn, Publiquei,
// futuros serviços) sem SSO/login acoplado:
//   - Leitura pública: GET /api/public/projects/{slug}/stats e /api/public/stats
//   - Atualização manual: painel admin (/tapin/admin)
//   - Atualização automática: POST /api/metrics/{slug} autenticado por token Bearer
//     (armazenado como hash SHA-256).
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// ProjectMetrics representa as métricas públicas de um projeto.
type ProjectMetrics struct {
	Slug        string         `json:"slug"`
	Name        string         `json:"name"`
	Tagline     string         `json:"tagline,omitempty"`
	Public      bool           `json:"public"`
	Subscribers int            `json:"subscribers"`
	FounderGoal int            `json:"founderGoal"`
	UnitLabel   string         `json:"unitLabel"`
	StatusText  string         `json:"statusText,omitempty"`
	Extra       map[string]any `json:"extra,omitempty"`
	UpdatedAt   time.Time      `json:"updatedAt"`
}

type storedProject struct {
	ProjectMetrics
	TokenHash string `json:"tokenHash,omitempty"` // SHA-256 hex do token Bearer
}

// AdminProjectMetrics inclui metadado indicando se o token de push existe.
type AdminProjectMetrics struct {
	ProjectMetrics
	HasToken bool `json:"hasToken"`
}

type metricsFile struct {
	Projects []storedProject `json:"projects"`
}

// MetricsStore persiste o catálogo de métricas públicas atomicamente em disco.
type MetricsStore struct {
	mu   sync.Mutex
	path string
	data metricsFile
	now  func() time.Time
}

func OpenMetricsStore(path string) (*MetricsStore, error) {
	s := &MetricsStore{
		path: path,
		now:  func() time.Time { return time.Now().UTC() },
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		s.data = defaultMetricsFile(s.now())
		return s, s.persistLocked()
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, fmt.Errorf("metrics.json corrompido: %w", err)
	}
	return s, nil
}

func defaultMetricsFile(now time.Time) metricsFile {
	return metricsFile{
		Projects: []storedProject{
			{
				ProjectMetrics: ProjectMetrics{
					Slug:        "tapin",
					Name:        "TapIn",
					Tagline:     "Catálogo próprio e avisos diretos pro comércio de bairro",
					Public:      true,
					Subscribers: 0,
					FounderGoal: 10,
					UnitLabel:   "comércios",
					StatusText:  "Turma fundadora aberta no bairro",
					UpdatedAt:   now,
				},
			},
			{
				ProjectMetrics: ProjectMetrics{
					Slug:        "publiquei",
					Name:        "Publiquei",
					Tagline:     "Publique uma vez. Apareça no Google e nas IAs.",
					Public:      true,
					Subscribers: 0,
					FounderGoal: 0,
					UnitLabel:   "assinantes",
					UpdatedAt:   now,
				},
			},
		},
	}
}

func (s *MetricsStore) persistLocked() error {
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

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func cloneExtra(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneProjectMetrics(p ProjectMetrics) ProjectMetrics {
	p.Extra = cloneExtra(p.Extra)
	return p
}

// PublicBySlug devolve as métricas públicas de um único projeto.
func (s *MetricsStore) PublicBySlug(slug string) (ProjectMetrics, bool) {
	slug = CleanSlug(slug)
	if slug == "" {
		return ProjectMetrics{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.data.Projects {
		if p.Slug == slug && p.Public {
			return cloneProjectMetrics(p.ProjectMetrics), true
		}
	}
	return ProjectMetrics{}, false
}

// PublicAll devolve todos os projetos marcados como públicos.
func (s *MetricsStore) PublicAll() []ProjectMetrics {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ProjectMetrics, 0, len(s.data.Projects))
	for _, p := range s.data.Projects {
		if p.Public {
			out = append(out, cloneProjectMetrics(p.ProjectMetrics))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}

// AdminList devolve todos os projetos (públicos e privados) para o painel admin.
func (s *MetricsStore) AdminList() []AdminProjectMetrics {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AdminProjectMetrics, 0, len(s.data.Projects))
	for _, p := range s.data.Projects {
		out = append(out, AdminProjectMetrics{
			ProjectMetrics: cloneProjectMetrics(p.ProjectMetrics),
			HasToken:       p.TokenHash != "",
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}

// Upsert cria ou atualiza um projeto via painel admin (preservando o TokenHash).
func (s *MetricsStore) Upsert(in ProjectMetrics) (AdminProjectMetrics, error) {
	slug := CleanSlug(in.Slug)
	if slug == "" || !slugRe.MatchString(slug) {
		return AdminProjectMetrics{}, errors.New("slug inválido (use letras minúsculas, números e hífen)")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = slug
	}
	unit := strings.TrimSpace(in.UnitLabel)
	if unit == "" {
		unit = "assinantes"
	}
	if in.Subscribers < 0 {
		in.Subscribers = 0
	}
	if in.FounderGoal < 0 {
		in.FounderGoal = 0
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()

	for i := range s.data.Projects {
		if s.data.Projects[i].Slug == slug {
			s.data.Projects[i].Name = name
			s.data.Projects[i].Tagline = strings.TrimSpace(in.Tagline)
			s.data.Projects[i].Public = in.Public
			s.data.Projects[i].Subscribers = in.Subscribers
			s.data.Projects[i].FounderGoal = in.FounderGoal
			s.data.Projects[i].UnitLabel = unit
			s.data.Projects[i].StatusText = strings.TrimSpace(in.StatusText)
			if in.Extra != nil {
				s.data.Projects[i].Extra = cloneExtra(in.Extra)
			}
			s.data.Projects[i].UpdatedAt = now
			if err := s.persistLocked(); err != nil {
				return AdminProjectMetrics{}, err
			}
			return AdminProjectMetrics{
				ProjectMetrics: cloneProjectMetrics(s.data.Projects[i].ProjectMetrics),
				HasToken:       s.data.Projects[i].TokenHash != "",
			}, nil
		}
	}

	rec := storedProject{
		ProjectMetrics: ProjectMetrics{
			Slug:        slug,
			Name:        name,
			Tagline:     strings.TrimSpace(in.Tagline),
			Public:      in.Public,
			Subscribers: in.Subscribers,
			FounderGoal: in.FounderGoal,
			UnitLabel:   unit,
			StatusText:  strings.TrimSpace(in.StatusText),
			Extra:       cloneExtra(in.Extra),
			UpdatedAt:   now,
		},
	}
	s.data.Projects = append(s.data.Projects, rec)
	if err := s.persistLocked(); err != nil {
		return AdminProjectMetrics{}, err
	}
	return AdminProjectMetrics{
		ProjectMetrics: cloneProjectMetrics(rec.ProjectMetrics),
		HasToken:       false,
	}, nil
}

// Delete remove um projeto do catálogo de métricas.
func (s *MetricsStore) Delete(slug string) error {
	slug = CleanSlug(slug)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, p := range s.data.Projects {
		if p.Slug == slug {
			s.data.Projects = append(s.data.Projects[:i], s.data.Projects[i+1:]...)
			return s.persistLocked()
		}
	}
	return errors.New("projeto não encontrado")
}

// RotateToken gera um novo token de push (32 bytes hex) para o projeto e grava só o hash.
func (s *MetricsStore) RotateToken(slug string) (string, error) {
	slug = CleanSlug(slug)
	var buf [24]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	plain := "vhm_" + hex.EncodeToString(buf[:])
	hashed := hashToken(plain)

	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Projects {
		if s.data.Projects[i].Slug == slug {
			s.data.Projects[i].TokenHash = hashed
			if err := s.persistLocked(); err != nil {
				return "", err
			}
			return plain, nil
		}
	}
	return "", errors.New("projeto não encontrado")
}

// PushPayload permite que um serviço externo atualize suas métricas via token.
type PushPayload struct {
	Subscribers      *int           `json:"subscribers,omitempty"`
	DeltaSubscribers *int           `json:"deltaSubscribers,omitempty"`
	FounderGoal      *int           `json:"founderGoal,omitempty"`
	StatusText       *string        `json:"statusText,omitempty"`
	Extra            map[string]any `json:"extra,omitempty"`
}

var (
	errMetricsUnauthorized = errors.New("token inválido ou não configurado")
	errMetricsNotFound     = errors.New("projeto não encontrado")
)

// ApplyPush valida o token Bearer do projeto e aplica a atualização atomicamente.
func (s *MetricsStore) ApplyPush(slug, token string, in PushPayload) (ProjectMetrics, error) {
	slug = CleanSlug(slug)
	token = strings.TrimSpace(token)
	if slug == "" || token == "" {
		return ProjectMetrics{}, errMetricsUnauthorized
	}
	candHash := hashToken(token)

	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Projects {
		if s.data.Projects[i].Slug != slug {
			continue
		}
		if s.data.Projects[i].TokenHash == "" ||
			subtle.ConstantTimeCompare([]byte(s.data.Projects[i].TokenHash), []byte(candHash)) != 1 {
			return ProjectMetrics{}, errMetricsUnauthorized
		}
		p := &s.data.Projects[i]
		if in.Subscribers != nil {
			v := *in.Subscribers
			if v < 0 {
				v = 0
			}
			p.Subscribers = v
		}
		if in.DeltaSubscribers != nil {
			v := p.Subscribers + *in.DeltaSubscribers
			if v < 0 {
				v = 0
			}
			p.Subscribers = v
		}
		if in.FounderGoal != nil {
			v := *in.FounderGoal
			if v < 0 {
				v = 0
			}
			p.FounderGoal = v
		}
		if in.StatusText != nil {
			p.StatusText = strings.TrimSpace(*in.StatusText)
		}
		if len(in.Extra) > 0 {
			if p.Extra == nil {
				p.Extra = map[string]any{}
			}
			for k, v := range in.Extra {
				if len(p.Extra) >= 24 && p.Extra[k] == nil {
					continue // evita explosão de chaves arbitrárias
				}
				p.Extra[k] = v
			}
		}
		p.UpdatedAt = s.now()
		if err := s.persistLocked(); err != nil {
			return ProjectMetrics{}, err
		}
		return cloneProjectMetrics(p.ProjectMetrics), nil
	}
	return ProjectMetrics{}, errMetricsNotFound
}
