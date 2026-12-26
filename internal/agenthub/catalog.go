package agenthub

import (
	"context"
	"errors"
	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/session"
	"path/filepath"
	"runtime"
	"strings"
)

type EngineInfo struct {
	Engine         string   `json:"engine"`
	Version        string   `json:"version"`
	ProfileScopeID string   `json:"profileScopeId"`
	Status         string   `json:"status"`
	Capabilities   []string `json:"capabilities"`
	Label          string   `json:"label,omitempty"`
	CatalogOnly    bool     `json:"catalogOnly,omitempty"`
	Count          *int     `json:"count,omitempty"`
}
type NativeEntry struct {
	agent.NativeSession
	LabSessionID        string `json:"labSessionId"`
	BindingID           string `json:"bindingId,omitempty"`
	Managed             bool   `json:"managed"`
	DebugAvailable      bool   `json:"debugAvailable"`
	DebugReadiness      string `json:"debugReadiness,omitempty"`
	ObserverAvailable   bool   `json:"observerAvailable"`
	CatalogOnly         bool   `json:"catalogOnly,omitempty"`
	Source              string `json:"source,omitempty"`
	HandoffRequired     bool   `json:"handoffRequired,omitempty"`
	HandoffReady        bool   `json:"handoffReady,omitempty"`
	HandoffManagedScope string `json:"handoffManagedScope,omitempty"`
}
type NativePage struct {
	Sessions   []NativeEntry `json:"sessions"`
	NextCursor string        `json:"nextCursor,omitempty"`
	Total      *int          `json:"total,omitempty"`
}

