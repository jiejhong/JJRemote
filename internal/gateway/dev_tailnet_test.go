package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/jiejhong/JJRemote/internal/plugin"
	"github.com/jiejhong/JJRemote/internal/session"
)

func TestDevTailnetHostValidation(t *testing.T) {
	for _, v := range []struct {
		addr, host string
		tls, ok    bool
	}{
		{"100.127.254.16:8314", "100.127.254.16:8314", false, true},
		{"[fd7a:115c:a1e0::10]:8314", "[fd7a:115c:a1e0::10]:8314", false, true},
		{"100.127.254.16:8314", "100.127.254.16:8314", true, false},
		{"100.127.254.16:8314", "fixture.invalid:8314", false, false},
		{"100.127.254.16:8314", "100.127.254.17:8314", false, false},
		{"100.127.254.16:8314", "100.127.254.16:8315", false, false},
		{"100.127.254.16:8314", "localhost:8314", false, false},
		{"0.0.0.0:8314", "100.127.254.16:8314", false, false},
		{"192.0.2.45:8314", "192.0.2.45:8314", false, false},
		{"198.18.1.45:8314", "198.18.1.45:8314", false, false},
		{"127.0.0.1:8314", "127.0.0.1:8314", false, false},
	} {
		_, e := validateDevTailnetHost(v.addr, v.host, v.tls)
		if (e == nil) != v.ok {
			t.Fatalf("dev host %s %s want %v got %v", v.addr, v.host, v.ok, e)
		}
	}
	if ValidateTailnetAddr("100.127.254.16:8314", "100.127.254.16:8314", false) == nil {
		t.Fatal("ordinary TS bypassed TLS")
	}
}

func TestDevTailnetHTTPDirectPolicy(t *testing.T) {
	reg, _ := plugin.Builtins()
	s, e := session.Open(filepath.Join(t.TempDir(), "db"), reg)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	const token = "local-fixture-owner-abcdefghijklmnopqrstuvwxyz"
	const host = "100.127.254.16:8314"
	active := true
	check := func() error {
		if active {
			return nil
		}
		return errors.New("fixture interface changed")
	}
	h, e := NewWithOverlayMode(s, reg, token, "", nil, nil, nil, host, nil, check, true)
	if e != nil {
		t.Fatal(e)
	}
	_, n2n, _ := net.ParseCIDR("192.0.2.0/24")
	if _, e = NewWithOverlayMode(s, reg, token, "", nil, nil, nil, host, n2n, check, true); e == nil {
		t.Fatal("dev mode accepted N2N")
	}
	if _, e = NewWithOverlayMode(s, reg, token, "", nil, nil, nil, "public.invalid:8314", nil, check, true); e == nil {
		t.Fatal("dev mode accepted DNS Host")
	}
	call := func(method, path, auth, origin, requestHost, peer, proxy string, body []byte, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Host = requestHost
		req.RemoteAddr = peer
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if proxy != "" {
			req.Header.Set(proxy, "100.127.254.3")
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s want %d got %d: %s", method, path, want, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	const peer = "100.127.254.3:54321"
	const origin = "http://" + host
	call("GET", "/healthz", "", "", host, peer, "", nil, 200)
	call("GET", "/api/v1/sessions", "", "", host, peer, "", nil, 401)
	call("GET", "/api/v1/sessions", token, origin, host, peer, "", nil, 200)
	call("GET", "/api/v1/sessions", token, "http://foreign.invalid", host, peer, "", nil, 403)
	call("GET", "/api/v1/sessions", token, origin, "localhost:8314", peer, "", nil, 403)
	call("GET", "/api/v1/sessions", token, origin, host, "192.0.2.5:5555", "", nil, 403)
	for _, header := range []string{"Forwarded", "Via", "X-Forwarded-For", "X-Forwarded-Proto", "X-Real-IP"} {
		call("GET", "/api/v1/sessions", token, origin, host, peer, header, nil, 403)
	}
	call("GET", origin+"/api/v1/sessions", token, origin, host, peer, "", nil, 403)
	var lab session.Session
	b := call("POST", "/api/v1/sessions", token, origin, host, peer, "", []byte(`{"title":"dev-only fixture"}`), 201)
	if e = json.Unmarshal(b, &lab); e != nil || lab.ID == "" {
		t.Fatal("fixture session")
	}
	path := "/api/v1/sessions/" + lab.ID + "/stream-ticket"
	call("POST", path, "", origin, host, peer, "", []byte(`{"afterSeq":1}`), 401)
	call("POST", path, token, "http://foreign.invalid", host, peer, "", []byte(`{"afterSeq":1}`), 403)
	call("POST", path, token, origin, host, peer, "", []byte(`{"afterSeq":1}`), 201)
	active = false
	call("GET", "/healthz", "", "", host, peer, "", nil, 503)
}
