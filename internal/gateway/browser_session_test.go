package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jiejhong/JJRemote/internal/host"
	"github.com/jiejhong/JJRemote/internal/plugin"
	"github.com/jiejhong/JJRemote/internal/session"
)

func TestBrowserSessionTLSReadOnly(t *testing.T) {
	const owner = "synthetic-owner-abcdefghijklmnopqrstuvwxyz"
	const observer = "synthetic-observer-abcdefghijklmnopqrstuvwxyz"
	r, e := plugin.Builtins()
	if e != nil {
		t.Fatal(e)
	}
	root := t.TempDir()
	s, e := session.Open(filepath.Join(root, "db.sqlite"), r)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	users := filepath.Join(root, "users.json")
	if e = os.WriteFile(users, []byte(`{"users":[{"id":"obs","token":"`+observer+`","role":"observer","scopes":[{"engine":"codex","profileScopeId":"fixture","nativeSessionId":"chosen"}]}]}`), 0600); e != nil {
		t.Fatal(e)
	}
	hs, e := host.New(s, nil, "fixture-host", "Fixture", owner, users)
	if e != nil {
		t.Fatal(e)
	}
	h, e := NewWithHost(s, r, owner, "", nil, nil, hs, "")
	if e != nil {
		t.Fatal(e)
	}
	g := h.(*Gateway)
	current := time.Now()
	g.browser.now = func() time.Time { return current }
	ts := httptest.NewTLSServer(h)
	defer ts.Close()
	const authPath = "/api/v1/auth/session"
	call := func(method, path, token, origin, header string, c *http.Cookie, want int) *http.Response {
		t.Helper()
		q, e := http.NewRequest(method, ts.URL+path, nil)
		if e != nil {
			t.Fatal(e)
		}
		if token != "" {
			q.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			q.Header.Set("Origin", origin)
		}
		if header != "" {
			q.Header.Set("X-JJRemote-Browser-Session", header)
		}
		if c != nil {
			q.AddCookie(c)
		}
		resp, e := ts.Client().Do(q)
		if e != nil {
			t.Fatal(e)
		}
		if resp.StatusCode != want {
			resp.Body.Close()
			t.Fatalf("%s %s status %d want %d", method, path, resp.StatusCode, want)
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("missing no-store")
		}
		return resp
	}
	closeBody := func(resp *http.Response) { resp.Body.Close() }
	login := func(token string, previous *http.Cookie) *http.Cookie {
		t.Helper()
		resp := call("POST", authPath, token, ts.URL, "1", previous, 200)
		defer resp.Body.Close()
		cs := resp.Cookies()
		if len(cs) != 1 {
			t.Fatal("missing session cookie")
		}
		c := cs[0]
		if c.Name != browserCookie || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" || c.MaxAge != 1800 || strings.Contains(c.Value, token) {
			t.Fatal("invalid cookie")
		}
		var body map[string]any
		if json.NewDecoder(resp.Body).Decode(&body) != nil || body["mode"] != "read_only_directory" {
			t.Fatal("bad login status")
		}
		return c
	}
	closeBody(call("POST", authPath, "", ts.URL, "1", nil, 401))
	closeBody(call("POST", authPath, "invalid-secret", ts.URL, "1", nil, 401))
	closeBody(call("POST", authPath, owner, "", "1", nil, 403))
	closeBody(call("POST", authPath, owner, "https://foreign.invalid", "1", nil, 403))
	closeBody(call("POST", authPath, owner, ts.URL, "", nil, 403))
	c := login(owner, nil)
	closeBody(call("GET", authPath, "", "", "1", c, 200))
	closeBody(call("GET", "/api/v1/host", "", "", "1", c, 200))
	closeBody(call("GET", "/api/v1/sessions", "", "", "1", c, 200))
	closeBody(call("GET", "/api/v1/sessions", "invalid", "", "1", c, 401))
	closeBody(call("GET", "/api/v1/sessions", "", "", "", c, 403))
	closeBody(call("GET", "/api/v1/sessions", "", "https://foreign.invalid", "1", c, 403))
	// Cookies alone never authorize connection or any existing write route.
	for _, path := range []string{"/api/v1/sessions", "/api/v1/session-connections", "/api/v1/external-session-connections", "/api/v1/session-connections/x/messages", "/api/v1/sessions/x/panels/y/device/write", "/api/v1/session-connections/x/stream-ticket"} {
		closeBody(call("POST", path, "", ts.URL, "1", c, 401))
	}
	closeBody(call("DELETE", authPath, "", "", "1", c, 403))
	closeBody(call("DELETE", authPath, "", "https://foreign.invalid", "1", c, 403))
	closeBody(call("GET", authPath, "", "", "1", c, 200))
	newCookie := login(owner, c)
	closeBody(call("GET", authPath, "", "", "1", c, 401))
	closeBody(call("GET", authPath, "", "", "1", newCookie, 200))
	obs := login(observer, nil)
	resp := call("GET", "/api/v1/host", "", "", "1", obs, 200)
	var info host.Info
	if json.NewDecoder(resp.Body).Decode(&info) != nil || info.Principal.ID != "obs" || info.Principal.Role != "observer" {
		t.Fatal("observer principal changed")
	}
	resp.Body.Close()
	closeBody(call("GET", "/api/v1/sessions", "", "", "1", obs, 403))
	scopeRequest := httptest.NewRequest("GET", ts.URL+authPath, nil)
	scopeRequest.AddCookie(obs)
	bv, ok := g.browser.lookup(scopeRequest)
	if !ok || !bv.principal.Allows(host.Scope{Engine: "codex", ProfileScopeID: "fixture", NativeSessionID: "chosen"}) || bv.principal.Allows(host.Scope{Engine: "codex", ProfileScopeID: "fixture", NativeSessionID: "other"}) || bv.principal.Debug() {
		t.Fatal("original observer scope changed")
	}
	closeBody(call("POST", "/api/v1/session-connections", "", ts.URL, "1", obs, 401))
	// Even on the same gateway object cookie cannot be reused on another origin.
	cross := httptest.NewRequest("GET", "https://localhost:4443"+authPath, nil)
	cross.Header.Set("X-JJRemote-Browser-Session", "1")
	cross.AddCookie(newCookie)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, cross)
	if rw.Code != 401 {
		t.Fatalf("cross-origin replay %d", rw.Code)
	}
	// Explicit logout and captured-cookie replay.
	resp = call("DELETE", authPath, "", ts.URL, "1", newCookie, 204)
	cleared := resp.Cookies()
	resp.Body.Close()
	if len(cleared) != 1 || cleared[0].MaxAge >= 0 {
		t.Fatal("cookie not cleared")
	}
	closeBody(call("GET", authPath, "", "", "1", newCookie, 401))
	current = current.Add(browserLifetime + time.Second)
	closeBody(call("GET", authPath, "", "", "1", obs, 401))
	// Plain HTTP never issues cookies or recognizes them. Existing bearer remains.
	plain := httptest.NewRequest("POST", "http://localhost:8314"+authPath, nil)
	plain.Header.Set("Authorization", "Bearer "+owner)
	plain.Header.Set("Origin", "http://localhost:8314")
	plain.Header.Set("X-JJRemote-Browser-Session", "1")
	rw = httptest.NewRecorder()
	h.ServeHTTP(rw, plain)
	if rw.Code != 403 || len(rw.Result().Cookies()) != 0 {
		t.Fatal("plain HTTP session")
	}
	plain = httptest.NewRequest("GET", "http://localhost:8314/api/v1/sessions", nil)
	plain.Header.Set("Authorization", "Bearer "+owner)
	rw = httptest.NewRecorder()
	h.ServeHTTP(rw, plain)
	if rw.Code != 200 {
		t.Fatal("legacy HTTP bearer broken")
	}
	// Recreated gateway process has no browser session credentials.
	restart, e := NewWithHost(s, r, owner, "", nil, nil, hs, "")
	if e != nil {
		t.Fatal(e)
	}
	again := httptest.NewRequest("GET", ts.URL+authPath, nil)
	again.Header.Set("X-JJRemote-Browser-Session", "1")
	again.AddCookie(obs)
	rw = httptest.NewRecorder()
	restart.ServeHTTP(rw, again)
	if rw.Code != 401 {
		t.Fatal("restart revoked credentials not enforced")
	}
}
