package codex

import (
	"context"
	"github.com/jiejhong/JJRemote/internal/agent"
	"strings"
)

type listedThread struct {
	nativeThread
	Name      string `json:"name"`
	UpdatedAt int64  `json:"updatedAt"`
}

func (a *Adapter) Version() string { return a.version }
func (a *Adapter) session(t listedThread) agent.NativeSession {
	status := t.Status.Type
	if status == "" {
		status = "unknown"
	}
	return agent.NativeSession{NativeBinding: a.binding(t.nativeThread), Title: t.Name, UpdatedAt: t.UpdatedAt, Status: status, Materialized: true}
}
func (a *Adapter) Discover(ctx context.Context, cwds []string, cursor string) (agent.CatalogPage, error) {
	out := agent.CatalogPage{Sessions: []agent.NativeSession{}}
	if len(cwds) == 0 {
		return out, nil
	}
	if len(cwds) > 100 || len(cursor) > 2048 {
		return out, agent.ErrUnsupported
	}
	r, e := a.get(ctx)
	if e != nil {
		return out, e
	}
	params := map[string]any{"cwd": cwds, "limit": 50, "sortKey": "updated_at", "sortDirection": "desc", "archived": false}
	if cursor != "" {
		params["cursor"] = cursor
	}
	var x struct {
		Data       []listedThread `json:"data"`
		NextCursor string         `json:"nextCursor"`
	}
	if e = r.call(ctx, "thread/list", params, &x); e != nil {
		return out, agent.ErrUnsupported
	}
	if x.Data == nil {
		return out, agent.ErrUnsupported
	}
	for _, t := range x.Data {
		for _, cwd := range cwds {
			if samePath(t.Cwd, cwd) && a.validate(t.nativeThread, t.ID, cwd) == nil {
				out.Sessions = append(out.Sessions, a.session(t))
				break
			}
		}
	}
	out.NextCursor = x.NextCursor
	return out, nil
}
func (a *Adapter) Inspect(ctx context.Context, id, cwd string) (agent.NativeSession, error) {
	if !ValidThreadID(id) || strings.TrimSpace(cwd) == "" {
		return agent.NativeSession{}, agent.ErrIdentity
	}
	r, e := a.get(ctx)
	if e != nil {
		return agent.NativeSession{}, e
	}
	var x struct {
		Thread listedThread `json:"thread"`
	}
	if e = r.call(ctx, "thread/read", map[string]any{"threadId": id, "includeTurns": false}, &x); e != nil {
		a.mu.Lock()
		fresh := a.fresh[id] && samePath(a.loaded[id], cwd)
		a.mu.Unlock()
		if !fresh {
			return agent.NativeSession{}, agent.ErrIdentity
		}
		var loaded struct{ Data []string }
		if e = r.call(ctx, "thread/loaded/list", map[string]any{"limit": 100}, &loaded); e != nil {
			return agent.NativeSession{}, agent.ErrIdentity
		}
		for _, v := range loaded.Data {
			if v == id {
				return agent.NativeSession{NativeBinding: agent.NativeBinding{Engine: "codex", ThreadID: id, Cwd: cwd, ProfileRef: "jjremote-codex", CLIVersion: a.version}, Status: "idle", Materialized: false}, nil
			}
		}
		return agent.NativeSession{}, agent.ErrIdentity
	}
	if e = a.validate(x.Thread.nativeThread, id, cwd); e != nil {
		return agent.NativeSession{}, e
	}
	return a.session(x.Thread), nil
}
