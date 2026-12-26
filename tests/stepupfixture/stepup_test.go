package stepup

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type fixtureIssuer struct {
	browserAuth      http.HandlerFunc
	t                *testing.T
	mu               sync.Mutex
	srv              *httptest.Server
	key              *rsa.PrivateKey
	nonce, challenge string
	mode             string
	now              time.Time
}

func newIssuer(t *testing.T, now time.Time) *fixtureIssuer {
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	f := &fixtureIssuer{t: t, key: key, now: now}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}
func b64(v []byte) string { return base64.RawURLEncoding.EncodeToString(v) }
func (f *fixtureIssuer) jwt(c map[string]any, bad bool) string {
	head, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": "fixture"})
	body, _ := json.Marshal(c)
	raw := b64(head) + "." + b64(body)
	h := sha256.Sum256([]byte(raw))
	sig, e := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, h[:])
	if e != nil {
		panic(e)
	}
	if bad {
		sig[0] ^= 255
	}
	return raw + "." + b64(sig)
}
func (f *fixtureIssuer) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/authorize", "/confirm":
		if f.browserAuth != nil {
			f.browserAuth(w, r)
			return
		}
		http.NotFound(w, r)
	case "/.well-known/openid-configuration":
		output(w, 200, map[string]any{"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/authorize", "token_endpoint": f.srv.URL + "/token", "jwks_uri": f.srv.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"}, "token_endpoint_auth_methods_supported": []string{"none"}})
	case "/jwks":
		output(w, 200, map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "fixture", "alg": "RS256", "use": "sig", "n": b64(f.key.N.Bytes()), "e": b64(big.NewInt(int64(f.key.E)).Bytes())}}})
	case "/token":
		f.mu.Lock()
		defer f.mu.Unlock()
		_ = r.ParseForm()
		challenge := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if r.Form.Get("code") != "fixture-code" || r.Form.Get("client_id") != "fixture-client" || b64(challenge[:]) != f.challenge || f.mode == "pkce" {
			http.Error(w, "invalid grant", 400)
			return
		}
		now := f.now
		claims := map[string]any{"iss": f.srv.URL, "aud": "fixture-client", "sub": "fixture-sub", "iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(), "nonce": f.nonce, "auth_time": now.Unix(), "amr": []string{"fixture-passkey"}, "groups": []string{"fixture-debuggers"}}
		switch f.mode {
		case "old-sso":
			claims["auth_time"] = now.Add(-time.Hour).Unix()
		case "missing-auth-time":
			delete(claims, "auth_time")
		case "future":
			claims["auth_time"] = now.Add(time.Minute).Unix()
		case "unknown-method":
			claims["amr"] = []string{"pwd"}
		case "missing-method":
			delete(claims, "amr")
		case "wrong-issuer":
			claims["iss"] = "https://wrong.invalid"
		case "wrong-audience":
			claims["aud"] = "other"
		case "wrong-subject":
			claims["sub"] = "other"
		case "wrong-group":
			claims["groups"] = []string{"other"}
		case "wrong-nonce":
			claims["nonce"] = "other"
		case "expired":
			claims["exp"] = now.Add(-time.Second).Unix()
		case "wrong-azp":
			claims["azp"] = "other"
		}
		output(w, 200, map[string]any{"access_token": "fixture-access-token", "token_type": "Bearer", "id_token": f.jwt(claims, f.mode == "signature")})
	default:
		http.NotFound(w, r)
	}
}

type testEnv struct {
	browserPage bool
	t           *testing.T
	issuer      *fixtureIssuer
	gateway     *httptest.Server
	s           *state
	now         time.Time
	peer        proof
	grant       grant
	enabled     bool
	mu          sync.Mutex
}

