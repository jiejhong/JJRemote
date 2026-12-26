// Package stepup is a fixture-only candidate. There is no production
// constructor, ingress adapter, Gateway route, Agent or device operation.
package stepup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	oidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const flowCookie = "__Host-jjremote-stepup-flow"
const sessionCookie = "__Host-jjremote-stepup"
const lifetime = 5 * time.Minute

type scope struct{ Host, Engine, Profile, Thread string }
type proof struct {
	Tailnet, Node, Key string
	User               uint64
	Trusted, Personal  bool
}
type grant struct {
	Peer                     proof
	Scope                    scope
	Principal, Role, Subject string
	Expires                  time.Time
}
type flow struct {
	Proof                  proof
	Grant                  grant
	State, Nonce, Verifier string
	Start, Expires         time.Time
}
type session struct {
	Proof   proof
	Grant   grant
	Expires time.Time
}
type lease struct {
	Session [32]byte
	ID      string
	Fence   uint64
}
type state struct {
	mu                                      sync.Mutex
	origin, issuer, clientID, group, method string
	oauth                                   oauth2.Config
	verifier                                *oidc.IDTokenVerifier
	client                                  *http.Client
	now                                     func() time.Time
	ingress                                 func(*http.Request) (proof, bool)
	resolve                                 func(proof, scope) (grant, bool)
	flows                                   map[[32]byte]flow
	sessions                                map[[32]byte]session
	leases                                  map[scope]lease
	fences                                  map[scope]uint64
	mockWrites                              int
}

func secureURL(raw string) (*url.URL, bool) {
	u, e := url.Parse(raw)
	return u, e == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}
