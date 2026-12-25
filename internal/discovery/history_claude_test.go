package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func claudeFixture(t *testing.T) (Profile, string, string, string) {
	t.Helper()
	root := fixtureRoot(t)
	cwd := filepath.Join(root, "workspace")
	if e := os.Mkdir(cwd, 0700); e != nil {
		t.Fatal(e)
	}
	project := filepath.Join(root, "projects", claudeProjectName(cwd))
	if e := os.MkdirAll(project, 0700); e != nil {
		t.Fatal(e)
	}
	return Profile{ID: "existing-test", Engine: "claude", Label: "fixture", Path: root}, project, cwd, "10000000-0000-4000-8000-000000000001"
}
func claudeRow(id, cwd, uuid, role string, content any, extra map[string]any) string {
	obj := map[string]any{"type": role, "uuid": uuid, "sessionId": id, "cwd": cwd, "message": map[string]any{"role": role, "content": content}}
	for k, v := range extra {
		obj[k] = v
	}
	b, _ := json.Marshal(obj)
	return string(b) + "\n"
}
func claudeWrite(t *testing.T, path, text string) {
	t.Helper()
	if e := os.WriteFile(path, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
}
func TestClaudeHistoryForwardAndPrivacy(t *testing.T) {
	p, project, cwd, id := claudeFixture(t)
	path := filepath.Join(project, id+".jsonl")
	uid := func(i int) string { return fmt.Sprintf("20000000-0000-4000-8000-%012d", i) }
	var rows strings.Builder
	for i := 1; i <= 105; i++ {
		role := "assistant"
		if i == 1 || i == 103 {
			role = "user"
		}
		rows.WriteString(claudeRow(id, cwd, uid(i), role, fmt.Sprintf("fixture-%d", i), nil))
	}
	rows.WriteString(claudeRow(id, cwd, uid(106), "assistant", []map[string]any{{"type": "thinking", "thinking": "LEAK_THINKING"}, {"type": "tool_use", "input": map[string]any{"command": "LEAK_TOOL"}}, {"type": "text", "text": "safe text"}}, nil))
	rows.WriteString(claudeRow(id, cwd, uid(107), "user", []map[string]any{{"type": "tool_result", "content": "LEAK_RESULT"}}, nil))
	rows.WriteString(claudeRow(id, cwd, uid(108), "user", "LEAK_META", map[string]any{"isMeta": true}))
	rows.WriteString(claudeRow(id, cwd, uid(109), "assistant", "LEAK_SIDE", map[string]any{"isSidechain": true}))
	rows.WriteString(claudeRow(id, cwd, uid(110), "user", "<system-reminder>LEAK_SYSTEM</system-reminder>", nil))
	sibling := "10000000-0000-4000-8000-000000000002"
	claudeWrite(t, filepath.Join(project, sibling+".jsonl"), claudeRow(sibling, cwd, uid(501), "user", "LEAK_SIBLING", nil))
	partial := strings.TrimSuffix(claudeRow(id, cwd, uid(111), "assistant", "later", nil), "\n")
	original := rows.String() + partial
	claudeWrite(t, path, original)
	ctx := context.Background()
	a, e := claudeHistory(ctx, p, id, "")
	if e != nil || len(a.Items) != 100 || a.NextCursor == "" {
		t.Fatalf("first page: %d %v", len(a.Items), e)
	}
	b, e := claudeHistory(ctx, p, id, a.NextCursor)
	if e != nil || len(b.Items) != 6 || b.NextCursor == "" {
		t.Fatalf("second page: %d %v", len(b.Items), e)
	}
	if b.Items[0].ID != uid(101) || b.Items[5].Text != "safe text" || b.Items[5].TurnID != uid(103) {
		t.Fatal("projection mismatch")
	}
	if encoded, _ := json.Marshal(b); strings.Contains(string(encoded), "LEAK_") {
		t.Fatal("private non-conversation payload")
	}
	c, e := claudeHistory(ctx, p, id, b.NextCursor)
	if e != nil || len(c.Items) != 0 || c.NextCursor != b.NextCursor {
		t.Fatal("partial line consumed or cursor drift")
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.WriteString("\n"); e != nil {
		t.Fatal(e)
	}
	f.Close()
	d, e := claudeHistory(ctx, p, id, c.NextCursor)
	if e != nil || len(d.Items) != 1 || d.Items[0].Text != "later" || d.Items[0].TurnID != uid(103) {
		t.Fatalf("completion not delivered: %v", e)
	}
	if _, e = claudeHistory(ctx, p, sibling, d.NextCursor); e == nil {
		t.Fatal("cross-session cursor")
	}
	if got, e := os.ReadFile(path); e != nil || string(got) != original+"\n" {
		t.Fatal("read altered transcript")
	}
	claudeWrite(t, path, strings.Replace(original, "fixture-1", "rewritten", 1)+"\n")
	if _, e = claudeHistory(ctx, p, id, d.NextCursor); e == nil {
		t.Fatal("rewritten prefix accepted")
	}
}
func TestClaudeHistoryIdentityAndBounds(t *testing.T) {
	p, project, cwd, id := claudeFixture(t)
	path := filepath.Join(project, id+".jsonl")
	uid := "20000000-0000-4000-8000-000000000001"
	ctx := context.Background()
	for _, tt := range []struct{ name, text string }{
		{"foreign", claudeRow("10000000-0000-4000-8000-000000000002", cwd, uid, "user", "fixture", nil)},
		{"cwd", claudeRow(id, filepath.Join(p.Path, "other"), uid, "user", "fixture", nil)},
		{"malformed", "malformed\n"},
		{"no-parent", claudeRow(id, cwd, uid, "assistant", "fixture", nil)},
		{"duplicate", claudeRow(id, cwd, uid, "user", "fixture", nil) + claudeRow(id, cwd, uid, "assistant", "fixture", nil)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			claudeWrite(t, path, tt.text)
			if _, e := claudeHistory(ctx, p, id, ""); e == nil {
				t.Fatal("unsafe transcript accepted")
			}
		})
	}
	claudeWrite(t, path, claudeRow(id, cwd, uid, "user", strings.Repeat("x", claudeHistoryText*2), nil))
	a, e := claudeHistory(ctx, p, id, "")
	if e != nil || len(a.Items) != 1 || len(a.Items[0].Text) > claudeHistoryText+32 || !strings.HasSuffix(a.Items[0].Text, "[message truncated]") {
		t.Fatal("oversized text projection")
	}
	if _, e = claudeHistory(ctx, p, "../outside", ""); e == nil {
		t.Fatal("path id accepted")
	}
	if _, e = claudeHistory(ctx, p, id, "invalid-cursor"); e == nil {
		t.Fatal("invalid cursor accepted")
	}
	other := filepath.Join(p.Path, "projects", "second")
	if e = os.Mkdir(other, 0700); e != nil {
		t.Fatal(e)
	}
	claudeWrite(t, filepath.Join(other, id+".jsonl"), "duplicate")
	if _, e = claudeHistory(ctx, p, id, ""); e == nil {
		t.Fatal("ambiguous transcript accepted")
	}
}
