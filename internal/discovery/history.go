package discovery

import (
	"context"
	"github.com/jiejhong/JJRemote/internal/agent"
	"os"
	"path/filepath"
	"strings"
)

// Exact verifies one native ID in the explicitly granted external profile.
// No messages or native processes are accessed during this check.
func (s *Service) Exact(ctx context.Context, engine, scope, id string) (agent.NativeBinding, error) {
	if s == nil || !validNative(engine, id) || !s.Has(engine, scope) {
		return agent.NativeBinding{}, agent.ErrIdentity
	}
	p := s.profiles[scope]
	root, e := filepath.EvalSymlinks(p.Path)
	if e != nil || !same(root, p.Path) {
		return agent.NativeBinding{}, agent.ErrIdentity
	}
	page, e := s.Catalog(ctx, engine, scope, "", []string{id}, false)
	if e == nil && len(page.Sessions) == 1 && page.Sessions[0].ThreadID == id {
		if engine == "codex" {
			if !page.Sessions[0].ObserverAvailable {
				return agent.NativeBinding{}, agent.ErrUnavailable
			}
			if !hasCodexProjection(ctx, p, id) {
				if _, err := codexRollout(ctx, p, id); err != nil {
					return agent.NativeBinding{}, err
				}
			}
		}
		return page.Sessions[0].NativeBinding, nil
	}
	if engine == "codex" {
		// A live checkpoint can omit newly created native threads. The precise
		// selected UUID filename under the same profile is a metadata fallback.
		if _, e := codexRollout(ctx, p, id); e == nil {
			return agent.NativeBinding{Engine: engine, ThreadID: id, ProfileRef: scope}, nil
		}
	}
	if e != nil {
		return agent.NativeBinding{}, e
	}
	return agent.NativeBinding{}, agent.ErrIdentity
}

// History is called only by an explicitly selected, authenticated external
// observer connection. Never launches a CLI or grants an external writer.
func (s *Service) History(ctx context.Context, engine, scope, id, cursor string) (agent.HistoryPage, error) {
	if s == nil || !validNative(engine, id) || !s.Has(engine, scope) {
		return agent.HistoryPage{}, agent.ErrIdentity
	}
	p := s.profiles[scope]
	root, e := filepath.EvalSymlinks(p.Path)
	if e != nil || !same(root, p.Path) {
		return agent.HistoryPage{}, agent.ErrIdentity
	}
	info, e := os.Lstat(p.Path)
	if e != nil || !info.IsDir() {
		return agent.HistoryPage{}, agent.ErrIdentity
	}
	switch engine {
	case "codex":
		if strings.HasPrefix(cursor, codexDBCursorPrefix) || strings.HasPrefix(cursor, codexDBOlderPrefix) || ((cursor == "" || cursor == "recent") && hasCodexProjection(ctx, p, id)) {
			return codexProjectionHistory(ctx, p, id, cursor)
		}
		if cursor == "recent" {
			cursor = ""
		}
		return codexHistory(ctx, p, id, cursor)
	case "claude":
		if cursor == "recent" {
			cursor = ""
		}
		return claudeHistory(ctx, p, id, cursor)
	case "opencode":
		return openCodeHistory(ctx, p, id, cursor)
	}
	return agent.HistoryPage{}, agent.ErrUnsupported
}

// ProfilePath returns the opted-in canonical directory only to the local host
// authority; it is never a public API field or client-provided lookup path.
func (s *Service) ProfilePath(engine, scope string) (string, bool) {
	if !s.Has(engine, scope) {
		return "", false
	}
	return s.profiles[scope].Path, true
}
