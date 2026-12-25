package discovery

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixtureRoot(t *testing.T) string {
	t.Helper()
	d, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func spec(t *testing.T, root string, profiles ...Profile) *Service {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"profiles": profiles})
	p := filepath.Join(root, "config.json")
	if e := os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
	s, e := Load(p)
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func TestCatalogRealMetadataScopeAndPagination(t *testing.T) {
	ctx := context.Background()
	root := fixtureRoot(t)
	path := filepath.Join(root, "state_5.sqlite")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("CREATE TABLE threads(id TEXT PRIMARY KEY,title TEXT,cwd TEXT,updated_at_ms INTEGER,archived INTEGER,first_user_message TEXT,preview TEXT)"); e != nil {
		t.Fatal(e)
	}
	id := func(i int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012d", i) }
	for i := 1; i <= 115; i++ {
		if _, e = db.Exec("INSERT INTO threads VALUES(?,?,?,?,?,?,?)", id(i), fmt.Sprintf("Fixture %d", i), fmt.Sprintf("/private/project-%d", i%3), 1700000000000+i, i%2, "BODY_SENTINEL", "PREVIEW_SENTINEL"); e != nil {
			t.Fatal(e)
		}
	}
	db.Close()
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	s := spec(t, root, Profile{"existing-codex", "codex", "Codex existing", root})
	a, e := s.Catalog(ctx, "codex", "existing-codex", "", nil, true)
	if e != nil || a.Total == nil || *a.Total != 115 || len(a.Sessions) != 100 || a.NextCursor == "" || a.Sessions[0].ThreadID != id(115) {
		t.Fatalf("page1 invalid: %v", e)
	}
	b, e := s.Catalog(ctx, "codex", "existing-codex", a.NextCursor, nil, true)
	if e != nil || len(b.Sessions) != 15 || b.NextCursor != "" || b.Sessions[0].ThreadID != id(15) {
		t.Fatalf("page2 invalid: %v", e)
	}
	scoped, e := s.Catalog(ctx, "codex", "existing-codex", "", []string{id(3)}, false)
	if e != nil || scoped.Total == nil || *scoped.Total != 1 || len(scoped.Sessions) != 1 || scoped.Sessions[0].ThreadID != id(3) || scoped.NextCursor != "" {
		t.Fatalf("scope invalid: %v", e)
	}
	r := scoped.Sessions[0]
	if r.DebugAvailable || !r.ObserverAvailable || r.Managed || !r.CatalogOnly || r.Status != "external_archived" {
		t.Fatal("unsafe external flags")
	}
	data, _ := json.Marshal(a)
	if strings.Contains(string(data), "BODY_SENTINEL") || strings.Contains(string(data), "PREVIEW_SENTINEL") {
		t.Fatal("private text leaked")
	}
	if _, e = s.Catalog(ctx, "codex", "existing-codex", a.NextCursor, []string{id(3)}, false); e == nil {
		t.Fatal("scope cursor accepted")
	}
	after, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("DB changed")
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, e = os.Stat(path + suffix); !os.IsNotExist(e) {
			t.Fatal("sidecar created")
		}
	}
}
func TestExplicitRootsAndOpenCodeReadOnly(t *testing.T) {
	root := fixtureRoot(t)
	ctx := context.Background()
	db, e := sql.Open("sqlite", filepath.Join(root, "opencode.db"))
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec("CREATE TABLE session(id TEXT,title TEXT,directory TEXT,version TEXT,time_updated INTEGER,time_archived INTEGER); CREATE TABLE message(id TEXT,body TEXT); INSERT INTO session VALUES('ses_fixture_a','Title A','/workspace/a','2.0.29',1700000000000,0),('ses_fixture_b','Title B','/workspace/b','2.0.29',1700000001000,1); INSERT INTO message VALUES('a','BODY_SENTINEL')")
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	none, e := Load("")
	if e != nil || len(none.Engines()) != 0 {
		t.Fatal("default discovery unsafe")
	}
	s := spec(t, root, Profile{"existing-oc", "opencode", "Existing OpenCode", root})
	a, e := s.Catalog(ctx, "opencode", "existing-oc", "", nil, true)
	if e != nil || len(a.Sessions) != 2 || a.Sessions[0].ThreadID != "ses_fixture_b" {
		t.Fatalf("OpenCode catalog: %v", e)
	}
	scoped, e := s.Catalog(ctx, "opencode", "existing-oc", "", []string{"ses_fixture_a"}, false)
	if e != nil || len(scoped.Sessions) != 1 || scoped.Sessions[0].ThreadID != "ses_fixture_a" {
		t.Fatal("scope")
	}
}
func TestClaudeMetadataOnlyAndFallback(t *testing.T) {
	root := fixtureRoot(t)
	p := filepath.Join(root, "projects", "fixture")
	if e := os.MkdirAll(p, 0700); e != nil {
		t.Fatal(e)
	}
	a, b := "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002"
	for _, id := range []string{a, b} {
		if e := os.WriteFile(filepath.Join(p, id+".jsonl"), []byte("PRIVATE_TRANSCRIPT_SENTINEL"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	idx := fmt.Sprintf(`{"entries":[{"sessionId":%q,"title":"Fixture title","projectPath":"/fixture","firstPrompt":"PRIVATE_PROMPT_SENTINEL","summary":"PRIVATE_SUMMARY_SENTINEL","modified":"2026-01-01T00:00:00Z"}]}`, a)
	if e := os.WriteFile(filepath.Join(p, "sessions-index.json"), []byte(idx), 0600); e != nil {
		t.Fatal(e)
	}
	s := spec(t, root, Profile{"existing-claude", "claude", "Existing Claude", root})
	page, e := s.Catalog(context.Background(), "claude", "existing-claude", "", nil, true)
	if e != nil || len(page.Sessions) != 2 {
		t.Fatalf("Claude metadata: %v", e)
	}
	data, _ := json.Marshal(page)
	if strings.Contains(string(data), "PRIVATE_") {
		t.Fatal("private body disclosed")
	}
	scoped, e := s.Catalog(context.Background(), "claude", "existing-claude", "", []string{b}, false)
	if e != nil || len(scoped.Sessions) != 1 || scoped.Sessions[0].ThreadID != b || scoped.Sessions[0].Source != "claude_uuid_filename" {
		t.Fatal("fallback scope invalid")
	}
}
