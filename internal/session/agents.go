package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jiejhong/JJRemote/internal/agent"
)

const agentSchema = `
CREATE TABLE IF NOT EXISTS agent_bindings(id TEXT PRIMARY KEY,session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,panel_id TEXT NOT NULL UNIQUE REFERENCES panels(id) ON DELETE CASCADE,engine TEXT NOT NULL,native_thread_id TEXT NOT NULL,cwd TEXT NOT NULL,profile_ref TEXT NOT NULL,cli_version TEXT NOT NULL,UNIQUE(engine,profile_ref,native_thread_id));
CREATE INDEX IF NOT EXISTS agent_session ON agent_bindings(session_id,id);
CREATE TABLE IF NOT EXISTS agent_requests(binding_id TEXT NOT NULL REFERENCES agent_bindings(id) ON DELETE CASCADE,id TEXT NOT NULL,input TEXT NOT NULL,native_turn_id TEXT NOT NULL DEFAULT '',status TEXT NOT NULL,output TEXT NOT NULL DEFAULT '',detail TEXT NOT NULL DEFAULT '',created_at TEXT NOT NULL,PRIMARY KEY(binding_id,id));
CREATE UNIQUE INDEX IF NOT EXISTS agent_one_active ON agent_requests(binding_id) WHERE status IN ('starting','running','interrupting','uncertain');
PRAGMA user_version=2;`
const agentCols = "id,session_id,panel_id,engine,native_thread_id,cwd,profile_ref,cli_version"
const reqCols = "id,binding_id,input,native_turn_id,status,output,detail"

var requestID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

