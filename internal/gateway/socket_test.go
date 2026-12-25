package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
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
	// The stream page grouping is not the protocol guarantee; exact contiguous
	// sequence/identity and cursor are. Actively force both delivery patterns.
	readEvents := func(conn *websocket.Conn, after, through int64) int {
		t.Helper()
		cursor := after
		pages := 0
		kinds := []string{"panel.created", "panel.closed"}
		for cursor < through {
			if e := conn.ReadJSON(&frame); e != nil || frame.Type != "events" || frame.Page.AfterSeq != cursor || frame.Page.SessionID != a.ID || len(frame.Page.Events) == 0 {
				t.Fatal(frame, e)
			}
			pages++
			for _, event := range frame.Page.Events {
				cursor++
				if cursor > through || event.Seq != cursor || event.SessionID != a.ID || event.ID != a.ID+":"+strconv.FormatInt(cursor, 10) || event.Type != kinds[cursor-2] {
					t.Fatal("non-contiguous or wrong event", event)
				}
			}
		}
		return pages
	}
	p, e := s.AddPanel(ctx, a.ID, "demo.echo", json.RawMessage("{}"))
	if e != nil {
		t.Fatal(e)
	}
	// First commit delivered before the second can exist: forced split pages.
	if readEvents(c, 1, 2) != 1 {
		t.Fatal("expected first committed event")
	}
	if e = s.SetClosed(ctx, a.ID, p.ID, true); e != nil {
		t.Fatal(e)
	}
	if readEvents(c, 2, 3) != 1 {
		t.Fatal("expected second committed event")
	}
	c.Close()

	// Both entries now durable before connecting: the same two entries replay
	// in one page, with identical order/IDs and no missing or repeated event.
	all := open(a.ID, ticket(a.ID, 1, owner, origin, 201), origin, 101)
	defer all.Close()
	if e = all.ReadJSON(&frame); e != nil || frame.Type != "ready" || frame.SessionID != a.ID {
		t.Fatal(frame, e)
	}
	if readEvents(all, 1, 3) != 1 {
		t.Fatal("expected replay of both committed events in one bounded page")
	}
	all.Close()

	tok = ticket(a.ID, 2, owner, origin, 201)
	c2 := open(a.ID, tok, origin, 101)
	defer c2.Close()
	if e = c2.ReadJSON(&frame); e != nil || frame.Type != "ready" || frame.SessionID != a.ID {
		t.Fatal(frame, e)
	}
	if readEvents(c2, 2, 3) != 1 {
		t.Fatal("expected exact cursor replay")
	}
	// Read-only transport rejects client application frames, and a writer never waits for a slow reader.
	if e = c2.WriteMessage(websocket.TextMessage, []byte("not a command")); e != nil {
		t.Fatal(e)
	}
	if _, _, e = c2.ReadMessage(); e == nil {
		t.Fatal("accepted client application message")
	}
}
