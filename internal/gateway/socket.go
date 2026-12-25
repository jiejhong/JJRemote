package gateway

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jiejhong/JJRemote/internal/host"
)

const socketProtocol = "jjremote.v1"
const ticketLifetime = 20 * time.Second

type socketTicket struct {
	sid, origin string
	cid, panel  string
	principal   host.Principal
	after       int64
	expires     time.Time
}
type socketState struct {
	mu          sync.Mutex
	tickets     map[string]socketTicket
	active      int
	connections map[*websocket.Conn]struct{}
	closed      bool
	issued      int
	window      time.Time
}

func requestOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}
func (g *Gateway) socketTicket(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != requestOrigin(r) {
		writeError(w, 403, "invalid_origin")
		return
	}
	var in struct {
		AfterSeq int64 `json:"afterSeq"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	sid := r.PathValue("sid")
	cid := r.PathValue("cid")
	panel := ""
	p := principal(r)
	if cid != "" {
		c, ok := g.connection(w, r)
		if !ok {
			return
		}
		sid = c.Binding.SessionID
		panel = c.Binding.PanelID
	}
	if _, e := g.store.Events(r.Context(), sid, in.AfterSeq); e != nil {
		resultError(w, e)
		return
	}
	now := time.Now()
	g.socket.mu.Lock()
	if g.socket.tickets == nil {
		g.socket.tickets = map[string]socketTicket{}
	}
	for k, v := range g.socket.tickets {
		if !v.expires.After(now) {
			delete(g.socket.tickets, k)
		}
	}
	if now.Sub(g.socket.window) >= time.Minute {
		g.socket.window = now
		g.socket.issued = 0
	}
	if g.socket.closed || g.socket.issued >= 64 || len(g.socket.tickets) >= 32 || g.socket.active >= 16 {
		g.socket.mu.Unlock()
		writeError(w, 429, "stream_limit")
		return
	}
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		g.socket.mu.Unlock()
		writeError(w, 500, "internal_error")
		return
	}
	tok := base64.RawURLEncoding.EncodeToString(b[:])
	g.socket.tickets[tok] = socketTicket{sid: sid, origin: requestOrigin(r), cid: cid, panel: panel, principal: p, after: in.AfterSeq, expires: now.Add(ticketLifetime)}
	g.socket.issued++
	g.socket.mu.Unlock()
	writeJSON(w, 201, map[string]any{"ticket": tok, "expiresInSeconds": int(ticketLifetime.Seconds()), "protocol": socketProtocol})
}
func (g *Gateway) socketEvents(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != requestOrigin(r) || r.URL.RawQuery != "" {
		writeError(w, 403, "invalid_origin")
		return
	}
	protocols := websocket.Subprotocols(r)
	if len(protocols) != 2 || protocols[0] != socketProtocol || !strings.HasPrefix(protocols[1], "ticket.") {
		writeError(w, 401, "unauthorized")
		return
	}
	token := strings.TrimPrefix(protocols[1], "ticket.")
	g.socket.mu.Lock()
	t, ok := g.socket.tickets[token]
	delete(g.socket.tickets, token)
	if !ok || !t.expires.After(time.Now()) || (t.cid != "" && t.cid != r.PathValue("cid") || t.cid == "" && (r.PathValue("cid") != "" || t.sid != r.PathValue("sid"))) || t.origin != requestOrigin(r) {
		g.socket.mu.Unlock()
		writeError(w, 401, "unauthorized")
		return
	}
	if g.socket.closed || g.socket.active >= 16 {
		g.socket.mu.Unlock()
		writeError(w, 429, "stream_limit")
		return
	}
	g.socket.active++
	g.socket.mu.Unlock()
	defer func() { g.socket.mu.Lock(); g.socket.active--; g.socket.mu.Unlock() }()
	u := websocket.Upgrader{HandshakeTimeout: 3 * time.Second, ReadBufferSize: 1024, WriteBufferSize: 4096, Subprotocols: []string{socketProtocol}, CheckOrigin: func(q *http.Request) bool { return q.Header.Get("Origin") == requestOrigin(q) }}
	c, e := u.Upgrade(w, r, nil)
	if e != nil {
		return
	}
	g.socket.mu.Lock()
	if g.socket.closed {
		g.socket.mu.Unlock()
		c.Close()
		return
	}
	if g.socket.connections == nil {
		g.socket.connections = map[*websocket.Conn]struct{}{}
	}
	g.socket.connections[c] = struct{}{}
	g.socket.mu.Unlock()
	defer func() { c.Close(); g.socket.mu.Lock(); delete(g.socket.connections, c); g.socket.mu.Unlock() }()
	c.SetReadLimit(1024)
	_ = c.SetReadDeadline(time.Now().Add(45 * time.Second))
	c.SetPongHandler(func(string) error { return c.SetReadDeadline(time.Now().Add(45 * time.Second)) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			_, _, err := c.ReadMessage()
			if err != nil {
				return
			}
			return /* read-only stream: any application input closes */
		}
	}()
	cursor := t.after
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	// One bounded DB page, no transaction held while sending. Slow sockets cannot
	// block producer transactions or allocate an unbounded subscriber queue.
	send := func() bool {
		if t.cid != "" {
			if g.hosts == nil {
				return false
			}
			if _, e := g.hosts.Read(t.principal, t.cid); e != nil {
				return false
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		p, e := g.store.Events(ctx, t.sid, cursor)
		cancel()
		if t.cid != "" {
			p = filterEvents(p, t.panel)
		}
		_ = c.SetWriteDeadline(time.Now().Add(3 * time.Second))
		if e != nil {
			_ = c.WriteJSON(map[string]any{"type": "resync", "sessionId": t.sid})
			return false
		}
		if len(p.Events) == 0 {
			return true
		}
		if e = c.WriteJSON(map[string]any{"type": "events", "page": p}); e != nil {
			return false
		}
		cursor = p.Events[len(p.Events)-1].Seq
		return true
	}
	if e = c.WriteJSON(map[string]any{"type": "ready", "sessionId": t.sid, "afterSeq": t.after, "schemaVersion": 1}); e != nil {
		return
	}
	if !send() {
		return
	}
	for {
		select {
		case <-done:
			return
		case <-r.Context().Done():
			return
		case <-tick.C:
			if !send() {
				return
			}
		case <-ping.C:
			_ = c.SetWriteDeadline(time.Now().Add(3 * time.Second))
			if c.WriteJSON(map[string]any{"type": "heartbeat", "sessionId": t.sid, "cursor": cursor}) != nil {
				return
			}
			if c.WriteControl(websocket.PingMessage, []byte(strconv.FormatInt(cursor, 10)), time.Now().Add(3*time.Second)) != nil {
				return
			}
		}
	}
}

// CloseStreams closes only this Gateway's authenticated upgraded sockets on shutdown.
func (g *Gateway) CloseStreams() {
	g.socket.mu.Lock()
	defer g.socket.mu.Unlock()
	g.socket.closed = true
	g.socket.tickets = nil
	for c := range g.socket.connections {
		_ = c.Close()
	}
}
