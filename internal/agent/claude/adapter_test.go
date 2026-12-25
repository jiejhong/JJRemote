package claude

import (
	"context"
	"encoding/json"
	"github.com/jiejhong/JJRemote/internal/agent"
	"os"
	"path/filepath"
	"testing"
)

func TestExactNativeHistoryAndIdentity(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	a := &Adapter{profile: filepath.Join(root, "profile"), provider: "http://127.0.0.1:12345", model: "claude-sonnet-4-6", active: map[string]*run{}}
	b, e := a.Create(context.Background(), filepath.Join(root, "work"))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.Attach(context.Background(), b.ThreadID, b.Cwd); e != agent.ErrIdentity {
		t.Fatal("unmaterialized native session attach", e)
	}
	turn := turnID(b.ThreadID, "rid-one")
	if turn == turnID(b.ThreadID, "rid-two") || !uuidRE.MatchString(turn) {
		t.Fatal(turn)
	}
	dir := filepath.Join(a.base(b.ThreadID), "native", "projects", "workspace")
	if e = os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if e = writeNew(filepath.Join(a.base(b.ThreadID), "receipts", turn+".start"), receipt{Client: "rid-one", Turn: turn}); e != nil {
		t.Fatal(e)
	}
	f, e := os.Create(filepath.Join(dir, b.ThreadID+".jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	enc := json.NewEncoder(f)
	for _, v := range []map[string]any{{"type": "user", "uuid": turn, "sessionId": b.ThreadID, "cwd": b.Cwd, "message": map[string]any{"role": "user", "content": "input"}}, {"type": "assistant", "uuid": "00000000-0000-4000-8000-000000000002", "sessionId": b.ThreadID, "cwd": b.Cwd, "message": map[string]any{"role": "assistant", "content": []map[string]string{{"type": "text", "text": "output"}}}}} {
		if e = enc.Encode(v); e != nil {
			t.Fatal(e)
		}
	}
	f.Close()
	if _, e = a.Attach(context.Background(), b.ThreadID, filepath.Join(root, "wrong")); e != agent.ErrIdentity {
		t.Fatal("wrong workspace", e)
	}
	if _, e = a.Attach(context.Background(), b.ThreadID, b.Cwd); e != nil {
		t.Fatal(e)
	}
	h, e := a.History(context.Background(), b, "", turn)
	if e != nil || len(h.Items) != 2 || h.Items[0].ClientID != "rid-one" || h.Items[1].Text != "output" {
		t.Fatal(h, e)
	}
	turns, e := a.Turns(context.Background(), b)
	if e != nil || turns[0].Status != "uncertain" {
		t.Fatal(turns, e)
	}
	if e = writeNew(filepath.Join(a.base(b.ThreadID), "receipts", turn+".done"), receipt{Client: "rid-one", Turn: turn, Result: "00000000-0000-4000-8000-000000000003", Status: "completed"}); e != nil {
		t.Fatal(e)
	}
	turns, e = a.Turns(context.Background(), b)
	if e != nil || turns[0].Status != "completed" {
		t.Fatal(turns, e)
	}
	if e = writeNew(filepath.Join(a.base(b.ThreadID), "native", "settings.json"), map[string]any{}); e != nil {
		t.Fatal(e)
	}
	if e = checkProfile(a.base(b.ThreadID)); e != agent.ErrIdentity {
		t.Fatal("settings injection accepted", e)
	}
}
func TestProviderAndProfileBoundary(t *testing.T) {
	for _, url := range []string{"https://example.org", "http://192.0.2.1:8080", "http://user@127.0.0.1:8080", "http://127.0.0.1:8080/path"} {
		if _, e := New("missing", "missing", url, "x"); e != agent.ErrUnsupported {
			t.Fatal(url, e)
		}
	}
}
