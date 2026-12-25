package gateway

import (
	"errors"
	"net"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/jiejhong/JJRemote/internal/plugin"
	"github.com/jiejhong/JJRemote/internal/session"
)

func TestExplicitN2NOverlayValidation(t *testing.T) {
	// Synthetic interfaces only; no host routes/listeners are changed.
	up := net.FlagUp
	facts := []overlayInterface{
		{name: "n2n-test", flags: up, addrs: []string{"192.0.2.45/24"}},
		{name: "unrelated", flags: up, addrs: []string{"192.0.2.17/24"}},
	}
	type tc struct {
		name, addr, host, iface, cidr string
		tls                           bool
		facts                         []overlayInterface
		want                          bool
	}
	tests := []tc{
		{"exact", "192.0.2.45:8314", "192.0.2.45:8314", "n2n-test", "192.0.2.0/24", true, facts, true},
		{"dns", "192.0.2.45:8314", "fixture.invalid:8314", "n2n-test", "192.0.2.0/24", true, facts, true},
		{"noTLS", "192.0.2.45:8314", "192.0.2.45:8314", "n2n-test", "192.0.2.0/24", false, facts, false},
		{"publicBroad", "192.0.2.45:8314", "192.0.2.45:8314", "n2n-test", "192.0.0.0/8", true, facts, false},
		{"wrongMask", "192.0.2.45:8314", "192.0.2.45:8314", "n2n-test", "192.0.2.32/27", true, facts, false},
		{"wrongInterface", "192.0.2.45:8314", "192.0.2.45:8314", "unrelated", "192.0.2.0/24", true, facts, false},
		{"wrongHost", "192.0.2.45:8314", "192.0.2.46:8314", "n2n-test", "192.0.2.0/24", true, facts, false},
		{"wrongPort", "192.0.2.45:8314", "192.0.2.45:8315", "n2n-test", "192.0.2.0/24", true, facts, false},
		{"loopbackHost", "192.0.2.45:8314", "localhost:8314", "n2n-test", "192.0.2.0/24", true, facts, false},
		{"wildcard", "0.0.0.0:8314", "192.0.2.45:8314", "n2n-test", "192.0.2.0/24", true, facts, false},
		{"unassigned", "192.0.2.46:8314", "192.0.2.46:8314", "n2n-test", "192.0.2.0/24", true, facts, false},
		{"badNetwork", "192.0.2.45:8314", "192.0.2.45:8314", "n2n-test", "192.0.2.45/24", true, facts, false},
		{"networkIP", "192.0.2.0:8314", "192.0.2.0:8314", "n2n-test", "192.0.2.0/24", true, []overlayInterface{{"n2n-test", up, []string{"192.0.2.0/24"}}}, false},
		{"broadcast", "192.0.2.255:8314", "192.0.2.255:8314", "n2n-test", "192.0.2.0/24", true, []overlayInterface{{"n2n-test", up, []string{"192.0.2.255/24"}}}, false},
		{"down", "192.0.2.45:8314", "192.0.2.45:8314", "n2n-test", "192.0.2.0/24", true, []overlayInterface{{"n2n-test", 0, []string{"192.0.2.45/24"}}}, false},
		{"duplicate", "192.0.2.45:8314", "192.0.2.45:8314", "n2n-test", "192.0.2.0/24", true, append(append([]overlayInterface{}, facts...), overlayInterface{"other", up, []string{"192.0.2.45/24"}}), false},
		{"tailscaleOverlap", "100.127.254.3:8314", "100.127.254.3:8314", "n2n-test", "100.127.254.0/24", true, []overlayInterface{{"n2n-test", up, []string{"100.127.254.3/24"}}}, false},
	}
	for _, x := range tests {
		t.Run(x.name, func(t *testing.T) {
			n, e := validateN2NAddr(x.addr, x.host, x.iface, x.cidr, x.tls, x.facts)
			if (e == nil) != x.want || (e == nil && n.String() != x.cidr) {
				t.Fatalf("want %v, got %v %v", x.want, n, e)
			}
		})
	}
	if ValidateAddr("192.0.2.45:8314") == nil {
		t.Fatal("default listener accepted overlay without opt-in")
	}
}

