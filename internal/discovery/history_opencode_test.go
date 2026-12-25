package discovery

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jiejhong/JJRemote/internal/agent"
)

func ocFixtureDB(t *testing.T, schema string) (Profile, *sql.DB) {
	t.Helper()
	root := fixtureRoot(t)
	db, e := sql.Open("sqlite", filepath.Join(root, "opencode.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	common := "(id TEXT PRIMARY KEY,title TEXT,directory TEXT,version TEXT,time_updated INTEGER,time_archived INTEGER)"
	ddl := ""
	if schema == "v2" {
		ddl = "CREATE TABLE session_v2" + common + "; CREATE TABLE session_message(id TEXT PRIMARY KEY,session_id TEXT NOT NULL,type TEXT NOT NULL,seq INT NOT NULL,time_created INT NOT NULL,time_updated INT NOT NULL,data TEXT NOT NULL)"
	} else {
		ddl = "CREATE TABLE session" + common + "; CREATE TABLE message(id TEXT PRIMARY KEY,session_id TEXT NOT NULL,time_created INT NOT NULL,time_updated INT NOT NULL,data TEXT NOT NULL); CREATE TABLE part(id TEXT PRIMARY KEY,session_id TEXT NOT NULL,message_id TEXT NOT NULL,time_created INT NOT NULL,time_updated INT NOT NULL,data TEXT NOT NULL)"
	}
	_, e = db.Exec(ddl)
	if e != nil {
		t.Fatal(e)
	}
	table := "session"
	if schema == "v2" {
		table = "session_v2"
	}
	_, e = db.Exec("INSERT INTO " + table + " VALUES ('ses_a','Fixture A','/fixture','2.0.29',10,0), ('ses_b','Fixture B','/fixture','2.0.29',11,0)")
	if e != nil {
		t.Fatal(e)
	}
	return Profile{"existing-oc", "opencode", "Fixture", root}, db
}

func ocExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, e := db.Exec(q, args...); e != nil {
		t.Fatal(e)
	}
}

func TestOpenCodeHistoryV2ExactSessionCursor(t *testing.T) {
	ctx := context.Background()
	p, db := ocFixtureDB(t, "v2")
	ocExec(t, db, `INSERT INTO session_message VALUES
 ('msg_user','ses_a','user',1,1,1,'{"text":"hello","system":"SYSTEM_BODY"}'),
 ('msg_asst','ses_a','assistant',2,2,2,'{"content":[{"type":"reasoning","text":"REASONING_BODY"},{"type":"text","text":"answer"},{"type":"tool","text":"TOOL_BODY"},{"type":"text","text":"!"}]}'),
 ('msg_other','ses_b','user',1,1,0,'{"text":"SIBLING_BODY"}'),
 ('msg_idle','ses_a','idle',3,3,3,'{"outcome":"succeeded"}')`)
	before, e := os.ReadFile(filepath.Join(p.Path, "opencode.db"))
	if e != nil {
		t.Fatal(e)
	}
	first, e := openCodeHistory(ctx, p, "ses_a", "")
	if e != nil {
		t.Fatal(e)
	}
	if len(first.Items) != 2 || first.Items[0].Text != "hello" || first.Items[1].Text != "answer!" || first.Items[0].Type != "userMessage" || first.Items[1].Type != "agentMessage" {
		t.Fatalf("projection %+v", first)
	}
	b, _ := json.Marshal(first)
	if strings.Contains(string(b), "_BODY") {
		t.Fatal("nontext or foreign data exposed")
	}
	after, e := os.ReadFile(filepath.Join(p.Path, "opencode.db"))
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("read changed DB")
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, e = os.Stat(filepath.Join(p.Path, "opencode.db") + suffix); !os.IsNotExist(e) {
			t.Fatal("sidecar created")
		}
	}
	tail, e := openCodeHistory(ctx, p, "ses_a", first.NextCursor)
	if e != nil || len(tail.Items) != 0 || tail.NextCursor != first.NextCursor {
		t.Fatalf("not stable %v", e)
	}
	if _, e = openCodeHistory(ctx, p, "ses_b", first.NextCursor); !errors.Is(e, agent.ErrIdentity) {
		t.Fatalf("cross-scope cursor accepted %v", e)
	}
	if _, e = openCodeHistory(ctx, p, "ses_a' OR 1=1--", ""); !errors.Is(e, agent.ErrIdentity) {
		t.Fatal("injected id accepted")
	}
	if _, e = openCodeHistory(ctx, p, "ses_missing", ""); !errors.Is(e, agent.ErrIdentity) {
		t.Fatalf("missing native session %v", e)
	}
	// Update same native message in same millisecond at tail boundary.
	ocExec(t, db, `UPDATE session_message SET data='{"content":[{"type":"text","text":"revised"}]}' WHERE id='msg_asst'`)
	page, e := openCodeHistory(ctx, p, "ses_a", first.NextCursor)
	if e != nil || len(page.Items) != 1 || page.Items[0].ID != "msg_asst" || page.Items[0].Text != "revised" {
		t.Fatalf("same-ms update not projected: %+v %v", page, e)
	}
	ocExec(t, db, `UPDATE session_message SET time_updated=4,data='{"content":[{"type":"text","text":"complete"}]}' WHERE id='msg_asst'`)
	more, e := openCodeHistory(ctx, p, "ses_a", page.NextCursor)
	if e != nil || len(more.Items) != 1 || more.Items[0].ID != "msg_asst" || more.Items[0].Text != "complete" {
		t.Fatalf("revision not projected %+v %v", more, e)
	}
}

