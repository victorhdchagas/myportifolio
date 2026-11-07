// Servidor de sinalização WebRTC para compartilhamento de tela entre amigos.
//
// Roda junto do nginx no mesmo container (ver docker-entrypoint.sh) e só faz
// uma coisa: salas com relay de mensagens (offer/answer/candidate). A mídia
// em si é P2P — nada de vídeo passa por aqui.
//
// Endpoint escondido atrás do nginx em /reuniao/ws, protegido por senha:
// a primeira mensagem do cliente precisa ser {"type":"join","room":...,"pass":...}
// e a senha é comparada com a env SCREENSHARE_PASSWORD (fail closed: sem env,
// ninguém entra).
package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// ---------------------------------------------------------------------------
// Hub: salas + peers, sem nada de WebSocket (testável com Senders falsos).

// Sender entrega uma mensagem a um cliente conectado.
type Sender interface {
	SendJSON(v any) error
}

// PeerState é o estado de um peer, mandado a quem entra na sala.
type PeerState struct {
	ID      string `json:"id"`
	Sharing bool   `json:"sharing"`
}

type peer struct {
	id      string
	room    string
	sharing bool
	sender  Sender
}

type Hub struct {
	mu    sync.Mutex
	rooms map[string]map[string]*peer // room -> id -> peer
}

func (h *Hub) Join(room, id string, s Sender) []PeerState {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rooms == nil {
		h.rooms = make(map[string]map[string]*peer)
	}
	if h.rooms[room] == nil {
		h.rooms[room] = make(map[string]*peer)
	}
	peers := make([]PeerState, 0, len(h.rooms[room]))
	for pid, p := range h.rooms[room] {
		peers = append(peers, PeerState{ID: pid, Sharing: p.sharing})
	}
	h.rooms[room][id] = &peer{id: id, room: room, sender: s}
	h.broadcastLocked(room, id, serverMsg{Type: "peer-joined", ID: id})
	return peers
}

func (h *Hub) Leave(room, id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	roomPeers, ok := h.rooms[room]
	if !ok {
		return
	}
	if _, ok := roomPeers[id]; !ok {
		return
	}
	delete(roomPeers, id)
	if len(roomPeers) == 0 {
		delete(h.rooms, room)
		return
	}
	h.broadcastLocked(room, id, serverMsg{Type: "peer-left", ID: id})
}

func (h *Hub) SetSharing(room, id string, sharing bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.rooms[room][id]
	if !ok || p.sharing == sharing {
		return
	}
	p.sharing = sharing
	v := sharing
	h.broadcastLocked(room, id, serverMsg{Type: "peer-sharing", ID: id, Value: &v})
}

func (h *Hub) Relay(room, from, to string, data json.RawMessage) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.rooms[room][to]
	if !ok {
		return errUnknownPeer
	}
	return p.sender.SendJSON(serverMsg{Type: "relay", From: from, Data: data})
}

func (h *Hub) broadcastLocked(room, exceptID string, msg serverMsg) {
	for id, p := range h.rooms[room] {
		if id == exceptID {
			continue
		}
		if err := p.sender.SendJSON(msg); err != nil {
			log.Printf("hub: falha ao enviar para %s: %v", id, err)
		}
	}
}

// ---------------------------------------------------------------------------
// Senha e IDs.

// CheckPassword compara em tempo constante. Sem senha configurada, nega tudo.
func CheckPassword(got, want string) bool {
	if want == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// NewID gera um id hex de 16 chars (8 bytes aleatórios).
func NewID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand não falha na prática
	}
	return hex.EncodeToString(b)
}

// ---------------------------------------------------------------------------
// Protocolo.

// clientMsg é tudo que o cliente pode mandar.
type clientMsg struct {
	Type  string          `json:"type"` // join | sharing | relay
	Room  string          `json:"room,omitempty"`
	Pass  string          `json:"pass,omitempty"`
	Value bool            `json:"value,omitempty"` // sharing
	To    string          `json:"to,omitempty"`    // relay
	Data  json.RawMessage `json:"data,omitempty"`  // relay
}

