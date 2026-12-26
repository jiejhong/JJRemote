package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jiejhong/JJRemote/internal/agent"
)

func TestJSONLRecentOlderAndAppend(t *testing.T) {
	for _, engine := range []string{"codex", "claude"} {
		t.Run(engine, func(t *testing.T) {
			ctx := context.Background()
			id, sibling := "10000000-0000-4000-8000-000000000001", "10000000-0000-4000-8000-000000000002"
			var p Profile
			var path, other string
			var line func(string, int) string
			var header func(string) string
			var hidden func(int) string
			if engine == "codex" {
				root := fixtureRoot(t)
				p = Profile{"existing-test", engine, "fixture", root}
				dir := filepath.Join(root, "sessions")
				if e := os.Mkdir(dir, 0700); e != nil {
					t.Fatal(e)
				}
				path, other = filepath.Join(dir, "rollout-fixture-"+id+".jsonl"), filepath.Join(dir, "rollout-fixture-"+sibling+".jsonl")
				frame := func(typ string, payload any) string {
					b, _ := json.Marshal(map[string]any{"type": typ, "payload": payload})
					return string(b) + "\n"
				}
				header = func(s string) string { return frame("session_meta", map[string]string{"id": s}) }
				hidden = func(i int) string {
					return frame("response_item", map[string]any{"type": "message", "role": "developer", "content": []map[string]string{{"text": "PRIVATE_SYNTHETIC_SENTINEL"}}})
				}
				line = func(s string, i int) string {
					return frame("event_msg", map[string]any{"type": "item_completed", "thread_id": s, "turn_id": "turn-fixture", "item": map[string]any{"type": "AgentMessage", "id": fmt.Sprintf("item-%d", i), "content": []map[string]string{{"type": "text", "text": fmt.Sprintf("PAGE-%03d", i)}}}})
				}
			} else {
				var project, cwd string
				p, project, cwd, id = claudeFixture(t)
				path, other = filepath.Join(project, id+".jsonl"), filepath.Join(project, sibling+".jsonl")
				header = func(string) string { return "" }
				hidden = func(i int) string {
					return claudeRow(id, cwd, fmt.Sprintf("30000000-0000-4000-8000-%012d", i), "assistant", []map[string]string{{"type": "thinking", "thinking": "PRIVATE_SYNTHETIC_SENTINEL"}}, nil)
				}
				line = func(s string, i int) string {
					role := "assistant"
					if i == 1 || i%20 == 1 {
						role = "user"
					}
					return claudeRow(s, cwd, fmt.Sprintf("20000000-0000-4000-8000-%012d", i), role, fmt.Sprintf("PAGE-%03d", i), nil)
				}
			}
			var rows strings.Builder
			rows.WriteString(header(id))
			for i := 1; i <= 250; i++ {
				rows.WriteString(line(id, i))
				if i%13 == 0 || i == 250 {
					rows.WriteString(hidden(i))
				}
			}
			partial := strings.TrimSuffix(line(id, 251), "\n")
			claudeWrite(t, path, rows.String()+partial)
			claudeWrite(t, other, header(sibling)+line(sibling, 1))
			s := spec(t, p.Path, p)
			read := func(cursor string) agent.HistoryPage {
				t.Helper()
				page, e := s.History(ctx, engine, p.ID, id, cursor)
				if e != nil {
					t.Fatal(e)
				}
				return page
			}
			assertPage := func(page agent.HistoryPage, start, end int) {
				t.Helper()
				if len(page.Items) != end-start+1 {
					t.Fatalf("len %d, want %d", len(page.Items), end-start+1)
				}
				for i, item := range page.Items {
					if item.Text != fmt.Sprintf("PAGE-%03d", start+i) {
						t.Fatalf("wrong order: got %s, want %d", item.Text, start+i)
					}
				}
			}
			latest := read("recent")
			assertPage(latest, 151, 250)
			if latest.NextCursor == "" || latest.OlderCursor == "" {
				t.Fatal("missing forward/older cursor")
			}
			older := read(latest.OlderCursor)
			assertPage(older, 51, 150)
			if older.NextCursor != "" || older.OlderCursor == "" {
				t.Fatal("older page overwrote forward cursor")
			}
			first := read(older.OlderCursor)
			assertPage(first, 1, 50)
			if first.OlderCursor != "" || first.NextCursor != "" {
				t.Fatal("end of older history must be explicit")
			}
			if q := read(latest.NextCursor); len(q.Items) != 0 || q.NextCursor != latest.NextCursor {
				t.Fatal("partial line consumed")
			}
			if _, e := s.History(ctx, engine, p.ID, sibling, latest.OlderCursor); e == nil {
				t.Fatal("foreign older cursor accepted")
			}
			if _, e := s.History(ctx, engine, p.ID, id, latest.OlderCursor+"!"); e == nil {
				t.Fatal("malformed older cursor accepted")
			}
			if b, _ := json.Marshal(latest); strings.Contains(string(b), "PRIVATE_SYNTHETIC_SENTINEL") {
				t.Fatal("hidden record leaked")
			}
			f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = f.WriteString("\n"); e != nil {
				t.Fatal(e)
			}
			f.Close()
			q := read(latest.NextCursor)
			assertPage(q, 251, 251)
			assertPage(read(latest.OlderCursor), 51, 150)
			if q2 := read(q.NextCursor); len(q2.Items) != 0 || q2.NextCursor != q.NextCursor {
				t.Fatal("append replay")
			}
			if engine == "claude" && latest.Items[0].TurnID != "20000000-0000-4000-8000-000000000141" {
				t.Fatal("recent page lost prior native user turn")
			}
			// Rewriting the boundary prefix invalidates the saved older cursor.
			claudeWrite(t, path, strings.Replace(rows.String()+partial+"\n", "PAGE-150", "EDIT-150", 1))
			if _, e := s.History(ctx, engine, p.ID, id, latest.OlderCursor); e == nil {
				t.Fatal("rewritten older boundary accepted")
			}
		})
	}
}

