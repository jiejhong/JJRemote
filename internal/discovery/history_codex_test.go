package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexExactHistoryCursorAndPrivacy(t *testing.T) {
	root := fixtureRoot(t)
	sessions := filepath.Join(root, "sessions")
	if e := os.Mkdir(sessions, 0700); e != nil {
		t.Fatal(e)
	}
	a, b := "10000000-0000-4000-8000-000000000001", "10000000-0000-4000-8000-000000000002"
	path := func(id string) string { return filepath.Join(sessions, "rollout-fixture-"+id+".jsonl") }
	frame := func(typ string, p any) string {
		b, _ := json.Marshal(map[string]any{"type": typ, "payload": p})
		return string(b) + "\n"
	}
	header := func(id string) string { return frame("session_meta", map[string]any{"id": id}) }
	item := func(id, kind, text string) string {
		return frame("event_msg", map[string]any{"type": "item_completed", "thread_id": id, "turn_id": "turn1", "item": map[string]any{"id": "msg-" + kind, "type": kind, "content": []map[string]any{{"type": "text", "text": text}}}})
	}
	first := header(a) + item(a, "UserMessage", "hello") + frame("response_item", map[string]any{"type": "message", "role": "developer", "content": []map[string]string{{"text": "INTERNAL_SENTINEL"}}}) + item(a, "AgentMessage", "reply")
	if e := os.WriteFile(path(a), []byte(first), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path(b), []byte(header(b)+item(b, "UserMessage", "FOREIGN_SENTINEL")), 0600); e != nil {
		t.Fatal(e)
	}
	p := Profile{"existing-codex", "codex", "fixture", root}
	ctx := context.Background()
	page, e := codexHistory(ctx, p, a, "")
	if e != nil || len(page.Items) != 2 || page.Items[0].Text != "hello" || page.Items[1].Text != "reply" || page.Items[0].TurnID != "turn1" {
		t.Fatalf("history: %v", e)
	}
	if wire, _ := json.Marshal(page); strings.Contains(string(wire), "SENTINEL") {
		t.Fatal("internal or foreign leaked")
	}
	if _, e = codexHistory(ctx, p, b, page.NextCursor); e == nil {
		t.Fatal("foreign cursor accepted")
	}
	f, e := os.OpenFile(path(a), os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	later := frame("event_msg", map[string]any{"type": "agent_message", "message": "later"})
	if _, e = f.WriteString(strings.TrimSuffix(later, "\n")); e != nil {
		t.Fatal(e)
	}
	f.Close()
	q, e := codexHistory(ctx, p, a, page.NextCursor)
	if e != nil || len(q.Items) != 0 || q.NextCursor != page.NextCursor {
		t.Fatal("partial line consumed")
	}
	f, e = os.OpenFile(path(a), os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.WriteString("\n"); e != nil {
		t.Fatal(e)
	}
	f.Close()
	q, e = codexHistory(ctx, p, a, page.NextCursor)
	if e != nil || len(q.Items) != 1 || q.Items[0].Text != "later" {
		t.Fatalf("append: %v", e)
	}
	if e = os.WriteFile(path(a), []byte(header(a)+item(b, "UserMessage", "foreign")), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = codexHistory(ctx, p, a, ""); e == nil {
		t.Fatal("wrong thread item accepted")
	}
}

func TestCodexMappedMultiIDRolloutAndUnavailableHistory(t *testing.T) {
	ctx := context.Background()
	root := fixtureRoot(t)
	dir := filepath.Join(root, "sessions")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	a, b, missing := "10000000-0000-4000-8000-000000000001", "10000000-0000-4000-8000-000000000002", "10000000-0000-4000-8000-000000000003"
	file := filepath.Join(dir, "rollout-fixture-"+a+"-"+b+".jsonl")
	data := `{"type":"session_meta","payload":{"id":"` + a + `"}}` + "\n" + `{"type":"event_msg","payload":{"type":"user_message","message":"fixture user"}}` + "\n" + `{"type":"event_msg","payload":{"type":"agent_message","message":"fixture answer"}}` + "\n"
	if e := os.WriteFile(file, []byte(data), 0600); e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite", filepath.Join(root, "state_5.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("CREATE TABLE threads(id TEXT PRIMARY KEY,title TEXT,cwd TEXT,updated_at_ms INTEGER,rollout_path TEXT)"); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO threads VALUES(?,?,?,?,?),(?,?,?,?,?)", a, "fixture", "/fixture", 2, file, missing, "missing", "/fixture", 1, filepath.Join(dir, "rollout-fixture-"+missing+".jsonl")); e != nil {
		t.Fatal(e)
	}
	db.Close()
	p := Profile{"existing-codex", "codex", "fixture", root}
	service := spec(t, root, p)
	page, e := service.Catalog(ctx, "codex", p.ID, "", nil, true)
	if e != nil || len(page.Sessions) != 2 {
		t.Fatalf("catalog phantom ID or unavailable: %v entries=%d", e, len(page.Sessions))
	}
	if page.Sessions[0].ThreadID != a || !page.Sessions[0].ObserverAvailable || page.Sessions[1].ObserverAvailable {
		t.Fatal("incorrect local history availability")
	}
	if _, e = service.Exact(ctx, "codex", p.ID, missing); e == nil {
		t.Fatal("missing history admitted")
	}
	if _, e = service.Exact(ctx, "codex", p.ID, b); e == nil {
		t.Fatal("second filename UUID admitted")
	}
	history, e := service.History(ctx, "codex", p.ID, a, "")
	if e != nil || len(history.Items) != 2 || history.Items[1].Text != "fixture answer" {
		t.Fatalf("mapped history failed: %v", e)
	}
	wrong := strings.Replace(data, a, b, 1)
	if e = os.WriteFile(file, []byte(wrong), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = service.Exact(ctx, "codex", p.ID, a); e == nil {
		t.Fatal("foreign header admitted")
	}
	if _, e = service.History(ctx, "codex", p.ID, a, ""); e == nil {
		t.Fatal("foreign header rendered")
	}
}