// serverMsg é tudo que o servidor manda.
type serverMsg struct {
	Type  string          `json:"type"` // joined | peer-joined | peer-left | peer-sharing | relay | error
	ID    string          `json:"id,omitempty"`
	Peers *[]PeerState    `json:"peers,omitempty"` // só no joined (mesmo vazio: [])
	Value *bool           `json:"value,omitempty"` // só no peer-sharing (false conta!)
	From  string          `json:"from,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	Msg   string          `json:"msg,omitempty"`
}

// ---------------------------------------------------------------------------
// Camada WebSocket.

type errUnknownPeerStruct struct{}

func (errUnknownPeerStruct) Error() string { return "peer desconhecido" }

var errUnknownPeer error = errUnknownPeerStruct{}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
}

// wsSender serializa escritas num canal; o write pump é a única goroutine
// que toca no conn (exigência do gorilla/websocket).
type wsSender struct {
	send chan serverMsg
}

func (w *wsSender) SendJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var m serverMsg
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	select {
	case w.send <- m:
		return nil
	default:
		return errSlowConsumer
	}
}

type errSlowConsumerStruct struct{}

func (errSlowConsumerStruct) Error() string { return "consumidor lento, mensagem descartada" }

var errSlowConsumer error = errSlowConsumerStruct{}

func handleWS(hub *Hub, password string, w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ws: upgrade falhou: %v", err)
		return
	}
	defer conn.Close()

	sender := &wsSender{send: make(chan serverMsg, 64)}
	done := make(chan struct{})
	var closeDone sync.Once
	stopPump := func() { closeDone.Do(func() { close(done) }) }

	// write pump: serializa mensagens e pings num só writer.
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case m := <-sender.send:
				if err := conn.WriteJSON(m); err != nil {
					stopPump()
					return
				}
			case <-ticker.C:
				if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
					stopPump()
					return
				}
			}
		}
	}()

	fail := func(msg string) {
		select {
		case sender.send <- serverMsg{Type: "error", Msg: msg}:
		default:
		}
		time.Sleep(100 * time.Millisecond) // dá tempo do write pump enviar
		closeIfOpen(conn)
		stopPump()
	}

	// Primeira mensagem obrigatoriamente é join com a senha.
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var first clientMsg
	if err := conn.ReadJSON(&first); err != nil || first.Type != "join" {
		fail("primeira mensagem deve ser join")
		return
	}
	if first.Room == "" {
		fail("sala obrigatória")
		return
	}
	if !CheckPassword(first.Pass, password) {
		fail("senha inválida")
		return
	}
	room := first.Room
	id := NewID()

	peers := hub.Join(room, id, sender)
	sender.SendJSON(serverMsg{Type: "joined", ID: id, Peers: &peers})

	conn.SetReadLimit(1 << 20) // 1 MiB: SDP cabe com folga
	conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	defer hub.Leave(room, id)

	for {
		var msg clientMsg
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}
		conn.SetReadDeadline(time.Now().Add(60 * time.Second))

		switch msg.Type {
		case "sharing":
			hub.SetSharing(room, id, msg.Value)
		case "relay":
			if msg.To == "" {
				continue
			}
			if err := hub.Relay(room, id, msg.To, msg.Data); err != nil {
				sender.SendJSON(serverMsg{Type: "error", Msg: "destino não está mais na sala"})
			}
		default:
			// ignora o que não conhece — cliente novo não derruba os antigos
		}
	}
}

func closeIfOpen(conn *websocket.Conn) {
	conn.WriteControl(
		websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
		time.Now().Add(time.Second),
	)
}

// ---------------------------------------------------------------------------
// main.

func main() {
	addr := flag.String("addr", envOr("SCREENSHARE_ADDR", ":8080"), "endereço de escuta")
	flag.Parse()

	password := os.Getenv("SCREENSHARE_PASSWORD")
	if password == "" {
		// Não derruba o container: a página funciona, mas ninguém entra.
		log.Printf("aviso: SCREENSHARE_PASSWORD não configurada — todo join será negado")
	}

	hub := &Hub{rooms: make(map[string]map[string]*peer)}
	// Qualquer path serve: o nginx é quem roteia (location = /reuniao/ws) e
	// este processo só é alcançável de dentro do container.
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		handleWS(hub, password, w, r)
	})

	log.Printf("signaling escutando em %s", *addr)
	if err := http.ListenAndServe(*addr, nil); err != nil {
		log.Fatalf("servidor caiu: %v", err)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