func TestCodexJSONLReverseBoundAndBytePaginate(t *testing.T) {
	ctx := context.Background()
	root := fixtureRoot(t)
	sessions := filepath.Join(root, "sessions")
	if e := os.Mkdir(sessions, 0700); e != nil {
		t.Fatal(e)
	}
	id := "10000000-0000-4000-8000-000000000001"
	file := filepath.Join(sessions, "rollout-fixture-"+id+".jsonl")
	p := Profile{"existing-test", "codex", "fixture", root}
	frame := func(typ string, p any) string {
		b, _ := json.Marshal(map[string]any{"type": typ, "payload": p})
		return string(b) + "\n"
	}
	header := frame("session_meta", map[string]string{"id": id})
	message := func(n int, pad int) string {
		return frame("event_msg", map[string]any{"type": "agent_message", "message": fmt.Sprintf("MSG-%02d ", n) + strings.Repeat("a", pad)})
	}
	// A reverse scan cannot read an unbounded tool-heavy tail. It may return an
	// older cursor even when the next earlier visible text is beyond this page.
	private := frame("response_item", map[string]string{"type": "message", "role": "developer", "text": strings.Repeat("PRIVATE", 128<<10)})
	claudeWrite(t, file, header+message(1, 0)+strings.Repeat(private, 20)+message(2, 0))
	latest, e := codexHistory(ctx, p, id, "recent")
	if e != nil || len(latest.Items) != 1 || !strings.HasPrefix(latest.Items[0].Text, "MSG-02") || latest.OlderCursor == "" {
		t.Fatalf("bounded recent failed: %v", e)
	}
	q, e := codexHistory(ctx, p, id, latest.OlderCursor)
	if e != nil || len(q.Items) != 1 || !strings.HasPrefix(q.Items[0].Text, "MSG-01") || q.OlderCursor != "" {
		t.Fatalf("bounded older failed: %v", e)
	}
	// Page byte cap must not drop a message at a boundary. All messages retain
	// their exact order even if only a few large text records fit each page.
	var rows strings.Builder
	rows.WriteString(header)
	for i := 1; i <= 11; i++ {
		rows.WriteString(message(i, 64<<10))
	}
	claudeWrite(t, file, rows.String())
	page, e := codexHistory(ctx, p, id, "recent")
	if e != nil {
		t.Fatal(e)
	}
	want := 11
	for {
		if len(page.Items) == 0 {
			t.Fatal("empty page in visible-text fixture")
		}
		for i := len(page.Items) - 1; i >= 0; i-- {
			if !strings.HasPrefix(page.Items[i].Text, fmt.Sprintf("MSG-%02d", want)) {
				t.Fatal("reverse byte pagination lost an item")
			}
			want--
		}
		if page.OlderCursor == "" {
			break
		}
		page, e = codexHistory(ctx, p, id, page.OlderCursor)
		if e != nil {
			t.Fatal(e)
		}
	}
	if want != 0 {
		t.Fatal("reverse byte pagination omitted history")
	}
}