func (h *Hub) EngineInfo() []EngineInfo {
	out := []EngineInfo{}
	for _, name := range []string{"codex", "opencode", "claude"} {
		x := EngineInfo{Engine: name, ProfileScopeID: profileRef(name), Status: "not_configured", Capabilities: []string{}}
		if a := h.adapters[name]; a != nil {
			if c, ok := a.(agent.Catalog); ok {
				x.Version = c.Version()
				x.Status = "configured"
				x.Capabilities = []string{"discover", "read", "attach", "stream", "send", "interrupt"}
			} else {
				x.Status = "unsupported"
			}
		}
		out = append(out, x)
	}
	return out
}
func same(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
func (h *Hub) Catalog(ctx context.Context, engine, scope, cursor string) (NativePage, error) {
	out := NativePage{Sessions: []NativeEntry{}}
	a := h.adapters[engine]
	c, ok := a.(agent.Catalog)
	if !ok || scope != profileRef(engine) {
		return out, agent.ErrUnavailable
	}
	labs, e := h.store.List(ctx)
	if e != nil {
		return out, e
	}
	cwds := []string{}
	for _, v := range labs {
		cwds = append(cwds, filepath.Join(h.workspaces, v.ID))
	}
	if len(cwds) > 100 {
		return out, agent.ErrUnsupported
	}
	p, e := c.Discover(ctx, cwds, cursor)
	if e != nil {
		return out, e
	}
	out.NextCursor = p.NextCursor
	seen := map[string]bool{}
	for _, n := range p.Sessions {
		if n.Engine != engine || n.ProfileRef != scope || n.ThreadID == "" || n.CLIVersion != c.Version() {
			continue
		}
		sid := ""
		for _, v := range labs {
			if same(n.Cwd, filepath.Join(h.workspaces, v.ID)) {
				sid = v.ID
				break
			}
		}
		if sid == "" || seen[n.ThreadID] {
			continue
		}
		b, e := h.store.FindNativeBinding(ctx, engine, scope, n.ThreadID)
		entry := NativeEntry{NativeSession: n, LabSessionID: sid}
		if e == nil && b.SessionID == sid && b.NativeBinding == n.NativeBinding {
			entry.BindingID = b.ID
			entry.Managed = true
			entry.DebugAvailable = true
			entry.ObserverAvailable = true
		} else if errors.Is(e, session.ErrNotFound) && engine != "claude" && (n.Status == "idle" || n.Status == "notLoaded" || n.Status == "not_loaded") {
			entry.DebugAvailable = true
		}
		out.Sessions = append(out.Sessions, entry)
		seen[n.ThreadID] = true
	}
	// Reserved or unavailable already-bound conversations are explicitly labelled; no invented native existence.
	if cursor == "" {
		bs, e := h.store.Bindings(ctx, engine)
		if e != nil {
			return out, e
		}
		for _, b := range bs {
			if seen[b.ThreadID] {
				continue
			}
			n, e := c.Inspect(ctx, b.ThreadID, b.Cwd)
			entry := NativeEntry{NativeSession: agent.NativeSession{NativeBinding: b.NativeBinding, Status: "offline"}, LabSessionID: b.SessionID, BindingID: b.ID, Managed: true}
			if e == nil && n.NativeBinding == b.NativeBinding {
				entry.NativeSession = n
				entry.DebugAvailable = true
				entry.ObserverAvailable = true
			}
			out.Sessions = append(out.Sessions, entry)
		}
	}
	return out, nil
}
func (h *Hub) ResolveNative(ctx context.Context, engine, scope, id, sid, mode string) (agent.Binding, error) {
	a := h.adapters[engine]
	c, ok := a.(agent.Catalog)
	if !ok || scope != profileRef(engine) {
		return agent.Binding{}, agent.ErrIdentity
	}
	b, e := h.store.FindNativeBinding(ctx, engine, scope, id)
	if e == nil {
		if sid != "" && sid != b.SessionID {
			return agent.Binding{}, agent.ErrIdentity
		}
		n, e := c.Inspect(ctx, id, b.Cwd)
		if e != nil || n.NativeBinding != b.NativeBinding {
			return agent.Binding{}, agent.ErrIdentity
		}
		return b, nil
	}
	if !errors.Is(e, session.ErrNotFound) || mode != "debug" || engine == "claude" || sid == "" {
		return agent.Binding{}, agent.ErrIdentity
	}
	if _, e = h.store.Snapshot(ctx, sid); e != nil {
		return agent.Binding{}, e
	}
	cwd := filepath.Join(h.workspaces, sid)
	n, e := c.Inspect(ctx, id, cwd)
	if e != nil || !n.Materialized || (n.Status != "idle" && n.Status != "notLoaded" && n.Status != "not_loaded") {
		return agent.Binding{}, agent.ErrIdentity
	}
	return h.Bind(ctx, sid, "attach", id, "", engine)
}

func (h *Hub) ObserveHistory(ctx context.Context, b agent.Binding, cursor string) (agent.HistoryPage, error) {
	a := h.adapters[b.Engine]
	c, ok := a.(agent.Catalog)
	if !ok {
		return agent.HistoryPage{}, agent.ErrUnsupported
	}
	return c.ObserveHistory(ctx, b.NativeBinding, cursor)
}

// CatalogExact returns only an explicitly allowed managed native binding.
// Non-owner callers never enumerate other native profiles or pagination cursors.
func (h *Hub) CatalogExact(ctx context.Context, engine, scope, id string) (NativeEntry, error) {
	a := h.adapters[engine]
	c, ok := a.(agent.Catalog)
	if !ok || scope != profileRef(engine) {
		return NativeEntry{}, agent.ErrUnavailable
	}
	b, e := h.store.FindNativeBinding(ctx, engine, scope, id)
	if e != nil {
		return NativeEntry{}, e
	}
	out := NativeEntry{NativeSession: agent.NativeSession{NativeBinding: b.NativeBinding, Status: "offline"}, LabSessionID: b.SessionID, BindingID: b.ID, Managed: true}
	n, e := c.Inspect(ctx, id, b.Cwd)
	if e == nil && n.NativeBinding == b.NativeBinding {
		out.NativeSession = n
		out.DebugAvailable = true
		out.ObserverAvailable = true
	}
	return out, nil
}
