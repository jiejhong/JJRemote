package host

import (
	"context"
	"github.com/jiejhong/JJRemote/internal/agent"
	"time"
)

// ExternalObserver is deliberately separate from managed Binding/WriteLease:
// no access to a LabSession or write methods, no native process ownership.
type ExternalObserver struct {
	ID               string `json:"connectionId"`
	HostID           string `json:"hostId"`
	Scope            Scope  `json:"scope"`
	UserID           string `json:"userId"`
	Mode             string `json:"mode"`
	ExpiresInSeconds int    `json:"expiresInSeconds"`
	clientID         string
	expires          time.Time
	reading          bool
	lastRead         time.Time
}

func (s *Service) expireExternalLocked() {
	now := s.now()
	for id, c := range s.external {
		if !c.expires.After(now) {
			delete(s.external, id)
		}
	}
}
func (s *Service) ConnectExternal(ctx context.Context, p Principal, in ConnectInput) (ExternalObserver, error) {
	scope := in.scope()
	if in.Mode != "observer" || !p.Allows(scope) || in.HostID != s.id || !s.discovery.Has(scope.Engine, scope.ProfileScopeID) || !idRE.MatchString(in.ClientConnectionID) || in.LabSessionID != "" {
		return ExternalObserver{}, ErrForbidden
	}
	if _, e := s.discovery.Exact(ctx, scope.Engine, scope.ProfileScopeID, scope.NativeSessionID); e != nil {
		return ExternalObserver{}, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireExternalLocked()
	if len(s.external) >= 128 {
		return ExternalObserver{}, ErrLease
	}
	count := 0
	for _, c := range s.external {
		if c.UserID == p.ID && c.Scope == scope && c.clientID == in.ClientConnectionID {
			return c, nil
		}
		if c.UserID == p.ID {
			count++
		}
	}
	if count >= 8 {
		return ExternalObserver{}, ErrLease
	}
	id := randomID()
	if id == "" {
		return ExternalObserver{}, agent.ErrUnavailable
	}
	c := ExternalObserver{ID: id, HostID: s.id, Scope: scope, UserID: p.ID, Mode: "observer", ExpiresInSeconds: 30, clientID: in.ClientConnectionID, expires: s.now().Add(30 * time.Second)}
	s.external[id] = c
	return c, nil
}
func (s *Service) ReadExternal(p Principal, id string) (ExternalObserver, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireExternalLocked()
	c, ok := s.external[id]
	if !ok || c.UserID != p.ID || !p.Allows(c.Scope) {
		return ExternalObserver{}, ErrForbidden
	}
	c.expires = s.now().Add(30 * time.Second)
	s.external[id] = c
	return c, nil
}
func (s *Service) ReleaseExternal(p Principal, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireExternalLocked()
	c, ok := s.external[id]
	if !ok || c.UserID != p.ID || !p.Allows(c.Scope) {
		return ErrForbidden
	}
	delete(s.external, id)
	return nil
}
func (s *Service) ExternalHistory(ctx context.Context, p Principal, id, cursor string) (agent.HistoryPage, error) {
	s.mu.Lock()
	s.expireExternalLocked()
	c, ok := s.external[id]
	if !ok || c.UserID != p.ID || !p.Allows(c.Scope) {
		s.mu.Unlock()
		return agent.HistoryPage{}, ErrForbidden
	}
	readers := 0
	for _, v := range s.external {
		if v.reading {
			readers++
		}
	}
	if c.reading || readers >= 8 || (!c.lastRead.IsZero() && s.now().Sub(c.lastRead) < 200*time.Millisecond) {
		s.mu.Unlock()
		return agent.HistoryPage{}, ErrLease
	}
	c.reading = true
	c.lastRead = s.now()
	c.expires = s.now().Add(30 * time.Second)
	s.external[id] = c
	s.mu.Unlock()
	page, e := s.discovery.History(ctx, c.Scope.Engine, c.Scope.ProfileScopeID, c.Scope.NativeSessionID, cursor)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireExternalLocked()
	current, ok := s.external[id]
	if !ok || current.UserID != p.ID || !p.Allows(current.Scope) {
		return agent.HistoryPage{}, ErrForbidden
	}
	current.reading = false
	current.expires = s.now().Add(30 * time.Second)
	s.external[id] = current
	if e != nil {
		return agent.HistoryPage{}, e
	}
	return page, nil
}
