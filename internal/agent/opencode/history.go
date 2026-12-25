package opencode

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/jiejhong/JJRemote/internal/agent"
)

type textPayload struct {
	Text                  string
	Files, Agents, Skills []json.RawMessage
}

func (p textPayload) pure() bool { return len(p.Files)+len(p.Agents)+len(p.Skills) == 0 }

type input struct {
	Type, Delivery string
	Payload        textPayload
}

func (i input) matches(text string) bool {
	return i.Type == "user" && i.Delivery == "queue" && i.Payload.pure() && i.Payload.Text == text
}

type inboxItem struct {
	ID, SessionID string
	input
}
type message struct {
	ID, Type, Agent, Finish, Outcome string
	textPayload
	Model   model
	Error   json.RawMessage
	Time    struct{ Completed int64 }
	Content []struct{ Type, Text string }
}

func messageID(rid string) string { return "msg_jjr_" + rid }
func clientID(id string) string {
	v := strings.TrimPrefix(id, "msg_jjr_")
	if v != id && ridRE.MatchString(v) {
		return v
	}
	return ""
}
func (a *Adapter) idle(ctx context.Context, s *server, id, message string) error {
	var active struct{ Data map[string]json.RawMessage }
	if e := s.json(ctx, "GET", "/api/session/active", nil, &active); e != nil {
		return e
	}
	var inbox struct{ Data []inboxItem }
	if e := s.json(ctx, "GET", "/api/session/"+id+"/inbox", nil, &inbox); e != nil {
		return e
	}
	if active.Data == nil || active.Data[id] != nil || inbox.Data == nil || len(inbox.Data) != 0 {
		return agent.ErrBusy
	}
	if message != "" {
		var x struct{ Data struct{ ID string } }
		e := s.json(ctx, "GET", "/api/session/"+id+"/message/"+message, nil, &x)
		if e == nil {
			return agent.ErrUncertain
		}
		if e != agent.ErrIdentity {
			return e
		}
	}
	return nil
}

// Server pages use an opaque cursor. Materialize a bounded projection from the
// newest end; never treat an incomplete user/assistant/idle group as terminal.
func (a *Adapter) messages(ctx context.Context, s *server, id string) ([]message, error) {
	query := url.Values{"order": {"desc"}, "limit": {"24"}}
	seen := map[string]bool{}
	list := []message{}
	for i := 0; i < 20; i++ {
		var x struct {
			Data   []message
			Cursor struct{ Next string }
		}
		if e := s.json(ctx, "GET", "/api/session/"+id+"/message?"+query.Encode(), nil, &x); e != nil {
			return nil, e
		}
		if x.Data == nil {
			return nil, agent.ErrUnsupported
		}
		for _, m := range x.Data {
			if !validMessage(m.ID) || seen[m.ID] {
				return nil, agent.ErrIdentity
			}
			seen[m.ID] = true
			list = append(list, m)
		}
		if x.Cursor.Next == "" {
			slices.Reverse(list)
			return list, nil
		}
		if query.Get("cursor") == x.Cursor.Next {
			return nil, agent.ErrUncertain
		}
		query = url.Values{"cursor": {x.Cursor.Next}, "limit": {"24"}}
	}
	return nil, agent.ErrUncertain
}

type projected struct {
	turn  agent.Turn
	items []agent.Item
}

