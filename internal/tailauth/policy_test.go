package tailauth

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var fixtureScope = scope{"codex", "fixture-profile", "fixture-native-a"}
var fixturePeer = netip.MustParseAddrPort("100.64.10.20:43210")

const fixtureOrigin = "https://fixture.invalid:443"
const fixtureKey = "fixture-only-node-key"
const fixtureTailnet = "fixture-only-tailnet"
const fixtureNode = "fixture-node-a"
const fixtureUser = uint64(42)

func fixtureWho(now time.Time) (whoIs, error) {
	json := fmt.Sprintf(`{"Node":{"StableID":%q,"StableTailnetID":%q,"User":42,"Sharer":0,"Key":%q,"KeyExpiry":%q,"MachineAuthorized":true,"Online":true,"Addresses":["100.64.10.20/32"]},"UserProfile":{"ID":42}}`, fixtureNode, fixtureTailnet, fixtureKey, now.Add(time.Hour).Format(time.RFC3339))
	return decodeWhoIs(strings.NewReader(json))
}
func fixture(now time.Time) (policy, ingressProof, whoIs, grant, *http.Request) {
	w, e := fixtureWho(now)
	if e != nil {
		panic(e)
	}
	g := grant{fixtureTailnet, fixtureNode, fixtureUser, "fixture-observer", "observer", []scope{fixtureScope}, now.Add(time.Hour)}
	p := policy{fixtureOrigin, func() time.Time { return now }, func(context.Context, netip.AddrPort) (whoIs, error) { return w, nil }, func(string, uint64) (grant, bool) { return g, true }}
	proof := ingressProof{fixturePeer, fixtureKey, fixtureTailnet, fixtureOrigin, true}
	r := httptest.NewRequest("GET", "/fixture-observer", nil)
	r.Host = "fixture.invalid:443"
	r.TLS = &tls.ConnectionState{}
	r.RemoteAddr = fixturePeer.String()
	r.Header.Set("X-JJRemote-Tailnet-Observer", "1")
	return p, proof, w, g, r
}
func TestObserverPolicyBoundaries(t *testing.T) {
	now := time.Now().UTC()
	p, proof, w, _, r := fixture(now)
	if d, e := p.authorize(r, proof, fixtureScope); e != nil || d.localObserver != "fixture-observer" || d.scope != fixtureScope {
		t.Fatal("positive identity fixture rejected")
	}
	// Each case starts with a separately decoded WhoIs record; no shared edits.
	cases := []struct {
		name string
		mod  func(*policy, *ingressProof, *whoIs, *grant, *http.Request, *scope)
	}{
		{"no_ingress", func(_ *policy, p *ingressProof, _ *whoIs, _ *grant, _ *http.Request, _ *scope) {
			p.authenticated = false
		}},
		{"no_ingress_key", func(_ *policy, p *ingressProof, _ *whoIs, _ *grant, _ *http.Request, _ *scope) { p.nodeKey = "" }},
		{"peer_mismatch", func(_ *policy, p *ingressProof, _ *whoIs, _ *grant, _ *http.Request, _ *scope) {
			p.peer = netip.MustParseAddrPort("100.64.10.21:43210")
		}},
		{"wrong_node_key", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) {
			w.Node.Key = "fixture-other"
		}},
		{"unknown_node", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) { w.Node.StableID = "" }},
		{"other_node", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) {
			w.Node.StableID = "fixture-node-b"
		}},
		{"other_user", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) {
			w.Node.User = 43
			w.UserProfile.ID = 43
		}},
		{"user_mismatch", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) { w.UserProfile.ID = 43 }},
		{"anonymous", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) {
			w.Node.User = 0
			w.UserProfile.ID = 0
		}},
		{"tag", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) {
			w.Node.Tags = []string{"tag:fixture"}
		}},
		{"shared", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) { w.Node.Sharer = 99 }},
		{"expired", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) { w.Node.Expired = true }},
		{"key_expired", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) {
			w.Node.KeyExpiry = now
		}},
		{"key_expiry_unknown", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) {
			w.Node.KeyExpiry = time.Time{}
		}},
		{"offline", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) {
			f := false
			w.Node.Online = &f
		}},
		{"online_unknown", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) { w.Node.Online = nil }},
		{"not_approved", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) {
			w.Node.MachineAuthorized = false
		}},
		{"unknown_tailnet", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) {
			w.Node.StableTailnetID = ""
		}},
		{"other_tailnet", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) {
			w.Node.StableTailnetID = "fixture-other-tailnet"
		}},
		{"route_not_owned_ip", func(_ *policy, _ *ingressProof, w *whoIs, _ *grant, _ *http.Request, _ *scope) {
			w.Node.Addresses = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10")}
		}},
		{"wrong_thread", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, _ *http.Request, s *scope) {
			s.session = "fixture-native-b"
		}},
		{"wrong_profile", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, _ *http.Request, s *scope) { s.profile = "other" }},
		{"wrong_engine", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, _ *http.Request, s *scope) { s.engine = "claude" }},
		{"revoked_grant", func(_ *policy, _ *ingressProof, _ *whoIs, g *grant, _ *http.Request, _ *scope) { g.expires = now }},
		{"owner_mapping", func(_ *policy, _ *ingressProof, _ *whoIs, g *grant, _ *http.Request, _ *scope) {
			g.localObserver = "owner"
		}},
		{"http", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, r *http.Request, _ *scope) { r.TLS = nil }},
		{"different_origin", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, r *http.Request, _ *scope) {
			r.Header.Set("Origin", "https://other.invalid")
		}},
		{"different_host", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, r *http.Request, _ *scope) {
			r.Host = "other.invalid:443"
		}},
		{"cross_site", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, r *http.Request, _ *scope) {
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		}},
		{"origin_header_missing", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, r *http.Request, _ *scope) {
			r.Header.Del("X-JJRemote-Tailnet-Observer")
		}},
		{"explicit_auth_no_fallback", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, r *http.Request, _ *scope) {
			r.Header.Set("Authorization", "Bearer invalid")
		}},
		{"forwarded_header", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, r *http.Request, _ *scope) {
			r.Header.Set("X-Forwarded-For", "100.64.10.20")
		}},
		{"identity_header", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, r *http.Request, _ *scope) {
			r.Header.Set("Tailscale-User-Login", "fixture@example.invalid")
		}},
		{"post", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, r *http.Request, _ *scope) { r.Method = "POST" }},
		{"delete", func(_ *policy, _ *ingressProof, _ *whoIs, _ *grant, r *http.Request, _ *scope) { r.Method = "DELETE" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, proof, w, g, r := fixture(now)
			wanted := fixtureScope
			c.mod(&p, &proof, &w, &g, r, &wanted)
			p.lookup = func(context.Context, netip.AddrPort) (whoIs, error) { return w, nil }
			p.resolveGrant = func(string, uint64) (grant, bool) { return g, true }
			if _, e := p.authorize(r, proof, wanted); !errors.Is(e, errDenied) {
				t.Fatal("unexpected authorization")
			}
		})
	}
	p.lookup = func(context.Context, netip.AddrPort) (whoIs, error) {
		return whoIs{}, errors.New("fixture daemon unavailable")
	}
	if _, e := p.authorize(r, proof, fixtureScope); !errors.Is(e, errDenied) {
		t.Fatal("daemon error did not fail closed")
	}
	p.lookup = func(context.Context, netip.AddrPort) (whoIs, error) { return w, nil }
	p.resolveGrant = func(string, uint64) (grant, bool) { return grant{}, false }
	if _, e := p.authorize(r, proof, fixtureScope); !errors.Is(e, errDenied) {
		t.Fatal("removed grant did not fail closed")
	}
}
func TestWhoIsDecodeRejectsMissing(t *testing.T) {
	for _, raw := range []string{`{}`, `{"Node":{}}`, `{"UserProfile":{}}`, `{"Node":{},"UserProfile":{}} trailing`} {
		if _, e := decodeWhoIs(strings.NewReader(raw)); e == nil {
			t.Fatal("malformed/incomplete response accepted")
		}
	}
}