func scanAgent(row scanner) (agent.Binding, error) {
	var v agent.Binding
	e := row.Scan(&v.ID, &v.SessionID, &v.PanelID, &v.Engine, &v.ThreadID, &v.Cwd, &v.ProfileRef, &v.CLIVersion)
	v.Requests = []agent.Request{}
	return v, missing(e)
}
func scanRequest(row scanner) (agent.Request, error) {
	var v agent.Request
	e := row.Scan(&v.ID, &v.BindingID, &v.Input, &v.NativeTurnID, &v.Status, &v.Output, &v.Detail)
	return v, missing(e)
}
func (s *Store) NativeUsed(ctx context.Context, engine, profile, id string) (bool, error) {
	var count int
	e := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_bindings WHERE engine=? AND profile_ref=? AND native_thread_id=?", engine, profile, id).Scan(&count)
	return count > 0, e
}
func (s *Store) RegisterAgent(ctx context.Context, sid, label string, b agent.NativeBinding) (agent.Binding, error) {
	entry, ok := s.registry.Find("agent.chat")
	if !ok {
		return agent.Binding{}, ErrUnsupported
	}
	cfg, e := entry.Validate(json.RawMessage(marshalLabel(label)))
	if e != nil {
		return agent.Binding{}, ErrInvalid
	}
	if ((b.Engine != "codex" || b.ProfileRef != "jjremote-codex") && (b.Engine != "opencode" || b.ProfileRef != "jjremote-opencode") && (b.Engine != "claude" || b.ProfileRef != "jjremote-claude")) || b.ThreadID == "" || b.Cwd == "" || b.CLIVersion == "" {
		return agent.Binding{}, ErrInvalid
	}
	id, e := identifier()
	if e != nil {
		return agent.Binding{}, e
	}
	pid, e := identifier()
	if e != nil {
		return agent.Binding{}, e
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return agent.Binding{}, e
	}
	defer tx.Rollback()
	if e = sessionExists(ctx, tx, sid); e != nil {
		return agent.Binding{}, e
	}
	var n, pos int
	if e = tx.QueryRowContext(ctx, "SELECT COUNT(*),COALESCE(MAX(position),-1)+1 FROM panels WHERE session_id=?", sid).Scan(&n, &pos); e != nil {
		return agent.Binding{}, e
	}
	if n >= MaxPanels {
		return agent.Binding{}, ErrConflict
	}
	if e = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_bindings WHERE engine=? AND profile_ref=? AND native_thread_id=?", b.Engine, b.ProfileRef, b.ThreadID).Scan(&n); e != nil {
		return agent.Binding{}, e
	}
	if n > 0 {
		return agent.Binding{}, ErrConflict
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO panels("+panelCols+") VALUES(?,?,?,?,?,?,?,?)", pid, sid, "agent.chat", entry.Manifest.Version, string(cfg), pos, 0, ""); e != nil {
		return agent.Binding{}, e
	}
	x := agent.Binding{ID: id, SessionID: sid, PanelID: pid, NativeBinding: b, Requests: []agent.Request{}}
	if _, e = tx.ExecContext(ctx, "INSERT INTO agent_bindings("+agentCols+") VALUES(?,?,?,?,?,?,?,?)", id, sid, pid, b.Engine, b.ThreadID, b.Cwd, b.ProfileRef, b.CLIVersion); e != nil {
		return agent.Binding{}, e
	}
	if e = event(ctx, tx, sid, "agent.bound", pid, map[string]any{"bindingId": id, "nativeThreadId": b.ThreadID, "engine": b.Engine, "binding": x, "panel": Panel{ID: pid, SessionID: sid, PluginID: "agent.chat", PluginVersion: entry.Manifest.Version, Config: cfg, Position: pos}}); e != nil {
		return agent.Binding{}, e
	}
	return x, tx.Commit()
}
func marshalLabel(s string) []byte {
	if strings.TrimSpace(s) == "" {
		return []byte("{}")
	}
	b, _ := json.Marshal(map[string]string{"label": s})
	return b
}
func (s *Store) Agent(ctx context.Context, sid, id string) (agent.Binding, error) {
	if !checkID(sid) || !checkID(id) {
		return agent.Binding{}, ErrNotFound
	}
	return scanAgent(s.db.QueryRowContext(ctx, "SELECT "+agentCols+" FROM agent_bindings WHERE session_id=? AND id=?", sid, id))
}
func listAgents(ctx context.Context, tx *sql.Tx, sid string) ([]agent.Binding, error) {
	rows, e := tx.QueryContext(ctx, "SELECT "+agentCols+" FROM agent_bindings WHERE session_id=? ORDER BY id", sid)
	if e != nil {
		return nil, e
	}
	out := []agent.Binding{}
	for rows.Next() {
		a, e := scanAgent(rows)
		if e != nil {
			rows.Close()
			return nil, e
		}
		out = append(out, a)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	for i := range out {
		// Most recent 20 are a bounded workbench projection; native history
		// is separately paginated and remains the authoritative conversation.
		rows, e = tx.QueryContext(ctx, "SELECT "+reqCols+" FROM agent_requests WHERE binding_id=? ORDER BY created_at DESC,id DESC LIMIT 20", out[i].ID)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			v, e := scanRequest(rows)
			if e != nil {
				rows.Close()
				return nil, e
			}
			out[i].Requests = append(out[i].Requests, v)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, e
		}
		for j, k := 0, len(out[i].Requests)-1; j < k; j, k = j+1, k-1 {
			out[i].Requests[j], out[i].Requests[k] = out[i].Requests[k], out[i].Requests[j]
		}
	}
	return out, nil
}
func (s *Store) BeginAgentRequest(ctx context.Context, sid, id, rid, input string) (agent.Request, bool, error) {
	if !checkID(sid) || !checkID(id) {
		return agent.Request{}, false, ErrNotFound
	}
	if !requestID.MatchString(rid) || strings.TrimSpace(input) == "" || !utf8.ValidString(input) || len(input) > 8192 {
		return agent.Request{}, false, ErrInvalid
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return agent.Request{}, false, e
	}
	defer tx.Rollback()
	b, e := scanAgent(tx.QueryRowContext(ctx, "SELECT "+agentCols+" FROM agent_bindings WHERE session_id=? AND id=?", sid, id))
	if e != nil {
		return agent.Request{}, false, e
	}
	var closed bool
	if e = tx.QueryRowContext(ctx, "SELECT closed FROM panels WHERE session_id=? AND id=?", sid, b.PanelID).Scan(&closed); e != nil {
		return agent.Request{}, false, missing(e)
	}
	old, e := scanRequest(tx.QueryRowContext(ctx, "SELECT "+reqCols+" FROM agent_requests WHERE binding_id=? AND id=?", id, rid))
	if e == nil {
		if old.Input != input {
			return agent.Request{}, false, ErrConflict
		}
		return old, false, tx.Commit()
	}
	if !errors.Is(e, ErrNotFound) {
		return agent.Request{}, false, e
	}
	if closed {
		return agent.Request{}, false, ErrConflict
	}
	var count int
	if e = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_requests WHERE binding_id=? AND status IN ('starting','running','interrupting','uncertain')", id).Scan(&count); e != nil {
		return agent.Request{}, false, e
	}
	if count != 0 {
		return agent.Request{}, false, ErrConflict
	}
	v := agent.Request{ID: rid, BindingID: id, Input: input, Status: "starting"}
	if _, e = tx.ExecContext(ctx, "INSERT INTO agent_requests("+reqCols+",created_at) VALUES(?,?,?,?,?,?,?,?)", rid, id, input, "", v.Status, "", "", now()); e != nil {
		return agent.Request{}, false, e
	}
	if e = event(ctx, tx, sid, "agent.request.accepted", b.PanelID, map[string]any{"bindingId": id, "requestId": rid, "request": v}); e != nil {
		return agent.Request{}, false, e
	}
	return v, true, tx.Commit()
}
func (s *Store) ActiveRequest(ctx context.Context, sid, id string) (agent.Request, error) {
	if _, e := s.Agent(ctx, sid, id); e != nil {
		return agent.Request{}, e
	}
	return scanRequest(s.db.QueryRowContext(ctx, "SELECT "+reqCols+" FROM agent_requests WHERE binding_id=? AND status IN ('starting','running','interrupting','uncertain')", id))
}

