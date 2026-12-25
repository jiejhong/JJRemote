package opencode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jiejhong/JJRemote/internal/agent"
)

func TestNativeProjectionCorrelatesExactRequest(t *testing.T) {
	a := &Adapter{model: "fixture-reply"}
	const rid = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	u := message{ID: messageID(rid), Type: "user", textPayload: textPayload{Text: "hello"}}
	m := message{ID: "msg_native-assistant", Type: "assistant", Agent: agentName, Model: a.nativeModel(), Finish: "stop"}
	m.Time.Completed = 1
	m.Content = append(m.Content, struct{ Type, Text string }{"text", "world"})
	idle := message{ID: "msg_idle", Type: "idle", Outcome: "succeeded"}
	groups, e := a.project([]message{u, m, idle})
	if e != nil || len(groups) != 1 || groups[0].turn.Status != "completed" || groups[0].items[1].ClientID != rid || groups[0].items[1].TurnID != m.ID || groups[0].items[0].Text != "world" {
		t.Fatalf("wrong native projection: %+v %v", groups, e)
	}
	groups, e = a.project([]message{u, m})
	if e != nil || groups[0].turn.Status != "running" {
		t.Fatal("incomplete execution marked terminal", groups, e)
	}
	idle.Outcome = "interrupted"
	groups, e = a.project([]message{u, m, idle})
	if e != nil || groups[0].turn.Status != "interrupted" {
		t.Fatal("interruption not recognized")
	}
	m.Content = append(m.Content, struct{ Type, Text string }{"tool", "unsafe"})
	if _, e = a.project([]message{u, m, idle}); e != agent.ErrIdentity {
		t.Fatal("tool content accepted", e)
	}
}
func TestNativeEventForeignScopeAndPermissionFailsClosed(t *testing.T) {
	a := &Adapter{model: "fixture-reply"}
	tr := &tracker{session: "ses_a", cwd: "workspace", message: "msg_jjr_aaaaaaaaaaaaaaaa", prompt: "hello", model: a.nativeModel(), sequence: -1}
	mk := func(kind, data string, seq int64) event {
		e := event{Kind: kind, Data: json.RawMessage(data)}
		if seq >= 0 {
			e.Durable = &struct {
				AggregateID string
				Seq         int64
			}{"ses_a", seq}
		}
		return e
	}
	if _, matched, e := tr.step(mk("session.text.delta", `{"sessionID":"ses_b","delta":{"unexpected":true}}`, -1)); matched || e != nil {
		t.Fatal("foreign event leaked")
	}
	if _, _, e := tr.step(mk("session.inbox.enqueued", `{"sessionID":"ses_a","inboxID":"msg_foreign","item":{"type":"user","delivery":"queue","payload":{"text":"hello"}}}`, 1)); e != agent.ErrIdentity {
		t.Fatal("foreign input accepted")
	}
	tr.sequence = -1
	ev := mk("session.inbox.enqueued", `{"sessionID":"ses_a","inboxID":"msg_jjr_aaaaaaaaaaaaaaaa","item":{"type":"user","delivery":"queue","payload":{"text":"hello"}}}`, 1)
	if _, ok, e := tr.step(ev); !ok || e != nil {
		t.Fatal("native input rejected", e)
	}
	if _, _, e := tr.step(ev); e != agent.ErrIdentity {
		t.Fatal("duplicate durable event accepted")
	}
	if _, _, e := tr.step(mk("session.permissions", `{"sessionID":"ses_a"}`, 2)); e != agent.ErrIdentity {
		t.Fatal("permission changes accepted")
	}
}
func TestDenyAllSuffixAndIdentifiers(t *testing.T) {
	if !deniesAll([]rule{{"read", "*", "allow"}, denyAll}) || deniesAll([]rule{denyAll, {"read", "*", "allow"}}) || deniesAll(nil) {
		t.Fatal("unsafe permission rules")
	}
	if validSession("ses_../other") || validMessage("msg_/path") || clientID("msg_seed") != "" || clientID("msg_jjr_aaaaaaaaaaaaaaaa") != "aaaaaaaaaaaaaaaa" {
		t.Fatal("invalid native identifiers")
	}
}

func TestProfileRejectsSuppliedConfig(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"home/config/opencode", "home/data", "home/cache", "home/state", "tmp"} {
		if e := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0700); e != nil {
			t.Fatal(e)
		}
	}
	if e := checkProfile(root); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "home", "config", "opencode", "opencode.json"), []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := checkProfile(root); e != agent.ErrIdentity {
		t.Fatalf("supplied config did not fail closed: %v", e)
	}
}
