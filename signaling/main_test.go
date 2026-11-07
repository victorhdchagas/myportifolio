package main

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

// fakeSender registra tudo que o hub tentaria entregar a um cliente.
type fakeSender struct {
	mu   sync.Mutex
	msgs []map[string]any
}

func (f *fakeSender) SendJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, m)
	return nil
}

func (f *fakeSender) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.msgs)
}

func (f *fakeSender) last(t *testing.T) map[string]any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.msgs) == 0 {
		t.Fatal("nenhuma mensagem enviada")
	}
	return f.msgs[len(f.msgs)-1]
}

func newHub() *Hub {
	return &Hub{rooms: make(map[string]map[string]*peer)}
}

func TestJoinSalaVaziaNaoTemPeers(t *testing.T) {
	h := newHub()
	s := &fakeSender{}
	peers := h.Join("sala", "a", s)
	if len(peers) != 0 {
		t.Fatalf("esperava 0 peers, veio %d", len(peers))
	}
}

func TestJoinRetornaPeersExistentesComEstadoDeCompartilhamento(t *testing.T) {
	h := newHub()
	a := &fakeSender{}
	h.Join("sala", "a", a)
	h.SetSharing("sala", "a", true)

	b := &fakeSender{}
	peers := h.Join("sala", "b", b)
	if len(peers) != 1 || peers[0].ID != "a" || !peers[0].Sharing {
		t.Fatalf("esperava peer a compartilhando, veio %+v", peers)
	}
	// quem já estava recebe o anúncio do novato
	msg := a.last(t)
	if msg["type"] != "peer-joined" || msg["id"] != "b" {
		t.Fatalf("esperava peer-joined b, veio %v", msg)
	}
}

func TestSetSharingNotificaOsOutros(t *testing.T) {
	h := newHub()
	a, b := &fakeSender{}, &fakeSender{}
	h.Join("sala", "a", a)
	h.Join("sala", "b", b)

	h.SetSharing("sala", "b", true)

	msg := a.last(t)
	if msg["type"] != "peer-sharing" || msg["id"] != "b" || msg["value"] != true {
		t.Fatalf("esperava peer-sharing b=true, veio %v", msg)
	}
	// quem compartilhou não recebe o próprio anúncio
	if b.count() != 0 {
		t.Fatalf("b não deveria receber próprios anúncios: %v", b.msgs)
	}
}

func TestRelayEntregaSoAoDestinatario(t *testing.T) {
	h := newHub()
	a, b, c := &fakeSender{}, &fakeSender{}, &fakeSender{}
	h.Join("sala", "a", a)
	h.Join("sala", "b", b)
	h.Join("outra", "c", c)

	err := h.Relay("sala", "a", "b", json.RawMessage(`{"kind":"offer","sdp":"x"}`))
	if err != nil {
		t.Fatalf("relay falhou: %v", err)
	}

	msg := b.last(t)
	if msg["type"] != "relay" || msg["from"] != "a" || msg["data"].(map[string]any)["kind"] != "offer" {
		t.Fatalf("relay errado para b: %v", msg)
	}
	if c.count() != 0 {
		t.Fatal("c (outra sala) não deveria receber nada")
	}
	if err := h.Relay("sala", "a", "fantasma", nil); err == nil {
		t.Fatal("relay para peer inexistente deveria dar erro")
	}
}

func TestLeaveNotificaELimpaSala(t *testing.T) {
	h := newHub()
	a, b := &fakeSender{}, &fakeSender{}
	h.Join("sala", "a", a)
	h.Join("sala", "b", b)

	h.Leave("sala", "a")

	msg := b.last(t)
	if msg["type"] != "peer-left" || msg["id"] != "a" {
		t.Fatalf("esperava peer-left a, veio %v", msg)
	}
	h.mu.Lock()
	if len(h.rooms) != 1 || len(h.rooms["sala"]) != 1 {
		t.Fatalf("sala deveria ter só b: %v", h.rooms)
	}
	h.mu.Unlock()

	h.Leave("sala", "b")
	h.mu.Lock()
	if len(h.rooms) != 0 {
		t.Fatalf("sala vazia deveria ser removida: %v", h.rooms)
	}
	h.mu.Unlock()
}

func TestCheckPassword(t *testing.T) {
	cases := []struct {
		got, want string
		ok        bool
	}{
		{"certa", "certa", true},
		{"errada", "certa", false},
		{"qualquer", "", false}, // sem senha configurada: fail closed
		{"", "certa", false},
		{"", "", false},
	}
	for _, c := range cases {
		if got := CheckPassword(c.got, c.want); got != c.ok {
			t.Errorf("CheckPassword(%q, %q) = %v, queria %v", c.got, c.want, got, c.ok)
		}
	}
}

func TestNewIDUnicoEHex(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		id := NewID()
		if seen[id] {
			t.Fatalf("id repetido: %s", id)
		}
		seen[id] = true
		if len(id) != 16 || strings.ContainsAny(id, "ghijklmnopqrstuvwxyz") {
			t.Fatalf("id deveria ser 16 chars hex: %s", id)
		}
	}
}
