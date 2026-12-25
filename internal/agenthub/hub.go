// Package agenthub joins the authorized Session store to a native Adapter.
package agenthub

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/session"
)

type Hub struct {
	store      *session.Store
	adapters   map[string]agent.Adapter
	workspaces string
	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	mu         sync.Mutex
	closed     bool
}

func New(s *session.Store, a agent.Adapter, workspaces string, others ...agent.Adapter) (*Hub, error) {
	if !filepath.IsAbs(workspaces) {
		return nil, agent.ErrIdentity
	}
	if e := privateDir(workspaces); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(context.Background())
	adapters := map[string]agent.Adapter{}
	for _, adapter := range append([]agent.Adapter{a}, others...) {
		if adapter == nil || adapters[adapter.Engine()] != nil || profileRef(adapter.Engine()) == "" {
			cancel()
			return nil, agent.ErrUnsupported
		}
		adapters[adapter.Engine()] = adapter
	}
	return &Hub{store: s, adapters: adapters, workspaces: workspaces, ctx: ctx, cancel: cancel}, nil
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
	for _, a := range h.adapters {
		a.Close()
	}
	h.mu.Unlock()
	h.wg.Wait()
}

// CloseVerified is used by the local controlled handoff source. The caller
// still holds the same data-directory lock; no release proof is written unless
// every configured native process is known to have exited.
func (h *Hub) CloseVerified() error {
	h.mu.Lock()
	h.closed = true
	h.cancel()
	var problem error
	for _, a := range h.adapters {
		if v, ok := a.(interface{ CloseVerified() error }); ok {
			problem = errors.Join(problem, v.CloseVerified())
		} else {
			a.Close()
			problem = errors.Join(problem, agent.ErrUnsupported)
		}
	}
	h.mu.Unlock()
	h.wg.Wait()
	return problem
}
func profileRef(engine string) string {
	switch engine {
	case "codex":
		return "jjremote-codex"
	case "claude":
		return "jjremote-claude"
	case "opencode":
		return "jjremote-opencode"
	}
	return ""
}
func (h *Hub) Engines() []string {
	list := make([]string, 0, len(h.adapters))
	for k := range h.adapters {
		list = append(list, k)
	}
	sort.Strings(list)
	return list
}
func (h *Hub) adapterFor(b agent.NativeBinding) (agent.Adapter, error) {
	a := h.adapters[b.Engine]
	if a == nil || b.ProfileRef != profileRef(b.Engine) {
		return nil, agent.ErrUnavailable
	}
	return a, nil
}
func (h *Hub) Bind(ctx context.Context, sid, mode, id, label string, engines ...string) (agent.Binding, error) {
	// Serialize creation/attachment so the same native UUID cannot be bound twice.
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return agent.Binding{}, agent.ErrUnavailable
	}
	engine := "codex"
	if len(engines) > 0 && engines[0] != "" {
		engine = engines[0]
	}
	a := h.adapters[engine]
	if a == nil {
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
		native, e = a.Create(ctx, cwd)
	case "attach":
		if id == "" {
			return agent.Binding{}, session.ErrInvalid
		}
		used, x := h.store.NativeUsed(ctx, a.Engine(), profileRef(engine), id)
		if x != nil {
			return agent.Binding{}, x
		}
		if used {
			return agent.Binding{}, session.ErrConflict
		}
		native, e = a.Attach(ctx, id, cwd)
	default:
		return agent.Binding{}, session.ErrInvalid
	}
	if e != nil {
		return agent.Binding{}, e
	}
	if native.Engine != engine || native.ProfileRef != profileRef(engine) {
		return agent.Binding{}, agent.ErrIdentity
	}
	if strings.TrimSpace(label) == "" {
		if engine == "claude" {
			label = "Claude Code native"
		} else if engine == "opencode" {
			label = "OpenCode native"
		} else {
			label = "Codex native"
		}
	}
	return h.store.RegisterAgent(ctx, sid, label, native)
}
func (h *Hub) History(ctx context.Context, sid, bid, cursor string) (agent.HistoryPage, error) {
	b, e := h.store.Agent(ctx, sid, bid)
	if e != nil {
		return agent.HistoryPage{}, e
	}
	a, e := h.adapterFor(b.NativeBinding)
	if e != nil {
		return agent.HistoryPage{}, e
	}
	return a.History(ctx, b.NativeBinding, cursor, "")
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
	a, e := h.adapterFor(b.NativeBinding)
	if e != nil {
		return agent.Request{}, false, e
	}
	req, fresh, e := h.store.BeginAgentRequest(ctx, sid, bid, rid, text)
	if e != nil || !fresh {
		return req, fresh, e
	}
	h.wg.Add(1)
	go func() { defer h.wg.Done(); h.run(a, b, req) }()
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
func (h *Hub) run(a agent.Adapter, b agent.Binding, req agent.Request) {
	ctx, cancel := context.WithTimeout(h.ctx, 4*time.Minute)
	defer cancel()
	turn, events, detach, e := a.Start(ctx, b.NativeBinding, req.ID, req.Input)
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
			if h.change(b, req.ID, turn, "", "agent.approval.denied", "", "", "Native adapter refuses permission requests") != nil {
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
	a, e := h.adapterFor(b.NativeBinding)
	if e != nil {
		return false, "", e
	}
	cursor := ""
	match := false
	users := 0
	reply := ""
	for i := 0; i < 4; i++ {
		p, e := a.History(ctx, b.NativeBinding, cursor, turn)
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
	a, e := h.adapterFor(b.NativeBinding)
	if e != nil {
		return e
	}
	req, e := h.store.ActiveRequest(ctx, sid, bid)
	if errors.Is(e, session.ErrNotFound) {
		return a.Ready(ctx, b.NativeBinding)
	}
	if e != nil {
		return e
	}
	if req.Status != "uncertain" {
		return agent.ErrBusy
	}
	if e = a.Ready(ctx, b.NativeBinding); e != nil {
		return e
	}
	turns, e := a.Turns(ctx, b.NativeBinding)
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
	a, e := h.adapterFor(b.NativeBinding)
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
	// The native transport may lose the completion acknowledgement after the
	// interrupt was accepted. A retry must not send it again or claim completion.
	if v.Status == "uncertain" && v.NativeTurnID != "" {
		requested, err := h.store.InterruptRequested(ctx, b, rid, v.NativeTurnID)
		if err != nil {
			return err
		}
		if requested {
			return nil
		}
	}
	if v.Status != "running" || v.NativeTurnID == "" {
		return session.ErrConflict
	}
	if e = h.change(b, rid, v.NativeTurnID, "interrupting", "agent.interrupt.requested", "", "", ""); e != nil {
		// The native turn can complete between the read and transaction.
		if e == session.ErrConflict {
			current, err := h.store.AgentRequest(ctx, sid, bid, rid)
			if err == nil && terminal(current.Status) {
				return nil
			}
		}
		return e
	}
	if e = a.Interrupt(ctx, b.NativeBinding, v.NativeTurnID); e != nil {
		h.uncertain(b, rid, v.NativeTurnID)
		return e
	}
	return nil
}
