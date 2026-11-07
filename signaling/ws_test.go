package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func newWSServer(t *testing.T) (*httptest.Server, *Store) {
	t.Helper()
	store, err := OpenStore(t.TempDir() + "/keys.json")
	if err != nil {
		t.Fatal(err)
	}
	hub := &Hub{rooms: make(map[string]map[string]*peer)}
	srv := httptest.NewServer(buildMux(store, hub))
	t.Cleanup(srv.Close)
	return srv, store
}

func dialWS(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial(
		strings.Replace(srv.URL, "http", "ws", 1)+"/reuniao/ws", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { ws.Close() })
	return ws
}

func readWithTimeout(t *testing.T, ws *websocket.Conn, what string) serverMsg {
	t.Helper()
	if err := ws.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var m serverMsg
	if err := ws.ReadJSON(&m); err != nil {
		t.Fatalf("ler %s: %v", what, err)
	}
	return m
}

func TestWSJoinChaveValida(t *testing.T) {
	srv, store := newWSServer(t)
	secret, _, err := store.CreateKey("João")
	if err != nil {
		t.Fatal(err)
	}

	ws := dialWS(t, srv)
	if err := ws.WriteJSON(clientMsg{Type: "join", Room: "r", Pass: secret}); err != nil {
		t.Fatal(err)
	}
	joined := readWithTimeout(t, ws, "joined")
	if joined.Type != "joined" || joined.ID == "" || joined.Peers == nil {
		t.Fatalf("joined errado: %+v", joined)
	}
}

func TestWSJoinChaveInvalidaRecebeErro(t *testing.T) {
	srv, _ := newWSServer(t)

	ws := dialWS(t, srv)
	if err := ws.WriteJSON(clientMsg{Type: "join", Room: "r", Pass: "xxxx-xxxx-xxxx-xxxx"}); err != nil {
		t.Fatal(err)
	}
	m := readWithTimeout(t, ws, "error")
	if m.Type != "error" || m.Msg == "" {
		t.Fatalf("esperava error com mensagem, veio %+v", m)
	}
}

// Regressão do read limit pré-auth: um frame gigante ANTES do join não pode
// ser bufferizado, tem que derrubar a conexão — e o servidor segue vivo.
func TestWSPrimeiraMensagemOversizeNaoDerrubaServidor(t *testing.T) {
	srv, store := newWSServer(t)
	secret, _, _ := store.CreateKey("João")

	// 128 KiB de "chave": acima do limite de 64 KiB do primeiro read
	ws := dialWS(t, srv)
	big := strings.Repeat("x", 128*1024)
	if err := ws.WriteMessage(websocket.TextMessage,
		[]byte(`{"type":"join","room":"r","pass":"`+big+`"}`)); err != nil {
		t.Fatal(err)
	}
	// a conexão termina (close do limite ou do fail) — qualquer leitura
	// subsequente erro dentro do deadline
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			break // conexão encerrada: é o esperado
		}
	}

	// o servidor sobreviveu: um join válido logo depois funciona
	ok := dialWS(t, srv)
	if err := ok.WriteJSON(clientMsg{Type: "join", Room: "r", Pass: secret}); err != nil {
		t.Fatal(err)
	}
	if m := readWithTimeout(t, ok, "joined"); m.Type != "joined" {
		t.Fatalf("servidor deveria seguir vivo: %+v", m)
	}
}

// Regressão do write pump: várias conexões com join inválido em sequência
// (o caminho do fail) não podem causar panic por escrita concorrente.
func TestWSFailEmRajadaNaoPane(t *testing.T) {
	srv, _ := newWSServer(t)
	for i := 0; i < 10; i++ {
		ws := dialWS(t, srv)
		if err := ws.WriteJSON(clientMsg{Type: "join", Room: "r", Pass: "invalida"}); err != nil {
			t.Fatal(err)
		}
	}
	// se o processo não entrou em panic e ainda responde, passou
	good := dialWS(t, srv)
	_ = good.WriteJSON(clientMsg{Type: "ping"})
	// sem join, o servidor fecha por timeout/deadline — só não pode pânico
}
