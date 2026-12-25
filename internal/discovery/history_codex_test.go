package discovery

import (
	"context"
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
