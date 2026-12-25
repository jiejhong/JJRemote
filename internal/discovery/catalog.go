// Package discovery catalogs explicitly opted-in existing native profile
// metadata without starting an Agent, opening transcripts or changing its files.
package discovery

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/agenthub"
	_ "modernc.org/sqlite"
)

const maxRows = 1000
const pageSize = 100
const maxIndex = 8 << 20

var ErrConfig = errors.New("existing profile discovery config invalid")
var scopeRE = regexp.MustCompile(`^existing-[a-zA-Z0-9_-]{1,64}$`)
var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var ocRE = regexp.MustCompile(`^ses_[A-Za-z0-9_-]{1,120}$`)
var stateDBRE = regexp.MustCompile(`^state_([0-9]{1,4})\.sqlite$`)

type Profile struct {
	ID     string `json:"id"`
	Engine string `json:"engine"`
	Label  string `json:"label"`
	Path   string `json:"path"`
}
type Service struct{ profiles map[string]Profile }

func same(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
func Load(config string) (*Service, error) {
	s := &Service{profiles: map[string]Profile{}}
	if config == "" {
		return s, nil
	}
	if !filepath.IsAbs(config) {
		return nil, ErrConfig
	}
	info, e := os.Lstat(config)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 32<<10 || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil, ErrConfig
	}
	f, e := os.Open(config)
	if e != nil {
		return nil, ErrConfig
	}
	defer f.Close()
	cur, e := f.Stat()
	if e != nil || !os.SameFile(info, cur) {
		return nil, ErrConfig
	}
	b, e := io.ReadAll(io.LimitReader(f, 32769))
	if e != nil || len(b) > 32768 {
		return nil, ErrConfig
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var c struct {
		Profiles []Profile `json:"profiles"`
	}
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || len(c.Profiles) > 16 {
		return nil, ErrConfig
	}
	for _, p := range c.Profiles {
		if !scopeRE.MatchString(p.ID) || !utf8.ValidString(p.Label) || strings.TrimSpace(p.Label) == "" || len(p.Label) > 100 || !filepath.IsAbs(p.Path) || filepath.Clean(p.Path) != p.Path || (p.Engine != "codex" && p.Engine != "opencode" && p.Engine != "claude") {
			return nil, ErrConfig
		}
		if _, ok := s.profiles[p.ID]; ok {
			return nil, ErrConfig
		}
		// Explicit root only. Never follow a profile symlink.
		canonical, e := filepath.EvalSymlinks(p.Path)
		if e != nil || !same(canonical, p.Path) {
			return nil, ErrConfig
		}
		info, e := os.Lstat(p.Path)
		if e != nil || !info.IsDir() {
			return nil, ErrConfig
		}
		for _, old := range s.profiles {
			if same(old.Path, p.Path) {
				return nil, ErrConfig
			}
		}
		s.profiles[p.ID] = p
	}
	return s, nil
}
func (s *Service) Has(engine, scope string) bool {
	if s == nil {
		return false
	}
	p, ok := s.profiles[scope]
	return ok && p.Engine == engine
}
func (s *Service) Engines() []agenthub.EngineInfo {
	out := []agenthub.EngineInfo{}
	if s == nil {
		return out
	}
	for _, p := range s.profiles {
		out = append(out, agenthub.EngineInfo{Engine: p.Engine, ProfileScopeID: p.ID, Status: "configured", Label: p.Label, CatalogOnly: true, Capabilities: []string{"discover", "metadata", "observe_history"}})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProfileScopeID < out[j].ProfileScopeID })
	return out
}
func validNative(engine, id string) bool {
	if engine == "opencode" {
		return ocRE.MatchString(id)
	}
	return uuidRE.MatchString(id)
}
func safeMetadata(s string, limit int) string {
	s = strings.ToValidUTF8(s, "")
	out := []rune{}
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		out = append(out, r)
		if len(out) >= limit {
			break
		}
	}
	return strings.TrimSpace(string(out))
}

type record struct {
	id, title, cwd, version, source string
	updated                         int64
	archived                        bool
	rolloutPath                     string
	localHistory                    bool
}

