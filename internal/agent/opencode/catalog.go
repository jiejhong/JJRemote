package opencode

import (
	"context"
	"encoding/json"
	"github.com/jiejhong/JJRemote/internal/agent"
	"net/url"
)

type listedSession struct {
	nativeSession
	Title string
	Time  struct{ Updated int64 }
}

func (a *Adapter) Version() string { return Version }
func (a *Adapter) session(t listedSession, active map[string]json.RawMessage) agent.NativeSession {
	status := "idle"
	if active[t.ID] != nil {
		status = "active"
	}
	return agent.NativeSession{NativeBinding: a.binding(t.nativeSession, t.Location.Directory), Title: t.Title, UpdatedAt: t.Time.Updated, Status: status, Materialized: true}
}
func (a *Adapter) activeSessions(ctx context.Context, s *server) (map[string]json.RawMessage, error) {
	var x struct{ Data map[string]json.RawMessage }
	e := s.json(ctx, "GET", "/api/session/active", nil, &x)
	if e != nil || x.Data == nil {
		return nil, agent.ErrUnsupported
	}
	return x.Data, nil
}
func (a *Adapter) Discover(ctx context.Context, cwds []string, cursor string) (agent.CatalogPage, error) {
	out := agent.CatalogPage{Sessions: []agent.NativeSession{}}
	if len(cwds) == 0 {
		return out, nil
	}
	if len(cursor) > 2048 {
		return out, agent.ErrUnsupported
	}
	s, e := a.get(ctx)
	if e != nil {
		return out, e
	}
	q := url.Values{"limit": {"50"}, "order": {"desc"}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var x struct {
		Data   []listedSession
		Cursor struct{ Next string }
	}
	if e = s.json(ctx, "GET", "/api/session?"+q.Encode(), nil, &x); e != nil || x.Data == nil {
		return out, agent.ErrUnsupported
	}
	active, e := a.activeSessions(ctx, s)
	if e != nil {
		return out, e
	}
	for _, t := range x.Data {
		for _, cwd := range cwds {
			if samePath(t.Location.Directory, cwd) {
				if _, e = a.native(ctx, s, t.ID, cwd); e == nil {
					out.Sessions = append(out.Sessions, a.session(t, active))
				}
				break
			}
		}
	}
	out.NextCursor = x.Cursor.Next
	return out, nil
}
func (a *Adapter) Inspect(ctx context.Context, id, cwd string) (agent.NativeSession, error) {
	s, e := a.get(ctx)
	if e != nil {
		return agent.NativeSession{}, e
	}
	n, e := a.native(ctx, s, id, cwd)
	if e != nil {
		return agent.NativeSession{}, e
	}
	active, e := a.activeSessions(ctx, s)
	if e != nil {
		return agent.NativeSession{}, e
	}
	return a.session(listedSession{nativeSession: n}, active), nil
}