// Actual HTTPS transport + purely synthetic overlay attestation. No real
// Tailnet or production adapter is involved. No cookie or reconnect state.
func TestSyntheticTLSObserverRevocation(t *testing.T) {
	now := time.Now().UTC()
	p, proof, w, g, _ := fixture(now)
	var allow atomic.Bool
	allow.Store(true)
	var up atomic.Bool
	up.Store(true)
	var count atomic.Int32
	p.resolveGrant = func(string, uint64) (grant, bool) { return g, allow.Load() }
	p.lookup = func(_ context.Context, peer netip.AddrPort) (whoIs, error) {
		count.Add(1)
		if !up.Load() || peer != fixturePeer {
			return whoIs{}, errDenied
		}
		return w, nil
	}
	ts := httptest.NewTLSServer(http.HandlerFunc(func(resp http.ResponseWriter, r *http.Request) {
		// This replacement is restricted to test code to model a trusted ingress.
		localPolicy := p
		localProof := proof
		localPolicy.localOrigin = "https://" + r.Host
		localProof.gatewayOrigin = localPolicy.localOrigin
		r.RemoteAddr = fixturePeer.String()
		if _, e := localPolicy.authorize(r, localProof, fixtureScope); e != nil {
			http.Error(resp, "denied", 403)
			return
		}
		resp.WriteHeader(200)
	}))
	defer ts.Close()
	call := func(want int, foreign bool) {
		t.Helper()
		r, e := http.NewRequest("GET", ts.URL, nil)
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("X-JJRemote-Tailnet-Observer", "1")
		if foreign {
			r.Header.Set("Origin", "https://foreign.invalid")
		}
		resp, e := ts.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("want %d got %d", want, resp.StatusCode)
		}
		if len(resp.Cookies()) != 0 {
			t.Fatal("unexpected cookie")
		}
	}
	call(200, false)
	call(403, true)
	allow.Store(false)
	call(403, false)
	allow.Store(true)
	up.Store(false)
	call(403, false)
	if count.Load() != 3 {
		t.Fatalf("fresh WhoIs checks: got %d", count.Load())
	}
}
