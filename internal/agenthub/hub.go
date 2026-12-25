// Package agenthub joins the authorized Session store to a native Adapter.
package agenthub

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/session"
)

type Hub struct {
	store      *session.Store
	adapter    agent.Adapter
	workspaces string
	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	mu         sync.Mutex
	closed     bool
}

func New(s *session.Store, a agent.Adapter, workspaces string) (*Hub, error) {
	if !filepath.IsAbs(workspaces) {
		return nil, agent.ErrIdentity
	}
	if e := privateDir(workspaces); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Hub{store: s, adapter: a, workspaces: workspaces, ctx: ctx, cancel: cancel}, nil
}
func privateDir(p string) error {
	if e := os.MkdirAll(p, 0700); e != nil {
		return e
	}
	f, e := os.Lstat(p)
	if e != nil || !f.IsDir() || (runtime.GOOS != "windows" && f.Mode().Perm()&0077 != 0) {
		return agent.ErrIdentity
	}
	actual, e := filepath.EvalSymlinks(p)
	if e != nil {
		return agent.ErrIdentity
	}
	if runtime.GOOS == "windows" {
		if !strings.EqualFold(filepath.Clean(actual), filepath.Clean(p)) {
			return agent.ErrIdentity
		}
	} else if filepath.Clean(actual) != filepath.Clean(p) {
		return agent.ErrIdentity
	}
	return nil
}
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	h.cancel()
	h.adapter.Close()
	h.mu.Unlock()
	h.wg.Wait()
}
func (h *Hub) Bind(ctx context.Context, sid, mode, id, label string) (agent.Binding, error) {
	// Serialize creation/attachment so the same native UUID cannot be bound twice.
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return agent.Binding{}, agent.ErrUnavailable
	}
	snap, e := h.store.Snapshot(ctx, sid)
	if e != nil {
		return agent.Binding{}, e
	}
	if len(snap.Panels) >= session.MaxPanels {
		return agent.Binding{}, session.ErrConflict
	}
	if !utf8.ValidString(label) || utf8.RuneCountInString(strings.TrimSpace(label)) > 80 {
		return agent.Binding{}, session.ErrInvalid
	}
	cwd := filepath.Join(h.workspaces, snap.Session.ID)
	if e = privateDir(cwd); e != nil {
		return agent.Binding{}, e
	}
	var native agent.NativeBinding
	switch mode {
	case "create":
		if id != "" {
			return agent.Binding{}, session.ErrInvalid
		}
		native, e = h.adapter.Create(ctx, cwd)
	case "attach":
		if id == "" {
			return agent.Binding{}, session.ErrInvalid
		}
		used, x := h.store.NativeUsed(ctx, h.adapter.Engine(), "jjremote-codex", id)
		if x != nil {
			return agent.Binding{}, x
		}
		if used {
			return agent.Binding{}, session.ErrConflict
		}
		native, e = h.adapter.Attach(ctx, id, cwd)
	default:
		return agent.Binding{}, session.ErrInvalid
	}
	if e != nil {
		return agent.Binding{}, e
	}
	return h.store.RegisterAgent(ctx, sid, label, native)
}
func (h *Hub) History(ctx context.Context, sid, bid, cursor string) (agent.HistoryPage, error) {
	b, e := h.store.Agent(ctx, sid, bid)
	if e != nil {
		return agent.HistoryPage{}, e
	}
	return h.adapter.History(ctx, b.NativeBinding, cursor, "")
}
func (h *Hub) Send(ctx context.Context, sid, bid, rid, text string) (agent.Request, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return agent.Request{}, false, agent.ErrUnavailable
	}
	b, e := h.store.Agent(ctx, sid, bid)
	if e != nil {
		return agent.Request{}, false, e
	}
	req, fresh, e := h.store.BeginAgentRequest(ctx, sid, bid, rid, text)
	if e != nil || !fresh {
		return req, fresh, e
	}
	h.wg.Add(1)
	go func() { defer h.wg.Done(); h.run(b, req) }()
	return req, true, nil
}
func (h *Hub) change(b agent.Binding, rid, turn, status, kind, delta, reply, detail string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return h.store.UpdateAgentTurn(ctx, b, rid, turn, status, kind, delta, reply, detail)
}
func (h *Hub) uncertain(b agent.Binding, rid, turn string) {
	_ = h.change(b, rid, turn, "uncertain", "agent.request.uncertain", "", "", "native outcome unconfirmed; resume history before new input; never replayed")
}
func (h *Hub) run(b agent.Binding, req agent.Request) {
	ctx, cancel := context.WithTimeout(h.ctx, 4*time.Minute)
	defer cancel()
	turn, events, detach, e := h.adapter.Start(ctx, b.NativeBinding, req.ID, req.Input)
	if e != nil {
		if errors.Is(e, agent.ErrUncertain) {
			h.uncertain(b, req.ID, turn)
			return
		}
		detail := "native turn was not started"
		if errors.Is(e, agent.ErrBusy) {
			detail = "native thread busy; input not sent"
		}
		_ = h.change(b, req.ID, "", "failed", "agent.request.failed", "", "", detail)
		return
	}
	defer detach()
	if h.change(b, req.ID, turn, "running", "agent.turn.started", "", "", "") != nil {
		h.uncertain(b, req.ID, turn)
		return
	}
	for ev := range events {
		if ev.ThreadID != b.ThreadID || ev.TurnID != turn {
			continue
		}
		switch ev.Kind {
		case "delta":
			if h.change(b, req.ID, turn, "", "agent.message.delta", ev.Delta, "", "") != nil {
				h.uncertain(b, req.ID, turn)
				return
			}
		case "item":
			// Only a final assistant message may replace the streamed preview;
			// raw tool arguments/output/chain of thought are never persisted here.
			if h.change(b, req.ID, turn, "", "agent.item.completed", "", ev.Reply, ev.ItemType) != nil {
				h.uncertain(b, req.ID, turn)
				return
			}
		case "approval.denied":
			if h.change(b, req.ID, turn, "", "agent.approval.denied", "", "", "PR2 refuses native permission requests") != nil {
				h.uncertain(b, req.ID, turn)
				return
			}
		case "completed":
			if !terminal(ev.Status) {
				h.uncertain(b, req.ID, turn)
				return
			}
			// Native history proves this exact client request actually entered
			// the reported turn. A steered or foreign turn is not success.
			match, reply, x := h.findTurn(ctx, b, req, turn)
			if x != nil || !match {
				h.uncertain(b, req.ID, turn)
				return
			}
			if h.change(b, req.ID, turn, ev.Status, "agent.turn."+ev.Status, "", reply, "") != nil {
				h.uncertain(b, req.ID, turn)
			}
			return
		}
	}
	h.uncertain(b, req.ID, turn)
}
func terminal(v string) bool { return v == "completed" || v == "failed" || v == "interrupted" }
func (h *Hub) findTurn(ctx context.Context, b agent.Binding, req agent.Request, turn string) (bool, string, error) {
	cursor := ""
	match := false
	users := 0
	reply := ""
	for i := 0; i < 4; i++ {
		p, e := h.adapter.History(ctx, b.NativeBinding, cursor, turn)
		if e != nil {
			return false, "", e
		}
		for _, item := range p.Items {
			if item.TurnID != turn {
				return false, "", agent.ErrIdentity
			}
			if item.Type == "userMessage" {
				users++
				if item.ClientID == req.ID && item.Text == req.Input {
					match = true
				}
			}
			if item.Type == "agentMessage" && reply == "" {
				reply = item.Text
			}
		}
		if p.NextCursor == "" {
			return match && users == 1, reply, nil
		}
		if p.NextCursor == cursor {
			return false, "", agent.ErrUncertain
		}
		cursor = p.NextCursor
	}
	return false, "", agent.ErrUncertain
}

