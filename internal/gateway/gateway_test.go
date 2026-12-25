package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jiejhong/JJRemote/internal/plugin"
	"github.com/jiejhong/JJRemote/internal/session"
)

func TestLocalWorkbenchLifecycle(t *testing.T) {
	r, e := plugin.Builtins()
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "db.sqlite")
	s, e := session.Open(path, r)
	if e != nil {
		t.Fatal(e)
	}
	const token = "local-fixture-owner-abcdefghijklmnopqrstuvwxyz"
	h, e := New(s, r, token, "")
	if e != nil {
		t.Fatal(e)
	}
	call := func(method, p, auth, origin, host string, body any, status int) []byte {
		t.Helper()
		raw := []byte(nil)
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, p, bytes.NewReader(raw))
		req.Host = host
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: want %d got %d %s", method, p, status, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	local := func(method, p string, body any, status int) []byte {
		t.Helper()
		return call(method, p, token, "", "127.0.0.1:8314", body, status)
	}
	call("GET", "/healthz", "", "", "127.0.0.1:8314", nil, 200)
	call("GET", "/api/v1/sessions", "", "", "127.0.0.1:8314", nil, 401)
	call("GET", "/api/v1/sessions", "wrong", "", "127.0.0.1:8314", nil, 401)
	call("POST", "/api/v1/sessions", token, "http://attacker.invalid", "127.0.0.1:8314", map[string]string{"title": "x"}, 403)
	call("GET", "/healthz", "", "", "rebind.invalid", nil, 403)
	local("GET", "/api/v1/plugins", nil, 200)
	local("POST", "/api/v1/sessions", map[string]string{"title": ""}, 400)
	local("POST", "/api/v1/sessions", map[string]string{"title": "a", "host": "external"}, 400)
	var a, b session.Session
	if json.Unmarshal(local("POST", "/api/v1/sessions", map[string]string{"title": "Alpha"}, 201), &a) != nil || json.Unmarshal(local("POST", "/api/v1/sessions", map[string]string{"title": "Beta"}, 201), &b) != nil || a.ID == b.ID {
		t.Fatal("create sessions")
	}
	ap := "/api/v1/sessions/" + a.ID
	bp := "/api/v1/sessions/" + b.ID
	local("POST", ap+"/panels", map[string]any{"pluginId": "device.serial", "config": map[string]any{}}, 422)
	local("POST", ap+"/panels", map[string]any{"pluginId": "demo.echo", "config": map[string]any{"port": "COM3"}}, 400)
	var first, second session.Panel
	add := func(label string, p *session.Panel) {
		t.Helper()
		if json.Unmarshal(local("POST", ap+"/panels", map[string]any{"pluginId": "demo.echo", "config": map[string]string{"label": label}}, 201), p) != nil {
			t.Fatal("add panel")
		}
	}
	add("First", &first)
	add("Second", &second)
	if first.ID == second.ID || first.SessionID != a.ID || second.SessionID != a.ID {
		t.Fatal("instance identity")
	}
	local("POST", bp+"/panels/"+first.ID+"/close", map[string]any{}, 404)
	local("POST", bp+"/panels/"+first.ID+"/invoke", map[string]any{"method": "demo.echo", "params": map[string]string{"text": "bad"}}, 404)
	local("POST", ap+"/panels/"+first.ID+"/invoke", map[string]any{"method": "shell.exec", "params": map[string]string{"text": "bad"}}, 422)
	local("POST", ap+"/panels/"+first.ID+"/invoke", map[string]any{"method": "demo.echo", "params": map[string]string{"text": strings.Repeat("a", 501)}}, 400)
	local("POST", ap+"/panels/"+first.ID+"/invoke", map[string]any{"method": "demo.echo", "params": map[string]string{"text": "hello"}}, 200)
	var snap session.Snapshot
	readSnap := func() {
		t.Helper()
		if json.Unmarshal(local("GET", ap+"/snapshot", nil, 200), &snap) != nil {
			t.Fatal("snapshot")
		}
	}
	readSnap()
	if snap.Session.Seq != 4 || len(snap.Panels) != 2 || snap.Panels[0].LastReply != "模拟回显：hello" || snap.Panels[1].LastReply != "" {
		t.Fatalf("unexpected initial state: %+v", snap)
	}
	local("PUT", ap+"/layout", map[string]any{"expectedSeq": 3, "columns": 1, "order": []string{second.ID, first.ID}}, 409)
	local("PUT", ap+"/layout", map[string]any{"expectedSeq": 4, "columns": 1, "order": []string{first.ID, first.ID}}, 400)
	local("PUT", ap+"/layout", map[string]any{"expectedSeq": 4, "columns": 1, "order": []string{second.ID, first.ID}}, 204)
	local("POST", ap+"/panels/"+second.ID+"/close", map[string]any{}, 204)
	local("POST", ap+"/panels/"+second.ID+"/close", map[string]any{}, 204)
	local("POST", ap+"/panels/"+second.ID+"/invoke", map[string]any{"method": "demo.echo", "params": map[string]string{"text": "closed"}}, 409)
	local("POST", ap+"/panels/"+second.ID+"/reopen", map[string]any{}, 204)
	readSnap()
	if snap.Session.Seq != 7 || snap.Session.Columns != 1 || snap.Panels[0].ID != first.ID || snap.Panels[1].ID != second.ID {
		t.Fatalf("layout/close/reopen not durable: %+v", snap)
	}
	var page session.EventPage
	if json.Unmarshal(local("GET", ap+"/events?after_seq=3", nil, 200), &page) != nil || len(page.Events) != 4 || page.Events[0].Seq != 4 || page.Events[3].Seq != 7 || page.LatestSeq != 7 {
		t.Fatal("event cursor wrong")
	}
	for i, v := range page.Events {
		if v.SessionID != a.ID || v.Seq != int64(i+4) {
			t.Fatal("foreign/gap event")
		}
	}
	local("GET", ap+"/events?after_seq=100", nil, 409)
	local("GET", ap+"/events?after_seq=-1", nil, 400)
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = session.Open(path, r)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	h, e = New(s, r, token, "")
	if e != nil {
		t.Fatal(e)
	}
	readSnap()
	if snap.Session.Seq != 7 || snap.Session.Columns != 1 || snap.Panels[0].LastReply != "模拟回显：hello" || snap.Panels[1].Closed {
		t.Fatalf("restart lost state: %+v", snap)
	}
	var other session.Snapshot
	if json.Unmarshal(local("GET", bp+"/snapshot", nil, 200), &other) != nil || other.Session.Seq != 1 || len(other.Panels) != 0 {
		t.Fatal("session isolation broken")
	}
}
func TestListenPolicy(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:8314", ":8314", "100.127.254.1:8314", "localhost:8314", "127.0.0.1:65536", "[::]:8314"} {
		if ValidateAddr(addr) == nil {
			t.Fatalf("allowed %s", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:8314", "[::1]:0"} {
		if err := ValidateAddr(addr); err != nil {
			t.Fatal(err)
		}
	}
}
func TestBodyBoundAndUnknownAPI(t *testing.T) {
	r, _ := plugin.Builtins()
	s, e := session.Open(filepath.Join(t.TempDir(), "db"), r)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	const token = "0123456789012345678901234567890123456789"
	h, e := New(s, r, token, "")
	if e != nil {
		t.Fatal(e)
	}
	for _, raw := range []string{`{"title":"x"}{}`, `{"title":"` + strings.Repeat("x", 33000) + `"}`} {
		q := httptest.NewRequest(http.MethodPost, "/api/v1/sessions", strings.NewReader(raw))
		q.Host = "127.0.0.1"
		q.Header.Set("Authorization", "Bearer "+token)
		q.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, q)
		if w.Code != 400 {
			t.Fatalf("invalid JSON status %d", w.Code)
		}
	}
	q := httptest.NewRequest("GET", "/api/v1/raw-terminal", nil)
	q.Host = "127.0.0.1"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, q)
	if w.Code != 404 {
		t.Fatal("unexpected raw terminal route")
	}
}