func newState(ctx context.Context, issuer, origin, clientID, group, method string, client *http.Client, now func() time.Time, ingress func(*http.Request) (proof, bool), resolve func(proof, scope) (grant, bool)) (*state, error) {
	u, ok := secureURL(issuer)
	if !ok || u.Host == "" {
		return nil, errors.New("invalid issuer")
	}
	o, ok := secureURL(origin)
	if !ok || o.Path != "" || clientID == "" || group == "" || method == "" || client == nil || now == nil || ingress == nil || resolve == nil {
		return nil, errors.New("explicit fixture configuration required")
	}
	safe := *client
	safe.Timeout = 10 * time.Second
	safe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	provider, e := oidc.NewProvider(oidc.ClientContext(ctx, &safe), issuer)
	if e != nil {
		return nil, errors.New("discovery failed")
	}
	var meta struct {
		JWKS string `json:"jwks_uri"`
	}
	if provider.Claims(&meta) != nil {
		return nil, errors.New("invalid discovery")
	}
	endpoint := provider.Endpoint()
	endpoint.AuthStyle = oauth2.AuthStyleInParams
	for _, v := range []string{endpoint.AuthURL, endpoint.TokenURL, meta.JWKS} {
		if _, ok := secureURL(v); !ok {
			return nil, errors.New("HTTPS endpoints required")
		}
	}
	return &state{origin: origin, issuer: issuer, clientID: clientID, group: group, method: method, oauth: oauth2.Config{ClientID: clientID, RedirectURL: origin + "/callback", Endpoint: endpoint, Scopes: []string{"openid", "groups"}}, verifier: provider.Verifier(&oidc.Config{ClientID: clientID, SupportedSigningAlgs: []string{"RS256"}, Now: now}), client: &safe, now: now, ingress: ingress, resolve: resolve, flows: map[[32]byte]flow{}, sessions: map[[32]byte]session{}, leases: map[scope]lease{}, fences: map[scope]uint64{}}, nil
}
func random() string {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func hashHandle(v string) ([32]byte, bool) {
	var z [32]byte
	b, e := base64.RawURLEncoding.DecodeString(v)
	if e != nil || len(b) != 32 || base64.RawURLEncoding.EncodeToString(b) != v {
		return z, false
	}
	return sha256.Sum256(b), true
}
func readCookie(r *http.Request, name string) ([32]byte, bool) {
	var z [32]byte
	c := r.CookiesNamed(name)
	if len(c) != 1 {
		return z, false
	}
	return hashHandle(c[0].Value)
}
func cookie(w http.ResponseWriter, name, v string, ttl time.Duration, mode http.SameSite) {
	age := int(ttl.Seconds())
	if age <= 0 {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: v, Path: "/", Secure: true, HttpOnly: true, SameSite: mode, MaxAge: age, Expires: time.Now().Add(ttl)})
}
func deny(w http.ResponseWriter) { http.Error(w, "step-up denied", 403) }
func output(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func read(r *http.Request, out any) bool {
	if r.Header.Get("Content-Type") != "application/json" {
		return false
	}
	d := json.NewDecoder(io.LimitReader(r.Body, 4096))
	d.DisallowUnknownFields()
	return d.Decode(out) == nil && d.Decode(new(any)) == io.EOF
}
func (s *state) peer(r *http.Request, callback bool) (proof, bool) {
	var z proof
	for k := range r.Header {
		v := strings.ToLower(k)
		if strings.HasPrefix(v, "x-forwarded-") || strings.HasPrefix(v, "tailscale-") || strings.HasPrefix(v, "x-tailscale-") || v == "forwarded" || v == "x-real-ip" || v == "via" {
			return z, false
		}
	}
	if r.TLS == nil || "https://"+r.Host != s.origin || len(r.Header.Values("Authorization")) != 0 {
		return z, false
	}
	if !callback && (r.Header.Get("X-JJRemote-Stepup") != "1" || r.Header.Get("Origin") != s.origin || (r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Sec-Fetch-Site") != "same-origin")) {
		return z, false
	}
	// Trusted ingress closure is supplied by test code only. No headers,
	// IP address, cookie or ordinary transport can construct this proof.
	p, ok := s.ingress(r)
	return p, ok && p.Trusted && p.Personal && p.Tailnet != "" && p.Node != "" && p.Key != "" && p.User != 0
}
func (s *state) allowed(p proof, sc scope) (grant, bool) {
	g, ok := s.resolve(p, sc)
	return g, ok && g.Peer == p && g.Scope == sc && g.Role == "debug" && g.Principal != "" && g.Principal != "owner" && g.Subject != "" && s.now().Before(g.Expires) && sc.Host != "" && sc.Engine != "" && sc.Profile != "" && sc.Thread != ""
}
func (s *state) clearLocked(k [32]byte) {
	delete(s.sessions, k)
	for sc, l := range s.leases {
		if l.Session == k {
			delete(s.leases, sc)
		}
	}
}
func (s *state) sweepLocked() {
	now := s.now()
	for k, f := range s.flows {
		if !now.Before(f.Expires) {
			delete(s.flows, k)
		}
	}
	for k, v := range s.sessions {
		if !now.Before(v.Expires) {
			s.clearLocked(k)
		}
	}
}
func (s *state) start(w http.ResponseWriter, r *http.Request) {
	p, ok := s.peer(r, false)
	var sc scope
	if !ok || !read(r, &sc) {
		deny(w)
		return
	}
	g, ok := s.allowed(p, sc)
	if !ok {
		deny(w)
		return
	}
	handle, stateValue, nonce := random(), random(), random()
	k, ok := hashHandle(handle)
	if !ok || stateValue == "" || nonce == "" {
		deny(w)
		return
	}
	now := s.now()
	f := flow{p, g, stateValue, nonce, oauth2.GenerateVerifier(), now, now.Add(lifetime)}
	s.mu.Lock()
	s.sweepLocked()
	if previous, ok := readCookie(r, flowCookie); ok {
		delete(s.flows, previous)
	}
	if len(s.flows) >= 32 {
		s.mu.Unlock()
		deny(w)
		return
	}
	s.flows[k] = f
	s.mu.Unlock()
	cookie(w, flowCookie, handle, lifetime, http.SameSiteLaxMode)
	output(w, 200, map[string]string{"authorizationURL": s.oauth.AuthCodeURL(f.State, oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier), oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0"))})
}
func (s *state) callback(w http.ResponseWriter, r *http.Request) {
	p, ok := s.peer(r, true)
	k, keyOK := readCookie(r, flowCookie)
	s.mu.Lock()
	s.sweepLocked()
	f, found := s.flows[k]
	if keyOK {
		delete(s.flows, k)
	}
	s.mu.Unlock()
	cookie(w, flowCookie, "", -1, http.SameSiteLaxMode)
	q := r.URL.Query()
	if !ok || !keyOK || !found || p != f.Proof || len(q["state"]) != 1 || len(q["code"]) != 1 || q.Get("code") == "" || q.Get("error") != "" || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(f.State)) != 1 {
		deny(w)
		return
	}
	g, ok := s.allowed(p, f.Grant.Scope)
	if !ok || g != f.Grant {
		deny(w)
		return
	}
	ctx := oidc.ClientContext(r.Context(), s.client)
	tok, e := s.oauth.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(f.Verifier))
	if e != nil {
		deny(w)
		return
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok || len(raw) > 64<<10 {
		deny(w)
		return
	}
	id, e := s.verifier.Verify(ctx, raw)
	if e != nil || id.Issuer != s.issuer || len(id.Audience) != 1 || id.Audience[0] != s.clientID || id.Subject != g.Subject || id.Nonce != f.Nonce {
		deny(w)
		return
	}
	var claims struct {
		AuthTime        *int64   `json:"auth_time"`
		AMR             []string `json:"amr"`
		Groups          []string `json:"groups"`
		AuthorizedParty string   `json:"azp"`
	}
	if id.Claims(&claims) != nil || claims.AuthTime == nil || *claims.AuthTime <= f.Start.Unix() || *claims.AuthTime > s.now().Unix() || (claims.AuthorizedParty != "" && claims.AuthorizedParty != s.clientID) {
		deny(w)
		return
	}
	method, group := false, false
	for _, v := range claims.AMR {
		if v == s.method {
			method = true
		}
	}
	for _, v := range claims.Groups {
		if v == s.group {
			group = true
		}
	}
	if !method || !group {
		deny(w)
		return
	}
	// Check current grant again after network exchange.
	g2, ok := s.allowed(p, g.Scope)
	if !ok || g2 != g {
		deny(w)
		return
	}
	handle := random()
	sid, ok := hashHandle(handle)
	if !ok {
		deny(w)
		return
	}
	expiry := s.now().Add(lifetime)
	if id.Expiry.Before(expiry) {
		expiry = id.Expiry
	}
	if g.Expires.Before(expiry) {
		expiry = g.Expires
	}
	if !s.now().Before(expiry) {
		deny(w)
		return
	}
	s.mu.Lock()
	s.sweepLocked()
	if prev, ok := readCookie(r, sessionCookie); ok {
		s.clearLocked(prev)
	}
	if len(s.sessions) >= 32 {
		s.mu.Unlock()
		deny(w)
		return
	}
	s.sessions[sid] = session{p, g, expiry}
	s.mu.Unlock()
	cookie(w, sessionCookie, handle, expiry.Sub(s.now()), http.SameSiteStrictMode)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
func (s *state) authenticatedLocked(r *http.Request, p proof) ([32]byte, session, bool) {
	k, ok := readCookie(r, sessionCookie)
	s.sweepLocked()
	v, exists := s.sessions[k]
	if !ok || !exists || v.Proof != p {
		return k, v, false
	}
	g, ok := s.allowed(p, v.Grant.Scope)
	if !ok || g != v.Grant {
		s.clearLocked(k)
		return k, v, false
	}
	return k, v, true
}
func (s *state) operation(w http.ResponseWriter, r *http.Request) {
	p, ok := s.peer(r, false)
	if !ok {
		deny(w)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k, v, ok := s.authenticatedLocked(r, p)
	if !ok {
		deny(w)
		return
	}
	sc := v.Grant.Scope
	switch r.URL.Path {
	case "/logout":
		s.clearLocked(k)
		cookie(w, sessionCookie, "", -1, http.SameSiteStrictMode)
		w.WriteHeader(204)
	case "/lease":
		var desired scope
		if !read(r, &desired) || desired != sc {
			deny(w)
			return
		}
		if _, ok := s.leases[sc]; ok {
			deny(w)
			return
		} // explicit one exclusive lease
		id := random()
		if id == "" {
			deny(w)
			return
		}
		s.fences[sc]++
		l := lease{k, id, s.fences[sc]}
		s.leases[sc] = l
		output(w, 200, map[string]any{"lease": id, "fence": l.Fence})
	case "/mock", "/release":
		var in struct {
			Scope scope
			Lease string
			Fence uint64
		}
		l, ok := s.leases[sc]
		if !read(r, &in) || !ok || in.Scope != sc || l.Session != k || in.Fence != l.Fence || in.Lease != l.ID {
			deny(w)
			return
		}
		if r.URL.Path == "/release" {
			delete(s.leases, sc)
		} else {
			s.mockWrites++
		}
		w.WriteHeader(204)
	default:
		deny(w)
	}
}
func (s *state) handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /start", s.start)
	m.HandleFunc("GET /callback", s.callback)
	for _, p := range []string{"/logout", "/lease", "/mock", "/release"} {
		m.HandleFunc("POST "+p, s.operation)
	}
	m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		m.ServeHTTP(w, r)
	})
}
