package claude

import (
	"context"
	"github.com/jiejhong/JJRemote/internal/agent"
	"os"
	"path/filepath"
	"sort"
	"strconv"
)

func (a *Adapter) Version() string { return Version }
func (a *Adapter) Inspect(_ context.Context, id, cwd string) (agent.NativeSession, error) {
	b := a.binding(id, cwd)
	if e := a.validate(b); e != nil {
		return agent.NativeSession{}, e
	}
	items, e := a.items(b)
	if e != nil {
		return agent.NativeSession{}, e
	}
	a.mu.Lock()
	busy := a.active[id] != nil
	a.mu.Unlock()
	status := "idle"
	if busy {
		status = "active"
	}
	return agent.NativeSession{NativeBinding: b, Status: status, Materialized: len(items) > 0}, nil
}
func (a *Adapter) Discover(ctx context.Context, cwds []string, cursor string) (agent.CatalogPage, error) {
	out := agent.CatalogPage{Sessions: []agent.NativeSession{}}
	if len(cwds) == 0 {
		return out, nil
	}
	dirs, e := os.ReadDir(a.profile)
	if e != nil {
		return out, e
	}
	rows := []agent.NativeSession{}
	for _, d := range dirs {
		if !d.IsDir() || !uuidRE.MatchString(d.Name()) {
			continue
		}
		var m meta
		p := filepath.Join(a.base(d.Name()), "binding.json")
		if e = read(p, &m); e != nil {
			continue
		}
		for _, cwd := range cwds {
			if samePath(m.Cwd, cwd) {
				s, e := a.Inspect(ctx, d.Name(), cwd)
				if e == nil && s.Materialized {
					if f, e := os.Stat(p); e == nil {
						s.UpdatedAt = f.ModTime().Unix()
					}
					rows = append(rows, s)
				}
				break
			}
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].UpdatedAt == rows[j].UpdatedAt {
			return rows[i].ThreadID < rows[j].ThreadID
		}
		return rows[i].UpdatedAt > rows[j].UpdatedAt
	})
	start := 0
	if cursor != "" {
		start, e = strconv.Atoi(cursor)
		if e != nil || start < 0 || start > len(rows) {
			return out, agent.ErrIdentity
		}
	}
	end := start + 50
	if end > len(rows) {
		end = len(rows)
	}
	out.Sessions = rows[start:end]
	if end < len(rows) {
		out.NextCursor = strconv.Itoa(end)
	}
	return out, nil
}

func (a *Adapter) ObserveHistory(ctx context.Context, b agent.NativeBinding, cursor string) (agent.HistoryPage, error) {
	return a.History(ctx, b, cursor, "")
}
