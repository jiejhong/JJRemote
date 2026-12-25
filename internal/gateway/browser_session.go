package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jiejhong/JJRemote/internal/host"
)

const browserCookie = "__Host-jjremote-session"
const browserLifetime = 30 * time.Minute
const browserSessionLimit = 256

type browserSession struct {
	principal host.Principal
	origin    string
	expires   time.Time
}
type browserSessions struct {
	mu      sync.Mutex
	records map[[32]byte]browserSession
	now     func() time.Time
}

func (s *browserSessions) time() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}
func browserKey(r *http.Request) ([32]byte, bool) {
	var empty [32]byte
	cookies := r.CookiesNamed(browserCookie)
	if len(cookies) != 1 {
		return empty, false
	}
	raw, e := base64.RawURLEncoding.DecodeString(cookies[0].Value)
	if e != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != cookies[0].Value {
		return empty, false
	}
	return sha256.Sum256(raw), true
}
func (s *browserSessions) lookup(r *http.Request) (browserSession, bool) {
	key, ok := browserKey(r)
	if !ok {
		return browserSession{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, exists := s.records[key]
	if !exists || v.origin != requestOrigin(r) {
		return browserSession{}, false
	}
	if !s.time().Before(v.expires) {
		delete(s.records, key)
		return browserSession{}, false
	}
	return v, true
}
func (s *browserSessions) revoke(r *http.Request) {
	key, ok := browserKey(r)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, exists := s.records[key]; exists && v.origin == requestOrigin(r) {
		delete(s.records, key)
	}
}
func cookie(value string, age int, expires time.Time) *http.Cookie {
	return &http.Cookie{Name: browserCookie, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: age, Expires: expires}
}
func browserRequest(w http.ResponseWriter, r *http.Request) bool {
	if r.TLS == nil {
		writeError(w, 403, "https_required")
		return false
	}
	// Custom header forces cross-origin fetches through CORS preflight. The
	// gateway does not grant CORS. Mutations additionally require exact Origin.
	if r.Header.Get("X-JJRemote-Browser-Session") != "1" {
		writeError(w, 403, "browser_session_header_required")
		return false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		writeError(w, 403, "invalid_origin")
		return false
	}
	origin := r.Header.Get("Origin")
	if (origin != "" && origin != requestOrigin(r)) || (r.Method != http.MethodGet && r.Method != http.MethodHead && origin != requestOrigin(r)) {
		writeError(w, 403, "invalid_origin")
		return false
	}
	return true
}
func (g *Gateway) browserLogin(w http.ResponseWriter, r *http.Request) {
	if !browserRequest(w, r) {
		return
	}
	values := r.Header.Values("Authorization")
	if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") {
		writeError(w, 401, "unauthorized")
		return
	}
	token := strings.TrimPrefix(values[0], "Bearer ")
	var p host.Principal
	var ok bool
	if g.hosts != nil {
		p, ok = g.hosts.Authenticate(token)
	} else {
		ok = subtle.ConstantTimeCompare([]byte(token), []byte(g.token)) == 1
		if ok {
			p = host.Principal{ID: "owner", Role: "owner"}
		}
	}
	if !ok {
		writeError(w, 401, "unauthorized")
		return
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		writeError(w, 503, "unavailable")
		return
	}
	g.browser.revoke(r)
	expires := g.browser.time().Add(browserLifetime)
	g.browser.mu.Lock()
	if g.browser.records == nil {
		g.browser.records = make(map[[32]byte]browserSession)
	}
	for k, v := range g.browser.records {
		if !g.browser.time().Before(v.expires) {
			delete(g.browser.records, k)
		}
	}
	if len(g.browser.records) >= browserSessionLimit {
		g.browser.mu.Unlock()
		writeError(w, 503, "browser_session_limit")
		return
	}
	g.browser.records[sha256.Sum256(raw[:])] = browserSession{p, requestOrigin(r), expires}
	g.browser.mu.Unlock()
	http.SetCookie(w, cookie(base64.RawURLEncoding.EncodeToString(raw[:]), int(browserLifetime.Seconds()), expires))
	g.browserStatusJSON(w, browserSession{p, requestOrigin(r), expires})
}
func (g *Gateway) browserStatusJSON(w http.ResponseWriter, v browserSession) {
	writeJSON(w, 200, map[string]any{"principal": v.principal, "expiresAt": v.expires.UTC(), "mode": "read_only_directory"})
}
func (g *Gateway) browserStatus(w http.ResponseWriter, r *http.Request) {
	if !browserRequest(w, r) {
		return
	}
	v, ok := g.browser.lookup(r)
	if !ok {
		writeError(w, 401, "unauthorized")
		return
	}
	g.browserStatusJSON(w, v)
}
func (g *Gateway) browserLogout(w http.ResponseWriter, r *http.Request) {
	if !browserRequest(w, r) {
		return
	}
	g.browser.revoke(r)
	http.SetCookie(w, cookie("", -1, time.Unix(1, 0)))
	w.WriteHeader(204)
}

// Only explicitly wired read-only directory endpoints may use browser
// identity. No cookie fallback if an Authorization header is present.
func (g *Gateway) browserDirectory(next http.HandlerFunc, ownerOnly bool) http.HandlerFunc {
	var bearer http.HandlerFunc
	if ownerOnly {
		bearer = g.authorize(next)
	} else {
		bearer = g.anyAuth(next)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values("Authorization")) != 0 || len(r.CookiesNamed(browserCookie)) == 0 {
			bearer(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, 405, "method_not_allowed")
			return
		}
		if !browserRequest(w, r) {
			return
		}
		v, ok := g.browser.lookup(r)
		if !ok {
			writeError(w, 401, "unauthorized")
			return
		}
		if ownerOnly && v.principal.Role != "owner" {
			writeError(w, 403, "native_permission_denied")
			return
		}
		if !ownerOnly && g.hosts == nil {
			writeError(w, 503, "native_agent_unavailable")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, v.principal)))
	}
}