// UpdateAgentTurn writes one bounded local projection and same-transaction event.
// Event kinds are supplied by the trusted hub, not the browser.
func (s *Store) UpdateAgentTurn(ctx context.Context, b agent.Binding, rid, turn, status, kind, delta, reply, detail string) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	actual, e := scanAgent(tx.QueryRowContext(ctx, "SELECT "+agentCols+" FROM agent_bindings WHERE session_id=? AND id=?", b.SessionID, b.ID))
	if e != nil {
		return e
	}
	if actual.PanelID != b.PanelID || actual.NativeBinding != b.NativeBinding {
		return ErrConflict
	}
	v, e := scanRequest(tx.QueryRowContext(ctx, "SELECT "+reqCols+" FROM agent_requests WHERE binding_id=? AND id=?", b.ID, rid))
	if e != nil {
		return e
	}
	// Never reopen an uncertain or completed native turn to issue a fresh
	// interrupt based on a stale running snapshot in the HTTP handler.
	if kind == "agent.interrupt.requested" && v.Status != "running" {
		return ErrConflict
	}
	switch v.Status {
	case "starting", "running", "interrupting", "uncertain":
	default:
		return ErrConflict
	}
	if v.NativeTurnID != "" && turn != "" && v.NativeTurnID != turn {
		return ErrConflict
	}
	if turn == "" {
		turn = v.NativeTurnID
	}
	if status == "" {
		status = v.Status
	}
	switch status {
	case "starting", "running", "interrupting", "completed", "failed", "interrupted", "uncertain":
	default:
		return ErrInvalid
	}
	output := v.Output + delta
	if reply != "" {
		output = reply
	}
	if v.Detail == "PR2 refuses native permission requests" && kind != "agent.request.uncertain" {
		detail = v.Detail
	}
	output = bounded(output, 65536)
	detail = bounded(detail, 256)
	if _, e = tx.ExecContext(ctx, "UPDATE agent_requests SET native_turn_id=?,status=?,output=?,detail=? WHERE binding_id=? AND id=?", turn, status, output, detail, b.ID, rid); e != nil {
		return e
	}
	patch := map[string]any{"bindingId": b.ID, "requestId": rid, "nativeTurnId": turn, "status": status, "detail": detail, "delta": bounded(delta, 4096)}
	if strings.HasPrefix(output, v.Output) {
		patch["appendOutput"] = strings.TrimPrefix(output, v.Output)
	} else {
		patch["replaceOutput"] = output
	}
	if e = event(ctx, tx, b.SessionID, kind, b.PanelID, patch); e != nil {
		return e
	}
	return tx.Commit()
}
func bounded(v string, n int) string {
	if len(v) <= n {
		return v
	}
	for n > 0 && v[n]&0xc0 == 0x80 {
		n--
	}
	return v[:n]
}

// MarkInterruptedByRestart never replays unfinished requests.
func (s *Store) MarkInterruptedByRestart(ctx context.Context) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	rows, e := tx.QueryContext(ctx, "SELECT b.session_id,b.panel_id,r.binding_id,r.id,r.native_turn_id FROM agent_requests r JOIN agent_bindings b ON b.id=r.binding_id WHERE r.status IN ('starting','running','interrupting')")
	if e != nil {
		return e
	}
	type item struct{ sid, pid, bid, rid, turn string }
	var pending []item
	for rows.Next() {
		var x item
		if e = rows.Scan(&x.sid, &x.pid, &x.bid, &x.rid, &x.turn); e != nil {
			rows.Close()
			return e
		}
		pending = append(pending, x)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, x := range pending {
		if _, e = tx.ExecContext(ctx, "UPDATE agent_requests SET status='uncertain',detail='gateway restarted; inspect native history; not replayed' WHERE binding_id=? AND id=?", x.bid, x.rid); e != nil {
			return e
		}
		if e = event(ctx, tx, x.sid, "agent.request.uncertain", x.pid, map[string]any{"bindingId": x.bid, "requestId": x.rid, "nativeTurnId": x.turn, "status": "uncertain", "detail": "gateway restarted; inspect native history; not replayed", "appendOutput": ""}); e != nil {
			return e
		}
	}
	return tx.Commit()
}

func (s *Store) AgentRequest(ctx context.Context, sid, bid, rid string) (agent.Request, error) {
	if _, e := s.Agent(ctx, sid, bid); e != nil {
		return agent.Request{}, e
	}
	return scanRequest(s.db.QueryRowContext(ctx, "SELECT "+reqCols+" FROM agent_requests WHERE binding_id=? AND id=?", bid, rid))
}

// InterruptRequested identifies an accepted interrupt by its exact durable
// identity, even when the native completion outcome subsequently became unknown.
func (s *Store) InterruptRequested(ctx context.Context, b agent.Binding, rid, turn string) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events
 WHERE session_id=? AND instance_id=? AND type='agent.interrupt.requested'
 AND json_extract(payload,'$.bindingId')=? AND json_extract(payload,'$.requestId')=?
 AND json_extract(payload,'$.nativeTurnId')=?)`, b.SessionID, b.PanelID, b.ID, rid, turn).Scan(&found)
	return found, err
}