func TestOverlayHTTPAndWSSFailClosed(t *testing.T) {
	r, _ := plugin.Builtins()
	s, e := session.Open(filepath.Join(t.TempDir(), "db"), r)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	const token = "local-fixture-owner-abcdefghijklmnopqrstuvwxyz"
	_, network, _ := net.ParseCIDR("192.0.2.0/24")
	active := true
	h, e := NewWithOverlay(s, r, token, "", nil, nil, nil, "fixture.invalid:8314", network, func() error {
		if active {
			return nil
		}
		return errors.New("fixture interface removed")
	})
	if e != nil {
		t.Fatal(e)
	}
	type tc struct {
		name, path, host, peer, origin, auth string
		tls, wss                             bool
		code                                 int
	}
	tests := []tc{
		{"authRequired", "/api/v1/sessions", "fixture.invalid:8314", "192.0.2.46:5555", "", "", true, false, 401},
		{"authorized", "/api/v1/sessions", "fixture.invalid:8314", "192.0.2.46:5555", "https://fixture.invalid:8314", token, true, false, 200},
		{"foreign", "/api/v1/sessions", "fixture.invalid:8314", "203.0.113.46:5555", "", token, true, false, 403},
		{"spoofedForwarded", "/api/v1/sessions", "fixture.invalid:8314", "198.51.100.1:5555", "", token, true, false, 403},
		{"loopbackHost", "/api/v1/sessions", "127.0.0.1:8314", "192.0.2.46:5555", "", token, true, false, 403},
		{"plainHTTP", "/api/v1/sessions", "fixture.invalid:8314", "192.0.2.46:5555", "", token, false, false, 403},
		{"foreignOrigin", "/api/v1/sessions", "fixture.invalid:8314", "192.0.2.46:5555", "https://other.invalid:8314", token, true, false, 403},
		{"networkIP", "/api/v1/sessions", "fixture.invalid:8314", "192.0.2.0:5555", "", token, true, false, 403},
		{"broadcast", "/api/v1/sessions", "fixture.invalid:8314", "192.0.2.255:5555", "", token, true, false, 403},
		{"WSSOutside", "/api/v1/session-connections/no-such-connection/stream", "fixture.invalid:8314", "203.0.113.46:5555", "https://fixture.invalid:8314", token, true, true, 403},
	}
	for _, x := range tests {
		t.Run(x.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "https://fixture.invalid:8314"+x.path, nil)
			req.Host = x.host
			req.RemoteAddr = x.peer
			req.Header.Set("X-Forwarded-For", "192.0.2.46")
			if x.auth != "" {
				req.Header.Set("Authorization", "Bearer "+x.auth)
			}
			if x.origin != "" {
				req.Header.Set("Origin", x.origin)
			}
			if !x.tls {
				req.TLS = nil
			}
			if x.wss {
				req.Header.Set("Upgrade", "websocket")
				req.Header.Set("Connection", "Upgrade")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != x.code {
				t.Fatalf("want %d got %d: %s", x.code, w.Code, w.Body.String())
			}
		})
	}
	active = false
	removed := httptest.NewRequest("GET", "https://fixture.invalid:8314/healthz", nil)
	removed.RemoteAddr = "192.0.2.46:5555"
	wr := httptest.NewRecorder()
	h.ServeHTTP(wr, removed)
	if wr.Code != 503 {
		t.Fatalf("removed interface accepted: %d", wr.Code)
	}
	ts, e := NewWithHost(s, r, token, "", nil, nil, nil, "ts-fixture.invalid:8314")
	if e != nil {
		t.Fatal(e)
	}
	req := httptest.NewRequest("GET", "https://127.0.0.1:8314/healthz", nil)
	w := httptest.NewRecorder()
	ts.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("TS remote gateway accepted loopback Host: %d", w.Code)
	}
}
