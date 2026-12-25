package agenthub

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/plugin"
	"github.com/jiejhong/JJRemote/internal/session"
)

type recoveryFixture struct {
	turn   agent.Turn
	items  []agent.Item
	starts int
}

func (*recoveryFixture) Engine() string { return "codex" }
func (*recoveryFixture) Create(context.Context, string) (agent.NativeBinding, error) {
	return agent.NativeBinding{}, agent.ErrUnsupported
}
func (*recoveryFixture) Attach(context.Context, string, string) (agent.NativeBinding, error) {
	return agent.NativeBinding{}, agent.ErrUnsupported
}
func (*recoveryFixture) Ready(context.Context, agent.NativeBinding) error { return nil }
func (a *recoveryFixture) History(context.Context, agent.NativeBinding, string, string) (agent.HistoryPage, error) {
	return agent.HistoryPage{Items: a.items}, nil
}
func (a *recoveryFixture) Turns(context.Context, agent.NativeBinding) ([]agent.Turn, error) {
	return []agent.Turn{a.turn}, nil
}
func (a *recoveryFixture) Start(context.Context, agent.NativeBinding, string, string) (string, <-chan agent.Event, func(), error) {
	a.starts++
	return "", nil, nil, agent.ErrUnsupported
}
func (*recoveryFixture) Interrupt(context.Context, agent.NativeBinding, string) error {
	return agent.ErrUnsupported
}
func (*recoveryFixture) Close() {}

func TestReconcileExactNativeClientIDNeverResubmits(t *testing.T) {
	ctx := context.Background()
	r, _ := plugin.Builtins()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, e := session.Open(filepath.Join(root, "db"), r)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	lab, e := s.Create(ctx, "lab")
	if e != nil {
		t.Fatal(e)
	}
	native := agent.NativeBinding{Engine: "codex", ThreadID: "01a2aab4-ba8b-7c71-9b05-a0344a73ec27", Cwd: filepath.Join(root, "cwd"), ProfileRef: "jjremote-codex", CLIVersion: "0.179.0"}
	bind, e := s.RegisterAgent(ctx, lab.ID, "Codex", native)
	if e != nil {
		t.Fatal(e)
	}
	const rid = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	if _, _, e = s.BeginAgentRequest(ctx, lab.ID, bind.ID, rid, "hello"); e != nil {
		t.Fatal(e)
	}
	if e = s.MarkInterruptedByRestart(ctx); e != nil {
		t.Fatal(e)
	}
	fixture := &recoveryFixture{turn: agent.Turn{ID: "native-turn", Status: "completed"}, items: []agent.Item{{ID: "reply", TurnID: "native-turn", Type: "agentMessage", Text: "world"}, {ID: "user", TurnID: "native-turn", Type: "userMessage", ClientID: "foreign", Text: "hello"}}}
	h, e := New(s, fixture, filepath.Join(root, "work"))
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	if e = h.Resume(ctx, lab.ID, bind.ID); e != agent.ErrUncertain {
		t.Fatalf("foreign client ID reconciled: %v", e)
	}
	fixture.items[1].ClientID = rid
	if e = h.Resume(ctx, lab.ID, bind.ID); e != nil {
		t.Fatal(e)
	}
	req, e := s.AgentRequest(ctx, lab.ID, bind.ID, rid)
	if e != nil || req.Status != "completed" || req.NativeTurnID != "native-turn" || req.Output != "world" || fixture.starts != 0 {
		t.Fatalf("recovery not exact: %+v", req)
	}
}

func TestUncertainDuplicateInterruptIsDurablyIdempotent(t *testing.T) {
	ctx := context.Background()
	r, _ := plugin.Builtins()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := session.Open(filepath.Join(root, "db"), r)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	lab, err := s.Create(ctx, "lab")
	if err != nil {
		t.Fatal(err)
	}
	native := agent.NativeBinding{Engine: "codex", ThreadID: "01a2aab4-ba8b-7c71-9b05-a0344a73ec27", Cwd: filepath.Join(root, "cwd"), ProfileRef: "jjremote-codex", CLIVersion: "0.179.0"}
	b, err := s.RegisterAgent(ctx, lab.ID, "Codex", native)
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(s, &recoveryFixture{}, filepath.Join(root, "work"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	const rid = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	if _, _, err = s.BeginAgentRequest(ctx, lab.ID, b.ID, rid, "hello"); err != nil {
		t.Fatal(err)
	}
	update := func(status, kind string) {
		t.Helper()
		if err := s.UpdateAgentTurn(ctx, b, rid, "native-turn", status, kind, "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	update("running", "agent.turn.started")
	update("uncertain", "agent.request.uncertain")
	if err := h.Interrupt(ctx, lab.ID, b.ID, rid); err != session.ErrConflict {
		t.Fatalf("unknown interrupt treated as accepted: %v", err)
	}
	if err := s.UpdateAgentTurn(ctx, b, rid, "native-turn", "interrupting", "agent.interrupt.requested", "", "", ""); err != session.ErrConflict {
		t.Fatalf("stale running state permitted fresh interrupt: %v", err)
	}
	update("running", "agent.turn.started")
	update("interrupting", "agent.interrupt.requested")
	if found, err := s.InterruptRequested(ctx, b, rid, "different-turn"); err != nil || found {
		t.Fatalf("foreign native turn matched: %v %v", found, err)
	}
	update("uncertain", "agent.request.uncertain")
	for i := 0; i < 2; i++ {
		if err := h.Interrupt(ctx, lab.ID, b.ID, rid); err != nil {
			t.Fatalf("accepted retry: %v", err)
		}
	}
	req, err := s.AgentRequest(ctx, lab.ID, b.ID, rid)
	if err != nil || req.Status != "uncertain" {
		t.Fatalf("retry changed uncertainty: %+v %v", req, err)
	}
}
