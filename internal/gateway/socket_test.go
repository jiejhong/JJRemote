package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jiejhong/JJRemote/internal/plugin"
	"github.com/jiejhong/JJRemote/internal/session"
)

func TestScopedWSSReplay(t *testing.T) {
	ctx := context.Background()
	r, _ := plugin.Builtins()
	s, e := session.Open(filepath.Join(t.TempDir(), "db"), r)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a, _ := s.Create(ctx, "A")
	b, _ := s.Create(ctx, "B")
	const owner = "local-test-owner-token-abcdefghijklmnopqrstuvwxyz"
	h, e := New(s, r, owner, "")
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewTLSServer(h)
	defer server.Close()
	client := server.Client()
	dial := websocket.Dialer{TLSClientConfig: client.Transport.(*http.Transport).TLSClientConfig.Clone(), HandshakeTimeout: 3 * time.Second}
	origin := server.URL
	socketBase := "wss" + strings.TrimPrefix(server.URL, "https") + "/api/v1/sessions/"
	ticket := func(sid string, after int64, authorization, originHeader string, want int) string {
		p, _ := json.Marshal(map[string]int64{"afterSeq": after})
		req, _ := http.NewRequest("POST", server.URL+"/api/v1/sessions/"+sid+"/stream-ticket", bytes.NewReader(p))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", originHeader)
		if authorization != "" {
			req.Header.Set("Authorization", "Bearer "+authorization)
		}
		res, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("ticket %d != %d", res.StatusCode, want)
		}
		var v struct{ Ticket string }
		_ = json.NewDecoder(res.Body).Decode(&v)
		return v.Ticket
	}
	open := func(sid, tok, orig string, want int) *websocket.Conn {
		d := dial
		d.Subprotocols = []string{socketProtocol, "ticket." + tok}
		hdr := http.Header{"Origin": []string{orig}}
		c, res, e := d.Dial(socketBase+sid+"/stream", hdr)
		if res == nil || res.StatusCode != want {
			t.Fatalf("socket want %d got %v err %v", want, res, e)
		}
		if want != 101 {
			res.Body.Close()
			return nil
		}
		if e != nil || c.Subprotocol() != socketProtocol {
			t.Fatal(e)
		}
		_ = c.SetReadDeadline(time.Now().Add(4 * time.Second))
		return c
	}
	ticket(a.ID, 1, "", origin, 401)
	ticket(a.ID, 1, owner, "https://foreign.invalid", 403)
	ticket(a.ID, 9, owner, origin, 409)
	wrong := ticket(a.ID, 1, owner, origin, 201)
	open(b.ID, wrong, origin, 401)
	open(a.ID, wrong, origin, 401)
	tok := ticket(a.ID, 1, owner, origin, 201)
	open(a.ID, tok, "https://foreign.invalid", 403)
	c := open(a.ID, tok, origin, 101)
	defer c.Close()
	open(a.ID, tok, origin, 401)
	var frame struct {
		Type      string
		Page      session.EventPage
		SessionID string
	}
	if e = c.ReadJSON(&frame); e != nil || frame.Type != "ready" || frame.SessionID != a.ID {
		t.Fatal(frame, e)
	}
	p, e := s.AddPanel(ctx, a.ID, "demo.echo", json.RawMessage("{}"))
	if e != nil {
		t.Fatal(e)
	}
	if e = s.SetClosed(ctx, a.ID, p.ID, true); e != nil {
		t.Fatal(e)
	}
	if e = c.ReadJSON(&frame); e != nil || frame.Type != "events" || len(frame.Page.Events) != 2 || frame.Page.AfterSeq != 1 || frame.Page.Events[1].ID != a.ID+":3" {
		t.Fatal(frame, e)
	}
	c.Close()
	tok = ticket(a.ID, 2, owner, origin, 201)
	c2 := open(a.ID, tok, origin, 101)
	defer c2.Close()
	_ = c2.ReadJSON(&frame)
	if e = c2.ReadJSON(&frame); e != nil || len(frame.Page.Events) != 1 || frame.Page.Events[0].Type != "panel.closed" {
		t.Fatal(frame, e)
	}
	// Read-only transport rejects client application frames, and a writer never waits for a slow reader.
	if e = c2.WriteMessage(websocket.TextMessage, []byte("not a command")); e != nil {
		t.Fatal(e)
	}
	if _, _, e = c2.ReadMessage(); e == nil {
		t.Fatal("accepted client application message")
	}
}