func (r record) entry(p Profile) agenthub.NativeEntry {
	status := "external_unknown"
	if r.archived {
		status = "external_archived"
	}
	title := safeMetadata(r.title, 160)
	if title == "" {
		title = r.id
		if len(title) > 8 {
			title = title[:8]
		}
	}
	return agenthub.NativeEntry{NativeSession: agent.NativeSession{NativeBinding: agent.NativeBinding{Engine: p.Engine, ProfileRef: p.ID, ThreadID: r.id, Cwd: safeMetadata(r.cwd, 1024), CLIVersion: safeMetadata(r.version, 64)}, Title: title, UpdatedAt: r.updated, Status: status, Materialized: true}, CatalogOnly: true, Source: r.source, ObserverAvailable: p.Engine != "codex" || r.localHistory}
}
func permit(allowed map[string]bool, id string) bool { return allowed == nil || allowed[id] }
func (s *Service) Catalog(ctx context.Context, engine, scope, cursor string, allowedIDs []string, owner bool) (agenthub.NativePage, error) {
	result := agenthub.NativePage{Sessions: []agenthub.NativeEntry{}}
	p, ok := s.profiles[scope]
	if !ok || p.Engine != engine {
		return result, agent.ErrIdentity
	}
	var allowed map[string]bool
	offset := 0
	if !owner {
		if cursor != "" {
			return result, ErrConfig
		}
		allowed = map[string]bool{}
		for _, id := range allowedIDs {
			if validNative(engine, id) {
				allowed[id] = true
			}
		}
		if len(allowed) == 0 {
			return result, nil
		}
	} else if cursor != "" {
		n, e := strconv.Atoi(cursor)
		if e != nil || n < 0 || n > maxRows {
			return result, ErrConfig
		}
		offset = n
	}
	// Recheck opted-in root. If path was removed/redirected, fail closed.
	real, e := filepath.EvalSymlinks(p.Path)
	if e != nil || !same(real, p.Path) {
		return result, agent.ErrIdentity
	}
	info, e := os.Lstat(p.Path)
	if e != nil || !info.IsDir() {
		return result, agent.ErrIdentity
	}
	var rows []record
	switch engine {
	case "codex":
		rows, e = codex(ctx, p, allowed)
	case "opencode":
		rows, e = opencode(ctx, p, allowed)
	case "claude":
		rows, e = claude(p, allowed)
	}
	if e != nil {
		return result, e
	}
	filtered := []record{}
	seen := map[string]bool{}
	for _, r := range rows {
		if validNative(engine, r.id) && permit(allowed, r.id) && !seen[r.id] {
			seen[r.id] = true
			filtered = append(filtered, r)
		}
	}
	rows = filtered
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].updated == rows[j].updated {
			return rows[i].id < rows[j].id
		}
		return rows[i].updated > rows[j].updated
	})
	if len(rows) > maxRows {
		rows = rows[:maxRows]
	}
	total := len(rows)
	result.Total = &total
	if offset > len(rows) {
		return result, nil
	}
	end := len(rows)
	if owner && end-offset > pageSize {
		end = offset + pageSize
		result.NextCursor = strconv.Itoa(end)
	}
	for _, r := range rows[offset:end] {
		if validNative(engine, r.id) && permit(allowed, r.id) {
			result.Sessions = append(result.Sessions, r.entry(p))
		}
	}
	return result, nil
}
func regular(path string) bool {
	i, e := os.Lstat(path)
	if e != nil || !i.Mode().IsRegular() {
		return false
	}
	real, e := filepath.EvalSymlinks(path)
	return e == nil && same(real, path)
}
func sqliteRO(ctx context.Context, path string) (*sql.DB, error) {
	if !regular(path) {
		return nil, agent.ErrUnavailable
	}
	// immutable prevents writes/SHM creation and reads a checkpoint snapshot.
	// Newer WAL-only rows may not yet be discoverable; never claim liveness.
	p := filepath.ToSlash(path)
	if runtime.GOOS == "windows" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro&immutable=1"}
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return nil, agent.ErrUnavailable
	}
	db.SetMaxOpenConns(1)
	if _, e = db.ExecContext(ctx, "PRAGMA query_only=ON"); e != nil {
		db.Close()
		return nil, agent.ErrUnavailable
	}
	return db, nil
}
func columns(ctx context.Context, db *sql.DB, table string) (map[string]bool, error) {
	// table is always a compiled-in constant; no client-supplied SQL names.
	rows, e := db.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if e != nil {
		return nil, agent.ErrUnavailable
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var i, notnull, pk int
		var name, typ string
		var def any
		if e = rows.Scan(&i, &name, &typ, &notnull, &def, &pk); e != nil {
			return nil, agent.ErrUnsupported
		}
		out[name] = true
	}
	return out, rows.Err()
}
func col(c map[string]bool, name, defaultValue string) string {
	if c[name] {
		return "COALESCE(" + name + "," + defaultValue + ")"
	}
	return defaultValue
}
func readRows(ctx context.Context, db *sql.DB, table, query, updated, source string, allowed map[string]bool) ([]record, error) {
	args := []any{}
	if allowed != nil {
		keys := []string{}
		for id := range allowed {
			keys = append(keys, id)
		}
		sort.Strings(keys)
		if len(keys) == 0 {
			return nil, nil
		}
		marks := []string{}
		for _, id := range keys {
			marks = append(marks, "?")
			args = append(args, id)
		}
		query += " WHERE id IN (" + strings.Join(marks, ",") + ")"
	}
	if updated == "0" {
		updated = "id"
	}
	query += " ORDER BY " + updated + " DESC, id ASC LIMIT " + strconv.Itoa(maxRows)
	rows, e := db.QueryContext(ctx, query, args...)
	if e != nil {
		return nil, agent.ErrUnsupported
	}
	defer rows.Close()
	out := []record{}
	for rows.Next() {
		var r record
		var archived int64
		if source == "codex_state_checkpoint" {
			e = rows.Scan(&r.id, &r.title, &r.cwd, &r.version, &r.updated, &archived, &r.rolloutPath)
		} else {
			e = rows.Scan(&r.id, &r.title, &r.cwd, &r.version, &r.updated, &archived)
		}
		if e != nil {
			return nil, agent.ErrUnsupported
		}
		r.archived = archived != 0
		r.source = source
		out = append(out, r)
	}
	if rows.Err() != nil {
		return nil, agent.ErrUnavailable
	}
	return out, nil
}

