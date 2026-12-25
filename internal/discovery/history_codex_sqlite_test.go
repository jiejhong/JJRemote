package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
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

func TestCodexRecentWindowOlderAndForward(t *testing.T) {
	ctx := context.Background()
	root := fixtureRoot(t)
	a, b := "10000000-0000-4000-8000-000000000001", "10000000-0000-4000-8000-000000000002"
	p := Profile{"existing-codex", "codex", "fixture", root}
	db, e := sql.Open("sqlite", filepath.Join(root, "thread_history_1.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("CREATE TABLE thread_items(thread_id TEXT,turn_id TEXT,item_id TEXT,rollout_ordinal INTEGER,updated_at_ordinal INTEGER,item_type TEXT,item_json TEXT)"); e != nil {
		t.Fatal(e)
	}
	for i := 1; i <= 130; i++ {
		id := fmt.Sprintf("msg-%03d", i)
		raw, _ := json.Marshal(map[string]any{"type": "agentMessage", "id": id, "text": fmt.Sprintf("fixture %d", i)})
		if _, e = db.Exec("INSERT INTO thread_items VALUES(?,?,?,?,?,?,?)", a, "turn", id, i, i, "agentMessage", string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = db.Exec("INSERT INTO thread_items VALUES(?,?,?,?,?,?,?)", b, "turn", "msg-x", 999, 999, "agentMessage", `{"type":"agentMessage","id":"msg-x","text":"FOREIGN_SENTINEL"}`); e != nil {
		t.Fatal(e)
	}
	latest, e := codexProjectionHistory(ctx, p, a, "recent")
	if e != nil || len(latest.Items) != 100 || latest.Items[0].Text != "fixture 31" || latest.Items[99].Text != "fixture 130" || latest.OlderCursor == "" || latest.NextCursor == "" {
		t.Fatalf("recent window: %v len=%d", e, len(latest.Items))
	}
	older, e := codexProjectionHistory(ctx, p, a, latest.OlderCursor)
	if e != nil || len(older.Items) != 30 || older.Items[0].Text != "fixture 1" || older.Items[29].Text != "fixture 30" || older.OlderCursor != "" || older.NextCursor != "" {
		t.Fatalf("older window: %v len=%d", e, len(older.Items))
	}
	if _, e = codexProjectionHistory(ctx, p, b, latest.OlderCursor); e == nil {
		t.Fatal("foreign older cursor accepted")
	}
	if _, e = db.Exec("INSERT INTO thread_items VALUES(?,?,?,?,?,?,?)", a, "turn", "msg-new", 131, 131, "agentMessage", `{"type":"agentMessage","id":"msg-new","text":"fixture new"}`); e != nil {
		t.Fatal(e)
	}
	forward, e := codexProjectionHistory(ctx, p, a, latest.NextCursor)
	if e != nil || len(forward.Items) != 1 || forward.Items[0].Text != "fixture new" {
		t.Fatalf("forward: %v len=%d", e, len(forward.Items))
	}
}
