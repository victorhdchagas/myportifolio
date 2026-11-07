// Store: cadastro de chave de acesso por amigo + senha de admin, persistido
// em JSON (volume /data no container). Senhas nunca ficam em claro — só
// bcrypt. O campo Lookup (sha256 do secret) indexa a busca pra evitar
// comparar bcrypt contra todas as chaves.
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type KeyRecord struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Hash     []byte    `json:"hash"`   // bcrypt do secret
	Lookup   string    `json:"lookup"` // sha256 do secret (hex) — índice
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"lastUsed,omitempty"`
}

// PublicKeyRecord é o que a API devolve — sem segredos.
type PublicKeyRecord struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"lastUsed,omitempty"`
}

type storeData struct {
	AdminHash []byte      `json:"adminHash,omitempty"` // vazio = setup pendente
	Keys      []KeyRecord `json:"keys"`
}

type Store struct {
	mu   sync.Mutex
	path string
	data storeData
}

func OpenStore(path string) (*Store, error) {
	s := &Store{path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		s.data = storeData{Keys: []KeyRecord{}}
		return s, s.persistLocked() // cria o arquivo já, pra falhar cedo se /data não é gravável
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, fmt.Errorf("keys.json corrompido: %w", err)
	}
	return s, nil
}

// persistLocked escreve com rename atômico. Chamador precisa segurar mu.
func (s *Store) persistLocked() error {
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

// ---------------------------------------------------------------------------
// Admin.

func (s *Store) AdminConfigured() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.data.AdminHash) > 0
}

// SetAdmin define a senha no primeiro uso (setup). Depois disso, use
// SetAdminIfCurrent.
func (s *Store) SetAdmin(password string) error {
	if len(password) < 8 {
		return errors.New("senha de admin precisa de ao menos 8 caracteres")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data.AdminHash) > 0 {
		return errors.New("admin já configurado")
	}
	s.data.AdminHash = hash
	return s.persistLocked()
}

// SetAdminIfCurrent troca a senha exigindo a atual.
func (s *Store) SetAdminIfCurrent(current, nova string) error {
	if len(nova) < 8 {
		return errors.New("senha de admin precisa de ao menos 8 caracteres")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if bcrypt.CompareHashAndPassword(s.data.AdminHash, []byte(current)) != nil {
		return errors.New("senha atual incorreta")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(nova), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	s.data.AdminHash = hash
	return s.persistLocked()
}

func (s *Store) CheckAdmin(password string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data.AdminHash) == 0 {
		return false
	}
	return bcrypt.CompareHashAndPassword(s.data.AdminHash, []byte(password)) == nil
}

// ---------------------------------------------------------------------------
// Chaves de acesso.

const secretAlphabet = "abcdefghjkmnpqrstuvwxyz23456789" // sem 0/O/1/l/i

// GenerateSecret gera "xxxx-xxxx-xxxx-xxxx" (16 chars do alfabeto sem
// ambiguidade, ~79 bits) + o lookup sha256 correspondente.
func GenerateSecret() (secret, lookup string, err error) {
	var b []byte
	for len(b) < 16 {
		var r [1]byte
		if _, err := rand.Read(r[:]); err != nil {
			return "", "", err
		}
		// 248 = 8*31: descarta valores que enviesariam o módulo
		if r[0] >= 248 {
			continue
		}
		b = append(b, secretAlphabet[int(r[0])%len(secretAlphabet)])
	}
	secret = fmt.Sprintf("%s-%s-%s-%s", b[0:4], b[4:8], b[8:12], b[12:16])
	sum := sha256.Sum256([]byte(secret))
	return secret, hex.EncodeToString(sum[:]), nil
}

func (s *Store) CreateKey(name string) (secret, id string, err error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", errors.New("nome obrigatório")
	}
	secret, lookup, err := GenerateSecret()
	if err != nil {
		return "", "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.DefaultCost)
	if err != nil {
		return "", "", err
	}
	idRaw := make([]byte, 8)
	if _, err := rand.Read(idRaw); err != nil {
		return "", "", err
	}
	id = hex.EncodeToString(idRaw)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Keys = append(s.data.Keys, KeyRecord{
		ID: id, Name: name, Hash: hash, Lookup: lookup, Created: time.Now().UTC(),
	})
	if err := s.persistLocked(); err != nil {
		// desfaz em memória se não persistiu
		s.data.Keys = s.data.Keys[:len(s.data.Keys)-1]
		return "", "", err
	}
	return secret, id, nil
}

// CheckKey valida um secret (sha256 indexa, bcrypt confirma).
func (s *Store) CheckKey(secret string) (KeyRecord, bool) {
	sum := sha256.Sum256([]byte(secret))
	lookup := hex.EncodeToString(sum[:])

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.data.Keys {
		if k.Lookup != lookup {
			continue
		}
		if bcrypt.CompareHashAndPassword(k.Hash, []byte(secret)) == nil {
			return k, true
		}
	}
	return KeyRecord{}, false
}

func (s *Store) RevokeKey(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, k := range s.data.Keys {
		if k.ID == id {
			s.data.Keys = append(s.data.Keys[:i], s.data.Keys[i+1:]...)
			return s.persistLocked() == nil
		}
	}
	return false
}

func (s *Store) ListKeys() []PublicKeyRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PublicKeyRecord, 0, len(s.data.Keys))
	for _, k := range s.data.Keys {
		out = append(out, PublicKeyRecord{
			ID: k.ID, Name: k.Name, Created: k.Created, LastUsed: k.LastUsed,
		})
	}
	return out
}

func (s *Store) hasKey(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.data.Keys {
		if k.ID == id {
			return true
		}
	}
	return false
}

// TouchKeyBySecret registra o último uso. ts zero = agora.
func (s *Store) TouchKeyBySecret(secret string, ts time.Time) {
	sum := sha256.Sum256([]byte(secret))
	lookup := hex.EncodeToString(sum[:])
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, k := range s.data.Keys {
		if k.Lookup == lookup {
			s.data.Keys[i].LastUsed = ts
			_ = s.persistLocked()
			return
		}
	}
}

// EnsureDir garante que o diretório do store existe (é o volume /data).
func EnsureDir(path string) error {
	return os.MkdirAll(filepath.Dir(path), 0o700)
}
