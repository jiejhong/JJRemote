package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexPaginatedNativeHistoryWithoutRollouts(t *testing.T) {
	ctx := context.Background()
	root := fixtureRoot(t)
	a, b := "10000000-0000-4000-8000-000000000001", "10000000-0000-4000-8000-000000000002"
	state, e := sql.Open("sqlite", filepath.Join(root, "state_5.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = state.Exec("CREATE TABLE threads(id TEXT PRIMARY KEY,title TEXT,updated_at_ms INTEGER,rollout_path TEXT)"); e != nil {
		t.Fatal(e)
	}
	if _, e = state.Exec("INSERT INTO threads VALUES(?,?,?,?),(?,?,?,?)", a, "A", 10, filepath.Join(root, "sessions", "missing-a.jsonl"), b, "B", 9, filepath.Join(root, "sessions", "missing-b.jsonl")); e != nil {
		t.Fatal(e)
	}
	state.Close()
	history := filepath.Join(root, "thread_history_1.sqlite")
	db, e := sql.Open("sqlite", history)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec("CREATE TABLE thread_items(thread_id TEXT NOT NULL,turn_id TEXT NOT NULL,item_id TEXT NOT NULL,rollout_ordinal INTEGER NOT NULL,updated_at_ordinal INTEGER NOT NULL,item_type TEXT NOT NULL,item_json TEXT NOT NULL,PRIMARY KEY(thread_id,turn_id,item_id))")
	if e != nil {
		t.Fatal(e)
	}
	ins := func(id, item, kind string, ord int, raw string) {
		t.Helper()
		if _, e := db.Exec("INSERT INTO thread_items VALUES(?,?,?,?,?,?,?)", id, "turn1", item, ord, ord, kind, raw); e != nil {
			t.Fatal(e)
		}
	}
	ins(a, "msg1", "userMessage", 1, `{"type":"userMessage","id":"msg1","content":[{"type":"text","text":"fixture hello"},{"type":"image","url":"PRIVATE_IMAGE_SENTINEL"}]}`)
	ins(a, "tool1", "commandExecution", 2, `{"type":"commandExecution","id":"tool1","text":"PRIVATE_TOOL_SENTINEL"}`)
	ins(a, "msg2", "agentMessage", 3, `{"type":"agentMessage","id":"msg2","text":"fixture answer","memoryCitation":"PRIVATE_MEMORY_SENTINEL"}`)
	ins(b, "msg1", "userMessage", 1, `{"type":"userMessage","id":"msg1","content":[{"type":"text","text":"FOREIGN_SENTINEL"}]}`)
	db.Close()
	p := Profile{"existing-codex", "codex", "fixture", root}
	s := spec(t, root, p)
	pg, e := s.Catalog(ctx, "codex", p.ID, "", nil, true)
	if e != nil || len(pg.Sessions) != 2 || !pg.Sessions[0].ObserverAvailable || !pg.Sessions[1].ObserverAvailable {
		t.Fatalf("catalog projection unavailable: %v", e)
	}
	if _, e = s.Exact(ctx, "codex", p.ID, a); e != nil {
		t.Fatal(e)
	}
	page, e := s.History(ctx, "codex", p.ID, a, "")
	if e != nil || len(page.Items) != 2 || page.Items[0].Text != "fixture hello" || page.Items[1].Text != "fixture answer" {
		t.Fatalf("projection conversation: %v", e)
	}
	if v, _ := json.Marshal(page); strings.Contains(string(v), "SENTINEL") {
		t.Fatal("private or foreign value leaked")
	}
	if _, e = s.History(ctx, "codex", p.ID, b, page.NextCursor); e == nil {
		t.Fatal("cross-thread cursor accepted")
	}
	db, e = sql.Open("sqlite", history)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("UPDATE thread_items SET updated_at_ordinal=4,item_json=? WHERE thread_id=? AND item_id='msg2'", `{"type":"agentMessage","id":"msg2","text":"fixture updated"}`, a); e != nil {
		t.Fatal(e)
	}
	db.Close()
	next, e := s.History(ctx, "codex", p.ID, a, page.NextCursor)
	if e != nil || len(next.Items) != 1 || next.Items[0].Text != "fixture updated" || next.Items[0].ID != page.Items[1].ID {
		t.Fatalf("revision not stable: %v", e)
	}
}