func readMetadata(path string, limit int64) ([]byte, error) {
	if !regular(path) {
		return nil, agent.ErrUnavailable
	}
	info, e := os.Lstat(path)
	if e != nil {
		return nil, agent.ErrUnavailable
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, agent.ErrUnavailable
	}
	defer f.Close()
	cur, e := f.Stat()
	if e != nil || !os.SameFile(info, cur) || cur.Size() > limit {
		return nil, agent.ErrUnavailable
	}
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(b)) > limit {
		return nil, agent.ErrUnavailable
	}
	return b, nil
}
func timeMS(s string) int64 {
	t, e := time.Parse(time.RFC3339Nano, s)
	if e != nil {
		return 0
	}
	return t.UnixMilli()
}
func codex(ctx context.Context, p Profile, allowed map[string]bool) ([]record, error) {
	by := map[string]record{}
	loaded := false
	entries, e := os.ReadDir(p.Path)
	if e != nil {
		return nil, agent.ErrUnavailable
	}
	latest := -1
	dbPath := ""
	for _, ent := range entries {
		m := stateDBRE.FindStringSubmatch(ent.Name())
		if len(m) != 2 {
			continue
		}
		n, e := strconv.Atoi(m[1])
		if e != nil || n <= latest {
			continue
		}
		file := filepath.Join(p.Path, ent.Name())
		if regular(file) {
			latest = n
			dbPath = file
		}
	}
	if dbPath != "" {
		db, e := sqliteRO(ctx, dbPath)
		if e == nil {
			c, e := columns(ctx, db, "threads")
			if e == nil && c["id"] {
				title := col(c, "title", "''")
				if c["name"] {
					title = "COALESCE(NULLIF(" + title + ",''),name,'')"
				}
				updated := "0"
				if c["updated_at"] {
					updated = "COALESCE(updated_at*1000,0)"
				}
				if c["updated_at_ms"] {
					updated = "COALESCE(updated_at_ms," + updated + ")"
				}
				query := "SELECT id," + title + "," + col(c, "cwd", "''") + "," + col(c, "cli_version", "''") + "," + updated + "," + col(c, "archived", "0") + "," + col(c, "rollout_path", "''") + " FROM threads"
				rows, e := readRows(ctx, db, "threads", query, updated, "codex_state_checkpoint", allowed)
				if e == nil {
					loaded = true
					for _, r := range rows {
						if validNative("codex", r.id) {
							r.localHistory = allowedCodexRollout(p, r.rolloutPath, r.id, true)
							by[r.id] = r
						}
					}
				}
			}
			db.Close()
		}
	}
	if raw, e := readMetadata(filepath.Join(p.Path, "session_index.jsonl"), maxIndex); e == nil {
		loaded = true
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		scanner.Buffer(make([]byte, 4096), 256<<10)
		for scanner.Scan() {
			var x struct {
				ID      string `json:"id"`
				Title   string `json:"thread_name"`
				Updated string `json:"updated_at"`
			}
			if json.Unmarshal(scanner.Bytes(), &x) != nil || !validNative("codex", x.ID) || !permit(allowed, x.ID) {
				continue
			}
			ms := timeMS(x.Updated)
			r, ok := by[x.ID]
			if !ok {
				by[x.ID] = record{id: x.ID, title: x.Title, updated: ms, source: "codex_session_index"}
			}
			if ok && ms >= r.updated {
				if x.Title != "" {
					r.title = x.Title
				}
				r.updated = ms
				r.source = "codex_state_and_index"
				by[x.ID] = r
			}
		}
	}
	// Native rollout filenames supply exact IDs when a live SQLite checkpoint
	// or index has not materialized them yet. No transcript is opened.
	scanned := 0
	for _, dir := range []string{"sessions", "archived_sessions"} {
		root := filepath.Join(p.Path, dir)
		canonical, e := filepath.EvalSymlinks(root)
		if e != nil || !same(canonical, root) {
			continue
		}
		st, e := os.Lstat(root)
		if e != nil || !st.IsDir() {
			continue
		}
		loaded = true
		_ = filepath.WalkDir(root, func(path string, ent os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			scanned++
			if scanned > 100000 {
				return agent.ErrUnsupported
			}
			if ent.IsDir() || ent.Type()&os.ModeSymlink != 0 {
				return nil
			}
			name := ent.Name()
			if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") || len(name) < 36+6 {
				return nil
			}
			ids := rolloutNameIDs(name)
			if len(ids) != 1 {
				return nil
			}
			id := ids[0]
			if !validNative("codex", id) || !permit(allowed, id) || !allowedCodexRollout(p, path, id, false) {
				return nil
			}
			if old, ok := by[id]; ok {
				old.localHistory = true
				by[id] = old
				return nil
			}
			if info, e := ent.Info(); e == nil && info.Mode().IsRegular() {
				by[id] = record{id: id, updated: info.ModTime().UnixMilli(), archived: dir == "archived_sessions", source: "codex_rollout_filename", localHistory: true}
			}
			return nil
		})
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !loaded {
		return nil, agent.ErrUnavailable
	}
	// New native paginated history may remain available after rollout files are removed.
	// Check only the IDs already present in this authorized catalog, without reading messages.
	if db, err := openCodexProjection(ctx, p); err == nil {
		for id, r := range by {
			if codexProjectionHas(ctx, db, id) {
				r.localHistory = true
				by[id] = r
			}
		}
		db.Close()
	}
	out := []record{}
	for _, r := range by {
		out = append(out, r)
	}
	return out, nil
}
func opencode(ctx context.Context, p Profile, allowed map[string]bool) ([]record, error) {
	db, e := sqliteRO(ctx, filepath.Join(p.Path, "opencode.db"))
	if e != nil {
		return nil, e
	}
	defer db.Close()

	// 2.0.29 uses session_v2; releases such as v1.2.0 use session.
	// A migrated profile may contain both; favor the current schema on
	// duplicate ID while never reading message/part bodies for the directory.
	var rows []record
	found := false
	for _, table := range []string{"session_v2", "session"} {
		c, e := columns(ctx, db, table)
		if e != nil {
			return nil, agent.ErrUnavailable
		}
		if !c["id"] {
			continue
		}
		found = true
		updated := col(c, "time_updated", "0")
		archived := "0"
		if c["time_archived"] {
			archived = "CASE WHEN COALESCE(time_archived,0)>0 THEN 1 ELSE 0 END"
		}
		query := "SELECT id," + col(c, "title", "''") + "," + col(c, "directory", "''") + "," + col(c, "version", "''") + "," + updated + "," + archived + " FROM " + table
		part, e := readRows(ctx, db, table, query, updated, "opencode_"+table+"_checkpoint", allowed)
		if e != nil {
			return nil, e
		}
		rows = append(rows, part...)
	}
	if !found {
		return nil, agent.ErrUnsupported
	}
	return rows, nil
}
func boundedDirs(path string, n int) ([]os.DirEntry, error) {
	real, e := filepath.EvalSymlinks(path)
	if e != nil || !same(real, path) {
		return nil, agent.ErrUnavailable
	}
	i, e := os.Lstat(path)
	if e != nil || !i.IsDir() {
		return nil, agent.ErrUnavailable
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, agent.ErrUnavailable
	}
	defer f.Close()
	a, e := f.ReadDir(n)
	if e != nil && !errors.Is(e, io.EOF) {
		return nil, agent.ErrUnavailable
	}
	return a, nil
}
func claude(p Profile, allowed map[string]bool) ([]record, error) {
	projects := filepath.Join(p.Path, "projects")
	dirs, e := boundedDirs(projects, 256)
	if e != nil {
		return nil, e
	}
	by := map[string]record{}
	for _, dir := range dirs {
		if !dir.IsDir() || dir.Type()&os.ModeSymlink != 0 {
			continue
		}
		work := filepath.Join(projects, dir.Name())
		if raw, e := readMetadata(filepath.Join(work, "sessions-index.json"), maxIndex); e == nil {
			var c struct {
				Entries []struct {
					ID       string `json:"sessionId"`
					Title    string `json:"title"`
					Cwd      string `json:"projectPath"`
					Modified string `json:"modified"`
					Created  string `json:"created"`
					Archived bool   `json:"archived"`
				} `json:"entries"`
			}
			if json.Unmarshal(raw, &c) == nil {
				for _, x := range c.Entries {
					if !validNative("claude", x.ID) || !permit(allowed, x.ID) {
						continue
					}
					title := x.Title
					ms := timeMS(x.Modified)
					if ms == 0 {
						ms = timeMS(x.Created)
					}
					r := record{id: x.ID, title: title, cwd: x.Cwd, updated: ms, archived: x.Archived, source: "claude_sessions_index"}
					if old, ok := by[x.ID]; !ok || r.updated > old.updated {
						by[x.ID] = r
					}
				}
			}
		}
		// Some versions do not maintain an index. UUID filenames and stat metadata
		// are safe discovery; never open the conversation JSONL contents.
		files, e := boundedDirs(work, 2048)
		if e != nil {
			continue
		}
		for _, f := range files {
			if f.Type()&os.ModeSymlink != 0 || f.IsDir() || !strings.HasSuffix(f.Name(), ".jsonl") {
				continue
			}
			id := strings.TrimSuffix(f.Name(), ".jsonl")
			if !validNative("claude", id) || !permit(allowed, id) {
				continue
			}
			if _, ok := by[id]; ok {
				continue
			}
			info, e := f.Info()
			if e != nil || !info.Mode().IsRegular() {
				continue
			}
			by[id] = record{id: id, updated: info.ModTime().UnixMilli(), source: "claude_uuid_filename"}
		}
		if len(by) > maxRows*2 {
			break
		}
	}
	out := []record{}
	for _, r := range by {
		out = append(out, r)
	}
	return out, nil
}