func TestOpenCodeHistoryLegacyBoundJoin(t *testing.T) {
	ctx := context.Background()
	p, db := ocFixtureDB(t, "legacy")
	ocExec(t, db, `INSERT INTO message VALUES
 ('msg_a','ses_a',1,1,'{"role":"user","system":"SYSTEM_BODY"}'),
 ('msg_asst','ses_a',2,2,'{"role":"assistant"}'),
 ('msg_b','ses_b',1,1,'{"role":"user"}');
 INSERT INTO part VALUES
 ('prt_a','ses_a','msg_a',1,1,'{"type":"text","text":"hello"}'),
 ('prt_cross','ses_a','msg_b',2,2,'{"type":"text","text":"FOREIGN_JOIN_BODY"}'),
 ('prt_cross2','ses_b','msg_a',2,2,'{"type":"text","text":"FOREIGN_PART_BODY"}'),
 ('prt_b','ses_b','msg_b',1,1,'{"type":"text","text":"OTHER_BODY"}'),
 ('prt_asst','ses_a','msg_asst',2,3,'{"type":"text","text":"response"}'),
 ('prt_asst2','ses_a','msg_asst',2,4,'{"type":"reasoning","text":"REASONING_BODY"}'),
 ('prt_tool','ses_a','msg_asst',2,5,'{"type":"tool","text":"TOOL_BODY"}'),
 ('prt_ignored','ses_a','msg_a',2,6,'{"type":"text","ignored":true,"text":"IGNORED_BODY"}'),
 ('prt_synthetic','ses_a','msg_a',2,7,'{"type":"text","synthetic":true,"text":"SYNTHETIC_BODY"}')`)
	first, e := openCodeHistory(ctx, p, "ses_a", "")
	if e != nil || len(first.Items) != 2 || first.Items[0].ID != "prt_a" || first.Items[1].ID != "prt_asst" || first.Items[1].Text != "response" {
		t.Fatalf("legacy projection %+v %v", first, e)
	}
	if b, _ := json.Marshal(first); strings.Contains(string(b), "_BODY") {
		t.Fatal("foreign or unsupported body leaked")
	}
	tail, e := openCodeHistory(ctx, p, "ses_a", first.NextCursor)
	if e != nil || tail.NextCursor != first.NextCursor || len(tail.Items) != 0 {
		t.Fatalf("unstable legacy tail %+v", tail)
	}
	ocExec(t, db, `UPDATE part SET time_updated=8,data='{"type":"text","text":"updated"}' WHERE id='prt_asst'`)
	page, e := openCodeHistory(ctx, p, "ses_a", tail.NextCursor)
	if e != nil || len(page.Items) != 1 || page.Items[0].ID != "prt_asst" || page.Items[0].Text != "updated" {
		t.Fatalf("part revision missing %+v %v", page, e)
	}
}