func (a *Adapter) project(rows []message) ([]projected, error) {
	out := []projected{}
	// Session projection stores a user, assistant step, and durable idle marker.
	// Only an exact single step and native status may be reconciled.
	for i := 0; i < len(rows); {
		user := rows[i]
		if user.Type != "user" || !user.pure() {
			return nil, agent.ErrIdentity
		}
		i++
		if i >= len(rows) {
			break
		}
		assistant := rows[i]
		if assistant.Type != "assistant" || assistant.Agent != agentName || assistant.Model != a.nativeModel() {
			return nil, agent.ErrIdentity
		}
		i++
		status := "running"
		var reply strings.Builder
		for _, c := range assistant.Content {
			switch c.Type {
			case "text":
				if reply.Len()+len(c.Text) > 64<<10 {
					return nil, agent.ErrUnsupported
				}
				reply.WriteString(c.Text)
			case "reasoning":
			default:
				return nil, agent.ErrIdentity
			}
		}
		if i < len(rows) && rows[i].Type == "idle" {
			idle := rows[i]
			i++
			switch idle.Outcome {
			case "succeeded":
				if assistant.Time.Completed > 0 && assistant.Finish == "stop" && (len(assistant.Error) == 0 || string(assistant.Error) == "null") {
					status = "completed"
				} else {
					return nil, agent.ErrUncertain
				}
			case "failed":
				status = "failed"
			case "interrupted":
				status = "interrupted"
			default:
				return nil, agent.ErrUncertain
			}
		}
		out = append(out, projected{agent.Turn{ID: assistant.ID, Status: status}, []agent.Item{
			{ID: assistant.ID, TurnID: assistant.ID, Type: "agentMessage", Text: reply.String()},
			{ID: user.ID, TurnID: assistant.ID, Type: "userMessage", ClientID: clientID(user.ID), Text: user.Text},
		}})
		if status == "running" && i < len(rows) {
			return nil, agent.ErrIdentity
		}
	}
	slices.Reverse(out)
	return out, nil
}
func (a *Adapter) projection(ctx context.Context, b agent.NativeBinding) ([]projected, error) {
	s, e := a.ready(ctx, b)
	if e != nil {
		return nil, e
	}
	m, e := a.messages(ctx, s, b.ThreadID)
	if e != nil {
		return nil, e
	}
	return a.project(m)
}
func (a *Adapter) History(ctx context.Context, b agent.NativeBinding, cursor, turn string) (agent.HistoryPage, error) {
	groups, e := a.projection(ctx, b)
	if e != nil {
		return agent.HistoryPage{}, e
	}
	return a.historyGroups(groups, cursor, turn)
}
func (a *Adapter) ObserveHistory(ctx context.Context, b agent.NativeBinding, cursor string) (agent.HistoryPage, error) {
	n, e := a.Inspect(ctx, b.ThreadID, b.Cwd)
	if e != nil || n.NativeBinding != b {
		return agent.HistoryPage{}, agent.ErrIdentity
	}
	s, e := a.get(ctx)
	if e != nil {
		return agent.HistoryPage{}, e
	}
	messages, e := a.messages(ctx, s, b.ThreadID)
	if e != nil {
		return agent.HistoryPage{}, e
	}
	groups, e := a.project(messages)
	if e != nil {
		return agent.HistoryPage{}, e
	}
	return a.historyGroups(groups, cursor, "")
}
func (a *Adapter) historyGroups(groups []projected, cursor, turn string) (agent.HistoryPage, error) {
	p := agent.HistoryPage{Items: []agent.Item{}}
	if turn != "" {
		if cursor != "" {
			return p, agent.ErrIdentity
		}
		for _, g := range groups {
			if g.turn.ID == turn {
				p.Items = g.items
				return p, nil
			}
		}
		return p, agent.ErrIdentity
	}
	start := 0
	if cursor != "" {
		// Cursor uses the final native assistant ID, so new messages cannot shift
		// the boundary and silently duplicate older history.
		if !validMessage(cursor) {
			return p, agent.ErrIdentity
		}
		found := false
		for i, g := range groups {
			if g.turn.ID == cursor {
				start = i + 1
				found = true
				break
			}
		}
		if !found {
			return p, agent.ErrIdentity
		}
	}
	end := min(start+12, len(groups))
	for _, g := range groups[start:end] {
		p.Items = append(p.Items, g.items...)
	}
	if end < len(groups) {
		p.NextCursor = groups[end-1].turn.ID
	}
	return p, nil
}
func (a *Adapter) Turns(ctx context.Context, b agent.NativeBinding) ([]agent.Turn, error) {
	groups, e := a.projection(ctx, b)
	if e != nil {
		return nil, e
	}
	out := []agent.Turn{}
	for _, g := range groups {
		out = append(out, g.turn)
	}
	return out, nil
}
