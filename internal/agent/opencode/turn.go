package opencode

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jiejhong/JJRemote/internal/agent"
)

type tracker struct {
	session, cwd, message, prompt, turn string
	sequence                            int64
	enqueued, executing, delivered      bool
	model                               model
}
type eventData struct {
	SessionID, InboxID, AssistantMessageID, Agent string
	Model                                         model
	Item                                          input
	Delta, Text, Content                          json.RawMessage
	Ordinal                                       *int
}

func (t *tracker) step(e event) (eventData, bool, error) {
	var d eventData
	if !strings.HasPrefix(e.Kind, "session.") {
		return d, false, nil
	}
	var scope struct{ SessionID string }
	if json.Unmarshal(e.Data, &scope) != nil {
		return d, false, agent.ErrIdentity
	}
	if scope.SessionID != t.session && (e.Durable == nil || e.Durable.AggregateID != t.session) {
		return d, false, nil
	}
	if scope.SessionID != t.session || (e.Location != nil && (!samePath(e.Location.Directory, t.cwd) || e.Location.WorkspaceID != "")) {
		return d, false, agent.ErrIdentity
	}
	if json.Unmarshal(e.Data, &d) != nil {
		return d, false, agent.ErrIdentity
	}
	if e.Durable != nil {
		if e.Durable.AggregateID != t.session || e.Durable.Seq <= t.sequence {
			return d, false, agent.ErrIdentity
		}
		t.sequence = e.Durable.Seq
	}
	switch e.Kind {
	case "session.inbox.enqueued":
		if e.Durable == nil || t.enqueued || d.InboxID != t.message || !d.Item.matches(t.prompt) {
			return d, false, agent.ErrIdentity
		}
		t.enqueued = true
	case "session.execution.started":
		if e.Durable == nil || !t.enqueued || t.executing {
			return d, false, agent.ErrIdentity
		}
		t.executing = true
	case "session.inbox.delivered":
		if e.Durable == nil || !t.executing || t.delivered || d.InboxID != t.message {
			return d, false, agent.ErrIdentity
		}
		t.delivered = true
	case "session.step.started":
		if e.Durable == nil || !t.delivered || t.turn != "" || !validMessage(d.AssistantMessageID) || d.Agent != agentName || d.Model != t.model {
			return d, false, agent.ErrIdentity
		}
		t.turn = d.AssistantMessageID
	case "session.execution.succeeded", "session.execution.failed", "session.execution.interrupted":
		if e.Durable == nil || t.turn == "" {
			return d, false, agent.ErrUncertain
		}
	case "session.inbox.cancelled", "session.step.failed":
		if t.turn == "" {
			return d, false, agent.ErrUncertain
		}
	default:
		if strings.HasPrefix(e.Kind, "session.tool.") || strings.HasPrefix(e.Kind, "session.shell.") || strings.HasPrefix(e.Kind, "session.revert.") || e.Kind == "session.skill.activated" || e.Kind == "session.permissions" || e.Kind == "session.moved" || e.Kind == "session.agent.selected" || e.Kind == "session.model.selected" || e.Kind == "session.inbox.delivery.changed" {
			return d, false, agent.ErrIdentity
		}
	}
	return d, true, nil
}
func (a *Adapter) Start(ctx context.Context, b agent.NativeBinding, rid, text string) (string, <-chan agent.Event, func(), error) {
	if !ridRE.MatchString(rid) {
		return "", nil, nil, agent.ErrIdentity
	}
	s, e := a.ready(ctx, b)
	if e != nil {
		return "", nil, nil, e
	}
	// Serialize admission/interrupt per native session independent of DB.
	a.mu.Lock()
	if a.closed || a.active[b.ThreadID] != "" {
		a.mu.Unlock()
		return "", nil, nil, agent.ErrBusy
	}
	a.active[b.ThreadID] = "pending"
	a.mu.Unlock()
	clear := func() { a.mu.Lock(); delete(a.active, b.ThreadID); a.mu.Unlock() }
	st, e := s.subscribe(ctx)
	if e != nil {
		clear()
		return "", nil, nil, e
	}
	closeAll := func() { st.close(); clear() }
	mid := messageID(rid)
	if e = a.idle(ctx, s, b.ThreadID, mid); e != nil {
		closeAll()
		return "", nil, nil, e
	}
	var admission struct{ Data inboxItem }
	// Any failure after POST admission is ambiguous; never resubmit.
	e = s.json(ctx, "POST", "/api/session/"+b.ThreadID+"/prompt", map[string]any{"id": mid, "text": text, "delivery": "queue", "resume": true}, &admission)

	if e != nil || admission.Data.ID != mid || admission.Data.SessionID != b.ThreadID || !admission.Data.input.matches(text) {
		closeAll()
		return "", nil, nil, agent.ErrUncertain
	}
	t := &tracker{session: b.ThreadID, cwd: b.Cwd, message: mid, prompt: text, sequence: -1, model: a.nativeModel()}
	for t.turn == "" {
		ev, e := st.next()
		if e != nil {
			closeAll()
			return "", nil, nil, agent.ErrUncertain
		}

		_, _, e = t.step(ev)

		if e != nil {
			closeAll()
			return "", nil, nil, agent.ErrUncertain
		}
	}
	turn := t.turn
	a.mu.Lock()
	a.active[b.ThreadID] = turn
	a.mu.Unlock()
	out := make(chan agent.Event, 64)
	send := func(v agent.Event) bool {
		v.ThreadID = b.ThreadID
		v.TurnID = turn
		select {
		case out <- v:
			return true
		case <-ctx.Done():
			return false
		}
	}
	// SSE text events are scoped to the exact assistant step. Never expose
	// reasoning, tool payloads or events from neighboring sessions.
	go func() {
		defer close(out)
		defer closeAll()
		ordinal := -1
		var block strings.Builder
		ended := true
		total := 0
		for {
			ev, e := st.next()
			if e != nil {
				return
			}
			d, match, e := t.step(ev)
			if e != nil {
				return
			}
			if !match {
				continue
			}
			switch ev.Kind {
			case "session.text.started":
				if d.AssistantMessageID != turn || !ended || d.Ordinal == nil || *d.Ordinal != ordinal+1 {
					return
				}
				ordinal = *d.Ordinal
				block.Reset()
				ended = false
			case "session.text.delta":
				var delta string
				if d.AssistantMessageID != turn || ended || d.Ordinal == nil || *d.Ordinal != ordinal || json.Unmarshal(d.Delta, &delta) != nil || total+len(delta) > 64<<10 {
					return
				}
				block.WriteString(delta)
				total += len(delta)
				if delta != "" && !send(agent.Event{Kind: "delta", Delta: delta, ItemID: turn, ItemType: "agentMessage"}) {
					return
				}
			case "session.text.ended":
				var full string
				if d.AssistantMessageID != turn || ended || d.Ordinal == nil || *d.Ordinal != ordinal || json.Unmarshal(d.Text, &full) != nil || full != block.String() {
					return
				}
				ended = true
			case "session.execution.succeeded", "session.execution.failed", "session.execution.interrupted":
				status := map[string]string{"session.execution.succeeded": "completed", "session.execution.failed": "failed", "session.execution.interrupted": "interrupted"}[ev.Kind]
				// Never claim completion until the native durable projection confirms it.
				check, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				for {
					rows, e := a.messages(check, s, b.ThreadID)
					if e == nil {
						groups, e := a.project(rows)
						if e == nil {
							for _, g := range groups {
								if g.turn.ID == turn && g.turn.Status == status {
									_ = send(agent.Event{Kind: "completed", Status: status})
									return
								}
							}
						}
					}
					select {
					case <-check.Done():
						return
					case <-time.After(150 * time.Millisecond):
					}
				}
			}
		}
	}()
	return turn, out, st.close, nil
}
func (a *Adapter) Interrupt(ctx context.Context, b agent.NativeBinding, turn string) error {
	if !validMessage(turn) {
		return agent.ErrIdentity
	}
	a.mu.Lock()
	active := a.active[b.ThreadID]
	a.mu.Unlock()
	if active != turn {
		return agent.ErrIdentity
	}
	s, e := a.ready(ctx, b)
	if e != nil {
		return e
	}
	return s.json(ctx, "POST", "/api/session/"+b.ThreadID+"/interrupt", nil, nil)
}
