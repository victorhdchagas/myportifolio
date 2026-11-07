package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "keys.json")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatalf("abrir store: %v", err)
	}
	return s
}

func TestStoreComecaEmModoSetup(t *testing.T) {
	s := openTestStore(t)
	if s.AdminConfigured() {
		t.Fatal("store novo não deveria ter admin configurado")
	}
	if s.CheckAdmin("qualquer") {
		t.Fatal("store novo não deveria autenticar admin")
	}
}

func TestStoreDefineEVerificaAdmin(t *testing.T) {
	s := openTestStore(t)
	if err := s.SetAdmin("senha-forte-123"); err != nil {
		t.Fatalf("SetAdmin: %v", err)
	}
	if !s.AdminConfigured() {
		t.Fatal("admin deveria estar configurado")
	}
	if !s.CheckAdmin("senha-forte-123") {
		t.Fatal("senha certa deveria passar")
	}
	if s.CheckAdmin("errada") {
		t.Fatal("senha errada deveria falhar")
	}

	// redefinir exige a senha atual
	if err := s.SetAdminIfCurrent("errada", "nova"); err == nil {
		t.Fatal("troca com senha atual errada deveria falhar")
	}
	if err := s.SetAdminIfCurrent("senha-forte-123", "nova-senha"); err != nil {
		t.Fatalf("troca com senha certa: %v", err)
	}
	if !s.CheckAdmin("nova-senha") || s.CheckAdmin("senha-forte-123") {
		t.Fatal("troca de senha não aplicou")
	}
}

func TestStoreCRUDDeChaves(t *testing.T) {
	s := openTestStore(t)

	sec1, id1, err := s.CreateKey("João")
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if len(sec1) != 19 { // xxxx-xxxx-xxxx-xxxx
		t.Fatalf("secret com formato inesperado: %q", sec1)
	}
	if _, ok := s.CheckKey(sec1); !ok {
		t.Fatal("secret recém-criado deveria validar")
	}
	if _, ok := s.CheckKey("chave-inexistente"); ok {
		t.Fatal("secret aleatório não deveria validar")
	}

	if _, _, err := s.CreateKey(""); err == nil {
		t.Fatal("chave sem nome deveria ser rejeitada")
	}

	sec2, _, _ := s.CreateKey("Maria")
	if sec1 == sec2 {
		t.Fatal("secrets devem ser únicos")
	}

	keys := s.ListKeys()
	if len(keys) != 2 || keys[0].Name == keys[1].Name {
		t.Fatalf("esperava João e Maria: %+v", keys)
	}
	for _, k := range keys {
		if k.ID == "" || k.Created.IsZero() {
			t.Fatalf("registro público incompleto: %+v", k)
		}
	}

	if !s.RevokeKey(id1) {
		t.Fatal("revogar chave existente deveria funcionar")
	}
	if s.RevokeKey(id1) {
		t.Fatal("revogar duas vezes deveria falhar")
	}
	if _, ok := s.CheckKey(sec1); ok {
		t.Fatal("chave revogada não deveria validar")
	}
	if _, ok := s.CheckKey(sec2); !ok {
		t.Fatal("revogar João não pode afetar Maria")
	}
}

func TestStoreLastUsed(t *testing.T) {
	s := openTestStore(t)
	sec, _, _ := s.CreateKey("João")

	before := time.Now().Add(-time.Minute)
	s.TouchKeyBySecret(sec, before)
	if got := s.ListKeys()[0].LastUsed; !got.Equal(before) {
		t.Fatalf("LastUsed manual: %v ≠ %v", got, before)
	}

	s.TouchKeyBySecret(sec, time.Time{}) // vazio = agora
	if got := s.ListKeys()[0].LastUsed; got.Before(before) {
		t.Fatalf("LastUsed deveria avançar: %v", got)
	}
}

func TestStorePersisteEntreAberturas(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keys.json")

	s1, _ := OpenStore(path)
	s1.SetAdmin("admin-senha")
	sec, id, _ := s1.CreateKey("João")
	s1.RevokeKey("") // no-op não deve persistir erro nenhum

	s2, err := OpenStore(path)
	if err != nil {
		t.Fatalf("reabrir: %v", err)
	}
	if !s2.AdminConfigured() || !s2.CheckAdmin("admin-senha") {
		t.Fatal("admin deveria sobreviver ao reload")
	}
	if _, ok := s2.CheckKey(sec); !ok {
		t.Fatal("chave deveria sobreviver ao reload")
	}
	if !s2.hasKey(id) {
		t.Fatal("id deveria sobreviver ao reload")
	}
}

func TestStoreArquivoAtomicoSoTemporariosSobram(t *testing.T) {
	dir := t.TempDir()
	s, _ := OpenStore(filepath.Join(dir, "keys.json"))
	s.SetAdmin("x")
	entries, _ := os.ReadDir(dir)
	// só keys.json deve existir (tmp renomeado)
	if len(entries) != 1 || entries[0].Name() != "keys.json" {
		t.Fatalf("esperava só keys.json, achei %v", entries)
	}
}

func TestGenerateSecretFormato(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		sec, lookup, err := GenerateSecret()
		if err != nil {
			t.Fatal(err)
		}
		if len(sec) != 19 {
			t.Fatalf("formato: %q", sec)
		}
		if seen[sec] {
			t.Fatalf("repetido: %s", sec)
		}
		seen[sec] = true
		if lookup == "" {
			t.Fatal("lookup deveria vir preenchido")
		}
	}
}
