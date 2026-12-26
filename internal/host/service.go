package host

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/agenthub"
	"github.com/jiejhong/JJRemote/internal/discovery"
	"github.com/jiejhong/JJRemote/internal/session"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

var ErrForbidden = errors.New("native session permission denied")
var ErrLease = errors.New("native debug lease occupied or expired")
var idRE = regexp.MustCompile("^[A-Za-z0-9_-]{1,80}$")

const maxObserverScopes = 500
const maxDebugScopes = 100

type Scope struct {
	Engine          string `json:"engine"`
	ProfileScopeID  string `json:"profileScopeId"`
	NativeSessionID string `json:"nativeSessionId"`
}
type Principal struct {
	ID     string  `json:"id"`
	Role   string  `json:"role"`
	Scopes []Scope `json:"-"`
	digest [32]byte
}

func (p Principal) Allows(s Scope) bool {
	if p.Role == "owner" {
		return true
	}
	for _, v := range p.Scopes {
		if v == s {
			return true
		}
	}
	return false
}
func (p Principal) Debug() bool { return p.Role == "owner" || p.Role == "debug" }

type Info struct {
	HostID          string    `json:"hostId"`
	Name            string    `json:"name"`
	ProtocolVersion int       `json:"protocolVersion"`
	Principal       Principal `json:"principal"`
	Capabilities    []string  `json:"capabilities"`
}
type ConnectInput struct {
	HostID             string `json:"hostId"`
	Engine             string `json:"engine"`
	ProfileScopeID     string `json:"profileScopeId"`
	NativeSessionID    string `json:"nativeSessionId"`
	LabSessionID       string `json:"labSessionId,omitempty"`
	Mode               string `json:"mode"`
	ClientConnectionID string `json:"clientConnectionId"`
}

func (i ConnectInput) scope() Scope { return Scope{i.Engine, i.ProfileScopeID, i.NativeSessionID} }

type Connection struct {
	ID                 string        `json:"connectionId"`
	ClientConnectionID string        `json:"clientConnectionId"`
	HostID             string        `json:"hostId"`
	Scope              Scope         `json:"scope"`
	UserID             string        `json:"userId"`
	Mode               string        `json:"mode"`
	LeaseID            string        `json:"leaseId,omitempty"`
	Fence              int64         `json:"fence"`
	ExpiresInSeconds   int           `json:"expiresInSeconds"`
	Binding            agent.Binding `json:"binding"`
	expires            time.Time
}
type Service struct {
	mu          sync.Mutex
	store       *session.Store
	hub         *agenthub.Hub
	discovery   *discovery.Service
	handoffRoot string
	id, name    string
	principals  []Principal
	connections map[string]*Connection
	external    map[string]ExternalObserver
	writers     map[Scope]string
	ttl         time.Duration
	now         func() time.Time
}