func setup(t *testing.T) *testEnv {
	e := &testEnv{t: t, now: time.Now().UTC().Truncate(time.Second), enabled: true, peer: proof{"fixture-tailnet", "fixture-node", "fixture-key", 42, true, true}}
	e.grant = grant{e.peer, scope{"fixture-host", "codex", "fixture-profile", "fixture-thread"}, "fixture-debug-user", "debug", "fixture-sub", e.now.Add(time.Hour)}
	e.issuer = newIssuer(t, e.now)
	e.gateway = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e.browserPage && r.Method == "GET" && r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(fixturePage))
			return
		}
		e.s.handler().ServeHTTP(w, r)
	}))
	t.Cleanup(e.gateway.Close)
	s, err := newState(context.Background(), e.issuer.srv.URL, e.gateway.URL, "fixture-client", "fixture-debuggers", "fixture-passkey", e.issuer.srv.Client(), func() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.now }, func(_ *http.Request) (proof, bool) { e.mu.Lock(); defer e.mu.Unlock(); return e.peer, e.enabled }, func(p proof, sc scope) (grant, bool) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.grant, e.enabled && p == e.grant.Peer && sc == e.grant.Scope
	})
	if err != nil {
		t.Fatal(err)
	}
	e.s = s
	return e
}
func (e *testEnv) call(method, path string, body any, c *http.Cookie, origin string, want int) *http.Response {
	e.t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r, err := http.NewRequest(method, e.gateway.URL+path, bytes.NewReader(b))
	if err != nil {
		e.t.Fatal(err)
	}
	if method == "POST" {
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-JJRemote-Stepup", "1")
		r.Header.Set("Origin", origin)
	}
	if c != nil {
		r.AddCookie(c)
	}
	client := *e.gateway.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	if resp.StatusCode != want {
		resp.Body.Close()
		e.t.Fatalf("%s %s got %d want %d", method, path, resp.StatusCode, want)
	}
	return resp
}
func (e *testEnv) start() (*http.Cookie, string) {
	e.t.Helper()
	resp := e.call("POST", "/start", e.grant.Scope, nil, e.gateway.URL, 200)
	defer resp.Body.Close()
	c := resp.Cookies()
	if len(c) != 1 || !c[0].Secure || !c[0].HttpOnly || c[0].SameSite != http.SameSiteLaxMode || c[0].Domain != "" {
		e.t.Fatal("bad flow cookie")
	}
	var out map[string]string
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		e.t.Fatal("invalid start response")
	}
	u, err := url.Parse(out["authorizationURL"])
	if err != nil {
		e.t.Fatal(err)
	}
	q := u.Query()
	if u.Host != strings.TrimPrefix(e.issuer.srv.URL, "https://") || q.Get("prompt") != "login" || q.Get("max_age") != "0" || q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" || q.Get("state") == "" {
		e.t.Fatal("fresh auth request incomplete")
	}
	e.issuer.mu.Lock()
	e.issuer.nonce = q.Get("nonce")
	e.issuer.challenge = q.Get("code_challenge")
	e.issuer.mu.Unlock()
	return c[0], q.Get("state")
}
func (e *testEnv) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	now := e.now
	e.mu.Unlock()
	e.issuer.mu.Lock()
	e.issuer.now = now
	e.issuer.mu.Unlock()
}
func (e *testEnv) login(mode string, want int) *http.Cookie {
	e.t.Helper()
	c, state := e.start()
	if mode != "same-second" {
		e.advance(2 * time.Second)
	}
	e.issuer.mu.Lock()
	e.issuer.mode = mode
	e.issuer.mu.Unlock()
	if mode == "state" {
		state = "wrong"
	}
	resp := e.call("GET", "/callback?code=fixture-code&state="+url.QueryEscape(state), nil, c, "", want)
	defer resp.Body.Close()
	if want != 303 {
		for _, v := range resp.Cookies() {
			if v.Name == sessionCookie {
				e.t.Fatal("failed callback issued session")
			}
		}
		return nil
	}
	for _, v := range resp.Cookies() {
		if v.Name == sessionCookie {
			if !v.Secure || !v.HttpOnly || v.SameSite != http.SameSiteStrictMode || v.Domain != "" || v.Path != "/" || strings.Contains(v.Value, "fixture-access-token") {
				e.t.Fatal("bad session cookie")
			}
			return v
		}
	}
	e.t.Fatal("missing session cookie")
	return nil
}
func TestSyntheticOIDCFreshStepupNegatives(t *testing.T) {
	for _, mode := range []string{"old-sso", "missing-auth-time", "same-second", "future", "unknown-method", "missing-method", "wrong-issuer", "wrong-audience", "wrong-subject", "wrong-group", "wrong-nonce", "expired", "wrong-azp", "signature", "state", "pkce"} {
		t.Run(mode, func(t *testing.T) { e := setup(t); e.login(mode, 403) })
	}
}
func TestSyntheticStepupExclusiveMockLease(t *testing.T) {
	e := setup(t)
	e.call("POST", "/start", e.grant.Scope, nil, "https://wrong.invalid", 403).Body.Close()
	a := e.login("", 303)
	b := e.login("", 303)
	// No session creates a lease until explicit scope selection.
	if len(e.s.leases) != 0 {
		t.Fatal("implicit grant")
	}
	result := e.call("POST", "/lease", e.grant.Scope, a, e.gateway.URL, 200)
	var l struct {
		Lease string
		Fence uint64
	}
	_ = json.NewDecoder(result.Body).Decode(&l)
	result.Body.Close()
	e.call("POST", "/lease", e.grant.Scope, b, e.gateway.URL, 403).Body.Close()
	wrong := e.grant.Scope
	wrong.Thread = "other"
	e.call("POST", "/mock", map[string]any{"scope": wrong, "lease": l.Lease, "fence": l.Fence}, a, e.gateway.URL, 403).Body.Close()
	input := map[string]any{"scope": e.grant.Scope, "lease": l.Lease, "fence": l.Fence}
	e.call("POST", "/mock", input, b, e.gateway.URL, 403).Body.Close()
	e.call("POST", "/mock", input, a, "https://foreign.invalid", 403).Body.Close()
	input["fence"] = l.Fence + 1
	e.call("POST", "/mock", input, a, e.gateway.URL, 403).Body.Close()
	input["fence"] = l.Fence
	e.call("POST", "/mock", input, a, e.gateway.URL, 204).Body.Close()
	e.call("POST", "/logout", nil, a, e.gateway.URL, 204).Body.Close()
	e.call("POST", "/mock", input, a, e.gateway.URL, 403).Body.Close()
	result = e.call("POST", "/lease", e.grant.Scope, b, e.gateway.URL, 200)
	var l2 struct {
		Lease string
		Fence uint64
	}
	_ = json.NewDecoder(result.Body).Decode(&l2)
	result.Body.Close()
	if l2.Fence <= l.Fence || l2.Lease == l.Lease {
		t.Fatal("lease fence not renewed")
	}
	e.call("POST", "/mock", input, b, e.gateway.URL, 403).Body.Close()
	e.advance(lifetime + time.Second)
	e.call("POST", "/mock", map[string]any{"scope": e.grant.Scope, "lease": l2.Lease, "fence": l2.Fence}, b, e.gateway.URL, 403).Body.Close()
	if e.s.mockWrites != 1 || len(e.s.leases) != 0 {
		t.Fatal("unexpected write or surviving lease")
	}
}
func TestSyntheticStepupRevocationAndNodeMismatch(t *testing.T) {
	e := setup(t)
	a := e.login("", 303)
	e.mu.Lock()
	e.peer.Personal = false
	e.mu.Unlock() // tagged/shared/non-personal proof denied
	e.call("POST", "/lease", e.grant.Scope, a, e.gateway.URL, 403).Body.Close()
	e.mu.Lock()
	e.peer = e.grant.Peer
	e.peer.User++
	e.mu.Unlock()
	e.call("POST", "/lease", e.grant.Scope, a, e.gateway.URL, 403).Body.Close()
	e.mu.Lock()
	e.peer = e.grant.Peer
	e.grant.Role = "observer"
	e.mu.Unlock()
	e.call("POST", "/lease", e.grant.Scope, a, e.gateway.URL, 403).Body.Close()
	e.mu.Lock()
	e.grant.Role = "debug"
	e.mu.Unlock()
	e.call("POST", "/lease", e.grant.Scope, a, e.gateway.URL, 403).Body.Close()
	b := e.login("", 303)
	e.mu.Lock()
	e.grant.Principal = "owner"
	e.mu.Unlock()
	e.call("POST", "/lease", e.grant.Scope, b, e.gateway.URL, 403).Body.Close()
}

func TestSyntheticCallbackReplayAndMissingNode(t *testing.T) {
	e := setup(t)
	c, state := e.start()
	e.advance(2 * time.Second)
	path := "/callback?code=fixture-code&state=" + url.QueryEscape(state)
	resp := e.call("GET", path, nil, c, "", 303)
	resp.Body.Close()
	e.call("GET", path, nil, c, "", 403).Body.Close()
	c, state = e.start()
	e.advance(2 * time.Second)
	e.mu.Lock()
	e.enabled = false
	e.mu.Unlock()
	e.call("GET", "/callback?code=fixture-code&state="+url.QueryEscape(state), nil, c, "", 403).Body.Close()
}
