package session

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/plugin"
)

func TestAgentLedgerAndRestart(t *testing.T) {
	ctx := context.Background()
	r, _ := plugin.Builtins()
	path := filepath.Join(t.TempDir(), "db")
	s, e := Open(path, r)
	if e != nil {
		t.Fatal(e)
	}
	a, e := s.Create(ctx, "A")
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.Create(ctx, "B")
	if e != nil {
		t.Fatal(e)
	}
	native := agent.NativeBinding{Engine: "codex", ThreadID: "01a2aab4-ba8b-7c71-9b05-a0344a73ec27", Cwd: "private-workspace", ProfileRef: "jjremote-codex", CLIVersion: "0.179.0"}
	bind, e := s.RegisterAgent(ctx, a.ID, "Codex", native)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.RegisterAgent(ctx, b.ID, "duplicate", native); e != ErrConflict {
		t.Fatalf("duplicate thread allowed: %v", e)
	}
	if _, e = s.Agent(ctx, b.ID, bind.ID); e != ErrNotFound {
		t.Fatal("foreign binding")
	}
	const id = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	req, fresh, e := s.BeginAgentRequest(ctx, a.ID, bind.ID, id, "hello")
	if e != nil || !fresh || req.Status != "starting" {
		t.Fatal("begin request")
	}
	_, fresh, e = s.BeginAgentRequest(ctx, a.ID, bind.ID, id, "hello")
	if e != nil || fresh {
		t.Fatal("duplicate request replay")
	}
	if _, _, e = s.BeginAgentRequest(ctx, a.ID, bind.ID, id, "different"); e != ErrConflict {
		t.Fatal("different payload reused ID")
	}
	if _, _, e = s.BeginAgentRequest(ctx, a.ID, bind.ID, "bbbbbbbb-bbbb-4bbb-bbbb-bbbbbbbbbbbb", "new"); e != ErrConflict {
		t.Fatal("busy sent")
	}
	if e = s.UpdateAgentTurn(ctx, bind, id, "native-turn", "running", "agent.turn.started", "", "", ""); e != nil {
		t.Fatal(e)
	}
	if e = s.UpdateAgentTurn(ctx, bind, id, "foreign-turn", "", "agent.message.delta", "wrong", "", ""); e != ErrConflict {
		t.Fatal("foreign turn update")
	}
	if e = s.UpdateAgentTurn(ctx, bind, id, "native-turn", "", "agent.message.delta", "first", "", ""); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = Open(path, r)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = s.MarkInterruptedByRestart(ctx); e != nil {
		t.Fatal(e)
	}
	v, e := s.ActiveRequest(ctx, a.ID, bind.ID)
	if e != nil || v.Status != "uncertain" || v.Output != "first" || v.NativeTurnID != "native-turn" {
		t.Fatalf("uncertain state lost: %+v", v)
	}
	if _, _, e = s.BeginAgentRequest(ctx, a.ID, bind.ID, "cccccccc-cccc-4ccc-cccc-cccccccccccc", "new"); e != ErrConflict {
		t.Fatal("uncertain turn did not block")
	}
	if e = s.UpdateAgentTurn(ctx, bind, id, "native-turn", "completed", "agent.turn.recovered", "", "final", ""); e != nil {
		t.Fatal(e)
	}
	snap, e := s.Snapshot(ctx, a.ID)
	if e != nil || len(snap.Agents) != 1 || snap.Agents[0].Requests[0].Output != "final" {
		t.Fatal("recovery projection")
	}
}
func TestMigratePR1Metadata(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	f.Close()
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`CREATE TABLE sessions(id TEXT PRIMARY KEY,title TEXT NOT NULL,columns INTEGER NOT NULL,seq INTEGER NOT NULL,created_at TEXT NOT NULL);
CREATE TABLE panels(id TEXT PRIMARY KEY,session_id TEXT NOT NULL,plugin_id TEXT NOT NULL,plugin_version TEXT NOT NULL,config TEXT NOT NULL,position INTEGER NOT NULL,closed INTEGER NOT NULL,last_reply TEXT NOT NULL);
CREATE TABLE events(session_id TEXT NOT NULL,seq INTEGER NOT NULL,type TEXT NOT NULL,instance_id TEXT NOT NULL,ts TEXT NOT NULL,payload TEXT NOT NULL,PRIMARY KEY(session_id,seq));
INSERT INTO sessions VALUES('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','old',1,1,'time');
INSERT INTO panels VALUES('bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','demo.echo','1.0.0','{"label":"old"}',0,0,'old reply');
PRAGMA user_version=1;`)
	db.Close()
	if e != nil {
		t.Fatal(e)
	}
	r, _ := plugin.Builtins()
	s, e := Open(path, r)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	snap, e := s.Snapshot(ctx, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if e != nil || snap.Session.Title != "old" || len(snap.Panels) != 1 || snap.Panels[0].LastReply != "old reply" || len(snap.Agents) != 0 {
		t.Fatalf("migration lost PR1 data %+v %v", snap, e)
	}
}