func randomID() string {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}
func privateFile(path string) error {
	f, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !f.Mode().IsRegular() || f.Size() > 64<<10 || (runtime.GOOS != "windows" && f.Mode().Perm()&0077 != 0) {
		return ErrForbidden
	}
	return nil
}
func HostID(root string) (string, error) {
	path := filepath.Join(root, "host-id")
	if e := privateFile(path); e == nil {
		b, e := os.ReadFile(path)
		s := strings.TrimSpace(string(b))
		decoded, decodeErr := hex.DecodeString(s)
		if e != nil || decodeErr != nil || len(decoded) != 32 {
			return "", ErrForbidden
		}
		return s, nil
	} else if !os.IsNotExist(e) {
		return "", e
	}
	id := randomID()
	if id == "" {
		return "", ErrForbidden
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", e
	}
	defer f.Close()
	if _, e = f.WriteString(id + "\n"); e != nil {
		return "", e
	}
	return id, f.Sync()
}
func loadUsers(path, owner string) ([]Principal, error) {
	p := []Principal{{ID: "owner", Role: "owner", digest: sha256.Sum256([]byte(owner))}}
	if path == "" {
		return p, nil
	}
	if !filepath.IsAbs(path) || privateFile(path) != nil {
		return nil, ErrForbidden
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var cfg struct {
		Users []struct {
			ID, Token, Role string
			Scopes          []Scope
		}
	}
	if d.Decode(&cfg) != nil || d.Decode(new(any)) != io.EOF || len(cfg.Users) > 32 {
		return nil, ErrForbidden
	}
	ids := map[string]bool{"owner": true}
	digests := map[[32]byte]bool{p[0].digest: true}
	for _, u := range cfg.Users {
		h := sha256.Sum256([]byte(u.Token))
		maxScopes := maxDebugScopes
		if u.Role == "observer" {
			maxScopes = maxObserverScopes
		}
		if !idRE.MatchString(u.ID) || ids[u.ID] || digests[h] || len(u.Token) < 32 || len(u.Token) > 256 || strings.ContainsAny(u.Token, "\r\n\t ") || (u.Role != "observer" && u.Role != "debug") || len(u.Scopes) == 0 || len(u.Scopes) > maxScopes {
			return nil, ErrForbidden
		}
		for _, s := range u.Scopes {
			if s.Engine != "codex" && s.Engine != "opencode" && s.Engine != "claude" || s.ProfileScopeID == "" || s.NativeSessionID == "" || len(s.NativeSessionID) > 128 {
				return nil, ErrForbidden
			}
		}
		ids[u.ID] = true
		digests[h] = true
		p = append(p, Principal{ID: u.ID, Role: u.Role, Scopes: u.Scopes, digest: h})
	}
	return p, nil
}
func New(s *session.Store, h *agenthub.Hub, id, name, owner, users string) (*Service, error) {
	return NewWithDiscovery(s, h, id, name, owner, users, nil)
}

func NewWithDiscovery(s *session.Store, h *agenthub.Hub, id, name, owner, users string, existing *discovery.Service) (*Service, error) {

	ps, e := loadUsers(users, owner)
	if e != nil {
		return nil, e
	}
	if id == "" || name == "" {
		return nil, ErrForbidden
	}
	return &Service{store: s, hub: h, discovery: existing, id: id, name: name, principals: ps, connections: map[string]*Connection{}, external: map[string]ExternalObserver{}, writers: map[Scope]string{}, ttl: 20 * time.Second, now: time.Now}, nil
}
func (s *Service) Authenticate(token string) (Principal, bool) {
	if len(token) < 32 || len(token) > 256 {
		return Principal{}, false
	}
	h := sha256.Sum256([]byte(token))
	for _, p := range s.principals {
		if subtle.ConstantTimeCompare(h[:], p.digest[:]) == 1 {
			return p, true
		}
	}
	return Principal{}, false
}
func (s *Service) Info(p Principal) Info {
	return Info{s.id, s.name, 1, p, []string{"native_catalog", "single_debug_lease", "observer", "authenticated_replay"}}
}
func (s *Service) Engines(ctx context.Context, p Principal) []agenthub.EngineInfo {
	out := []agenthub.EngineInfo{}
	if s.hub != nil {
		out = s.hub.EngineInfo()
	} else {
		for _, engine := range []string{"codex", "opencode", "claude"} {
			zero := 0
			out = append(out, agenthub.EngineInfo{Engine: engine, ProfileScopeID: "jjremote-" + engine, Status: "not_configured", Count: &zero, Capabilities: []string{}})
		}
	}
	for _, info := range s.discovery.Engines() {
		ids := allowedNativeIDs(p, info.Engine, info.ProfileScopeID)
		if p.Role != "owner" && len(ids) == 0 {
			continue
		}
		page, e := s.discovery.Catalog(ctx, info.Engine, info.ProfileScopeID, "", ids, p.Role == "owner")
		if e != nil {
			info.Status = "unavailable"
		} else {
			info.Count = page.Total
			if info.Count == nil {
				zero := 0
				info.Count = &zero
			}
		}
		out = append(out, info)
	}
	filtered := []agenthub.EngineInfo{}
	for _, info := range out {
		if p.Role == "owner" || len(allowedNativeIDs(p, info.Engine, info.ProfileScopeID)) > 0 {
			filtered = append(filtered, info)
		}
	}
	return filtered
}
func allowedNativeIDs(p Principal, engine, scope string) []string {
	ids := []string{}
	for _, v := range p.Scopes {
		if v.Engine == engine && v.ProfileScopeID == scope {
			ids = append(ids, v.NativeSessionID)
		}
	}
	return ids
}
func (s *Service) Catalog(ctx context.Context, p Principal, engine, scope, cursor string) (agenthub.NativePage, error) {
	if s.discovery.Has(engine, scope) {
		ids := allowedNativeIDs(p, engine, scope)
		if p.Role != "owner" && len(ids) == 0 {
			return agenthub.NativePage{}, ErrForbidden
		}
		page, e := s.discovery.Catalog(ctx, engine, scope, cursor, ids, p.Role == "owner")
		if e == nil {
			for idx := range page.Sessions {
				s.markExternalHandoff(ctx, p, &page.Sessions[idx])
				page.Sessions[idx].DebugReadiness = debugReadiness(p, page.Sessions[idx], false)
			}
		}
		return page, e
	}
	if s.hub == nil {
		return agenthub.NativePage{}, agent.ErrUnavailable
	}
	ok := p.Role == "owner"
	for _, v := range p.Scopes {
		if v.Engine == engine && v.ProfileScopeID == scope {
			ok = true
		}
	}
	if !ok {
		return agenthub.NativePage{}, ErrForbidden
	}
	page := agenthub.NativePage{Sessions: []agenthub.NativeEntry{}}
	if p.Role == "owner" {
		var e error
		page, e = s.hub.Catalog(ctx, engine, scope, cursor)
		if e != nil {
			return page, e
		}
	} else {
		// Do not enumerate unauthorized native entries, expose their cursor, or
		// return their metadata. A scoped identity sees managed exact IDs only.
		if cursor != "" {
			return page, session.ErrInvalid
		}
		seen := map[string]bool{}
		for _, allowed := range p.Scopes {
			if allowed.Engine != engine || allowed.ProfileScopeID != scope || seen[allowed.NativeSessionID] {
				continue
			}
			seen[allowed.NativeSessionID] = true
			n, e := s.hub.CatalogExact(ctx, engine, scope, allowed.NativeSessionID)
			if e == nil {
				page.Sessions = append(page.Sessions, n)
			}
		}
	}
	filtered := []agenthub.NativeEntry{}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	for _, n := range page.Sessions {
		sc := Scope{engine, scope, n.ThreadID}
		if p.Allows(sc) {
			if s.writers[sc] != "" {
				n.DebugAvailable = false
			}
			if !p.Debug() {
				n.DebugAvailable = false
			}
			s.markManagedHandoff(ctx, p, &n)
			n.DebugReadiness = debugReadiness(p, n, s.writers[sc] != "")
			filtered = append(filtered, n)
		}
	}
	page.Sessions = filtered
	return page, nil
}
func (s *Service) expireLocked() {
	now := s.now()
	for id, c := range s.connections {
		if !c.expires.After(now) {
			s.removeLocked(id)
		}
	}
}
func (s *Service) removeLocked(id string) {
	c := s.connections[id]
	if c == nil {
		return
	}
	if s.writers[c.Scope] == id {
		delete(s.writers, c.Scope)
	}
	delete(s.connections, id)
}
func (s *Service) audit(ctx context.Context, c Connection, action, rid, result string) error {
	return s.store.ControlAudit(ctx, session.ControlAudit{HostID: s.id, Engine: c.Scope.Engine, Scope: c.Scope.ProfileScopeID, NativeID: c.Scope.NativeSessionID, UserID: c.UserID, Mode: c.Mode, Fence: c.Fence, RequestID: rid, Action: action, Result: result})
}
func (s *Service) Connect(ctx context.Context, p Principal, i ConnectInput) (Connection, error) {
	// Metadata catalog entries are not managed bindings. Never opportunistically
	// attach, resume, create a replacement thread or grant a lease to an external profile.
	if s.discovery.Has(i.Engine, i.ProfileScopeID) {
		return Connection{}, ErrForbidden
	}

	if s.hub == nil {
		return Connection{}, agent.ErrUnavailable
	}
	scope := i.scope()
	if i.HostID != s.id || !p.Allows(scope) || !idRE.MatchString(i.ClientConnectionID) || (i.Mode != "observer" && i.Mode != "debug") || (i.Mode == "debug" && !p.Debug()) {
		return Connection{}, ErrForbidden
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	if len(s.connections) >= 128 {
		return Connection{}, ErrLease
	}
	if i.Mode == "debug" && !s.allowManagedWrite(ctx, p, scope) {
		return Connection{}, ErrForbidden
	}
	if i.Mode == "debug" && s.writers[scope] != "" {
		return Connection{}, ErrLease
	}
	// Resolve under the same authority lock, rechecking exact native metadata and canonical binding.
	b, e := s.hub.ResolveNative(ctx, i.Engine, i.ProfileScopeID, i.NativeSessionID, i.LabSessionID, i.Mode)
	if e != nil {
		return Connection{}, e
	}
	id := randomID()
	if id == "" {
		return Connection{}, ErrForbidden
	}
	c := Connection{ID: id, ClientConnectionID: i.ClientConnectionID, HostID: s.id, Scope: scope, UserID: p.ID, Mode: i.Mode, Binding: b, ExpiresInSeconds: int(s.ttl.Seconds()), expires: s.now().Add(s.ttl)}
	if i.Mode == "debug" {
		key := s.id + "|" + scope.Engine + "|" + scope.ProfileScopeID + "|" + scope.NativeSessionID
		c.Fence, e = s.store.NextFence(ctx, key)
		if e != nil {
			return Connection{}, e
		}
		c.LeaseID = randomID()
		if c.LeaseID == "" {
			return Connection{}, ErrForbidden
		}
	}
	if e = s.audit(ctx, c, "connect", "", "accepted"); e != nil {
		return Connection{}, e
	}
	s.connections[id] = &c
	if i.Mode == "debug" {
		s.writers[scope] = id
	}
	return c, nil
}
func (s *Service) getLocked(p Principal, id string) (*Connection, error) {
	s.expireLocked()
	c := s.connections[id]
	if c == nil {
		return nil, ErrLease
	}
	if c.UserID != p.ID || !p.Allows(c.Scope) {
		return nil, ErrForbidden
	}
	return c, nil
}
func (s *Service) Read(p Principal, id string) (Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, e := s.getLocked(p, id)
	if e != nil {
		return Connection{}, e
	}
	out := *c
	out.LeaseID = ""
	return out, nil
}
func (s *Service) Heartbeat(p Principal, id, lease string, fence int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, e := s.getLocked(p, id)
	if e != nil {
		return e
	}
	if c.Mode == "debug" && (c.LeaseID != lease || c.Fence != fence || s.writers[c.Scope] != id) {
		return ErrLease
	}
	c.expires = s.now().Add(s.ttl)
	return nil
}
func (s *Service) Release(ctx context.Context, p Principal, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, e := s.getLocked(p, id)
	if e != nil {
		return e
	}
	if e = s.audit(ctx, *c, "release", "", "accepted"); e != nil {
		return e
	}
	s.removeLocked(id)
	return nil
}
func (s *Service) WithWrite(ctx context.Context, p Principal, id, lease string, fence int64, sid, bid, action, rid string, fn func(Connection) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, e := s.getLocked(p, id)
	if e != nil {
		return e
	}
	if c.Mode != "debug" || !p.Debug() || !s.allowManagedWrite(ctx, p, c.Scope) {
		return ErrForbidden
	}
	if c.LeaseID != lease || c.Fence != fence || s.writers[c.Scope] != id || !c.expires.After(s.now()) {
		return ErrLease
	}
	if (sid != "" && c.Binding.SessionID != sid) || (bid != "" && c.Binding.ID != bid) {
		return ErrForbidden
	}
	if e = s.audit(ctx, *c, action, rid, "dispatch"); e != nil {
		return e
	}
	e = fn(*c)
	outcome := "accepted"
	if e != nil {
		outcome = "refused"
	}
	aCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = s.audit(aCtx, *c, action, rid, outcome)
	return e
}