// Resume verifies the exact same thread. If the prior transport outcome is
// ambiguous it may settle a terminal native turn through its persisted
// client ID, but never resubmits a prompt or creates a replacement.
func (h *Hub) Resume(ctx context.Context, sid, bid string) error {
	b, e := h.store.Agent(ctx, sid, bid)
	if e != nil {
		return e
	}
	req, e := h.store.ActiveRequest(ctx, sid, bid)
	if errors.Is(e, session.ErrNotFound) {
		return h.adapter.Ready(ctx, b.NativeBinding)
	}
	if e != nil {
		return e
	}
	if req.Status != "uncertain" {
		return agent.ErrBusy
	}
	if e = h.adapter.Ready(ctx, b.NativeBinding); e != nil {
		return e
	}
	turns, e := h.adapter.Turns(ctx, b.NativeBinding)
	if e != nil {
		return e
	}
	found := 0
	var turn, status, reply string
	for i, t := range turns {
		if req.NativeTurnID != "" && t.ID != req.NativeTurnID {
			continue
		}
		if i >= 20 && req.NativeTurnID == "" {
			break
		}
		if !terminal(t.Status) {
			continue
		}
		match, out, e := h.findTurn(ctx, b, req, t.ID)
		if e != nil {
			return e
		}
		if match {
			found++
			turn = t.ID
			status = t.Status
			reply = out
		}
	}
	if found != 1 {
		return agent.ErrUncertain
	}
	return h.change(b, req.ID, turn, status, "agent.turn.recovered", "", reply, "recovered native history without submitting another turn")
}
func (h *Hub) Interrupt(ctx context.Context, sid, bid, rid string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	b, e := h.store.Agent(ctx, sid, bid)
	if e != nil {
		return e
	}
	v, e := h.store.AgentRequest(ctx, sid, bid, rid)
	if e != nil {
		return e
	}
	if terminal(v.Status) {
		return nil
	}
	if v.ID != rid {
		return session.ErrConflict
	}
	if v.Status == "interrupting" {
		return nil
	}
	if v.Status != "running" || v.NativeTurnID == "" {
		return session.ErrConflict
	}
	if e = h.change(b, rid, v.NativeTurnID, "interrupting", "agent.interrupt.requested", "", "", ""); e != nil {
		return e
	}
	if e = h.adapter.Interrupt(ctx, b.NativeBinding, v.NativeTurnID); e != nil {
		h.uncertain(b, rid, v.NativeTurnID)
		return e
	}
	return nil
}