func TestOpenCodeHistoryBoundedPagesAndBytes(t *testing.T) {
	ctx := context.Background()
	p, db := ocFixtureDB(t, "v2")
	for i := 0; i < 130; i++ {
		ocExec(t, db, "INSERT INTO session_message VALUES(?,?,?,?,?,?,?)", fmt.Sprintf("msg_%03d", i), "ses_a", "user", i, i, 1, `{"text":"x"}`)
	}
	cursor := ""
	seen := map[string]bool{}
	for pageNumber := 0; pageNumber < 5; pageNumber++ {
		page, e := openCodeHistory(ctx, p, "ses_a", cursor)
		if e != nil {
			t.Fatal(e)
		}
		if len(page.Items) > ocHistoryPage {
			t.Fatal("oversized page")
		}
		for _, x := range page.Items {
			if seen[x.ID] {
				t.Fatal("duplicate")
			}
			seen[x.ID] = true
		}
		if page.NextCursor == cursor {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != 130 {
		t.Fatalf("lost rows %d", len(seen))
	}
	huge := strings.Repeat("世界", 30000)
	for i := 0; i < 10; i++ {
		body, _ := json.Marshal(map[string]string{"text": huge})
		ocExec(t, db, "INSERT INTO session_message VALUES(?,?,?,?,?,?,?)", fmt.Sprintf("msg_huge_%03d", i), "ses_a", "user", i, 2, 2, string(body))
	}
	page, e := openCodeHistory(ctx, p, "ses_a", cursor)
	if e != nil {
		t.Fatal(e)
	}
	if len(page.Items) == 0 || len(page.Items) >= 10 {
		t.Fatalf("byte limit not applied %d", len(page.Items))
	}
	total := 0
	for _, x := range page.Items {
		total += len(x.Text)
		if !strings.Contains(x.Text, "truncated") {
			t.Fatal("truncation not indicated")
		}
	}
	if total > ocHistoryPageBytes {
		t.Fatal("byte limit exceeded")
	}
}

func TestOpenCodeHistoryActualNativeFixture(t *testing.T) {
	root := os.Getenv("JJREMOTE_OC_HISTORY_FIXTURE_DIR")
	id := os.Getenv("JJREMOTE_OC_HISTORY_FIXTURE_ID")
	second := os.Getenv("JJREMOTE_OC_HISTORY_FIXTURE_SECOND_ID")
	if root == "" || id == "" || second == "" {
		t.Skip("set isolated synthetic native CLI fixture explicitly")
	}
	root, e := filepath.EvalSymlinks(root)
	if e != nil {
		t.Fatal(e)
	}
	// This optional test reads ONLY the deliberately generated fixture. Refuse
	// generic existing user profiles.
	if !strings.Contains(filepath.ToSlash(root), "/oc-history-fixture/profile/") {
		t.Fatal("not isolated fixture")
	}
	p := Profile{"existing-fixture", "opencode", "Synthetic CLI", root}
	r, e := openCodeHistory(context.Background(), p, id, "")
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Items) != 2 || r.Items[0].Text != "JJ-NATIVE-ATTACH-SEED" || r.Items[1].Text != "JJ-NATIVE-ATTACH-SEED-PONG" {
		t.Fatal("unexpected native fixture output")
	}
	r2, e := openCodeHistory(context.Background(), p, second, "")
	if e != nil || len(r2.Items) != 2 || r2.Items[0].Text != "JJ-NATIVE-ATTACH-SECOND" || r2.Items[1].Text != "JJ-NATIVE-ATTACH-SECOND-PONG" {
		t.Fatal("second native fixture not isolated")
	}
	if _, e = openCodeHistory(context.Background(), p, second, r.NextCursor); !errors.Is(e, agent.ErrIdentity) {
		t.Fatal("native cross-session cursor accepted")
	}
	records, e := opencode(context.Background(), p, map[string]bool{id: true})
	if e != nil || len(records) != 1 || records[0].id != id {
		t.Fatal("native v2 catalog exact ID not found")
	}
}

func TestOpenCodeRecentWindowOlderAndForward(t *testing.T) {
	for _, schema := range []string{"v2", "legacy"} {
		t.Run(schema, func(t *testing.T) {
			ctx := context.Background()
			p, db := ocFixtureDB(t, schema)
			for i := 1; i <= 80; i++ {
				id := fmt.Sprintf("msg_%03d", i)
				part := fmt.Sprintf("prt_%03d", i)
				text := fmt.Sprintf("fixture %d", i)
				if schema == "v2" {
					raw, _ := json.Marshal(map[string]string{"text": text})
					ocExec(t, db, "INSERT INTO session_message VALUES(?,?,?,?,?,?,?)", id, "ses_a", "user", i, i, i, string(raw))
				} else {
					ocExec(t, db, "INSERT INTO message VALUES(?,?,?,?,?)", id, "ses_a", i, i, `{"role":"user"}`)
					raw, _ := json.Marshal(map[string]any{"type": "text", "text": text})
					ocExec(t, db, "INSERT INTO part VALUES(?,?,?,?,?,?)", part, "ses_a", id, i, i, string(raw))
				}
			}
			latest, e := openCodeHistory(ctx, p, "ses_a", "recent")
			if e != nil || len(latest.Items) != 64 || latest.Items[0].Text != "fixture 17" || latest.Items[63].Text != "fixture 80" || latest.OlderCursor == "" || latest.NextCursor == "" {
				t.Fatalf("recent %v len=%d", e, len(latest.Items))
			}
			older, e := openCodeHistory(ctx, p, "ses_a", latest.OlderCursor)
			if e != nil || len(older.Items) != 16 || older.Items[0].Text != "fixture 1" || older.Items[15].Text != "fixture 16" || older.OlderCursor != "" || older.NextCursor != "" {
				t.Fatalf("older %v len=%d", e, len(older.Items))
			}
			if _, e = openCodeHistory(ctx, p, "ses_b", latest.OlderCursor); e == nil {
				t.Fatal("cross scope older cursor")
			}
			if schema == "v2" {
				ocExec(t, db, "INSERT INTO session_message VALUES(?,?,?,?,?,?,?)", "msg_new", "ses_a", "user", 81, 81, 81, `{"text":"new"}`)
			} else {
				ocExec(t, db, "INSERT INTO message VALUES(?,?,?,?,?)", "msg_new", "ses_a", 81, 81, `{"role":"user"}`)
				ocExec(t, db, "INSERT INTO part VALUES(?,?,?,?,?,?)", "prt_new", "ses_a", "msg_new", 81, 81, `{"type":"text","text":"new"}`)
			}
			page, e := openCodeHistory(ctx, p, "ses_a", latest.NextCursor)
			if e != nil || len(page.Items) != 1 || page.Items[0].Text != "new" {
				t.Fatalf("forward %v len=%d", e, len(page.Items))
			}
		})
	}
}
