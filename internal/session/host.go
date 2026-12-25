package session

import (
	"context"
	"database/sql"
	"github.com/jiejhong/JJRemote/internal/agent"
)

const hostSchema = `
CREATE TABLE IF NOT EXISTS native_fences(identity TEXT PRIMARY KEY,fence INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS native_control_audit(seq INTEGER PRIMARY KEY AUTOINCREMENT,utc TEXT NOT NULL,host_id TEXT NOT NULL,engine TEXT NOT NULL,profile_scope TEXT NOT NULL,native_id TEXT NOT NULL,user_id TEXT NOT NULL,mode TEXT NOT NULL,fence INTEGER NOT NULL,request_id TEXT NOT NULL,action TEXT NOT NULL,result TEXT NOT NULL);
PRAGMA user_version=4;`

type ControlAudit struct {
	HostID, Engine, Scope, NativeID, UserID, Mode, RequestID, Action, Result string
	Fence                                                                    int64
}

func (s *Store) NextFence(ctx context.Context, key string) (int64, error) {
	var n int64
	e := s.db.QueryRowContext(ctx, "INSERT INTO native_fences(identity,fence) VALUES(?,1) ON CONFLICT(identity) DO UPDATE SET fence=fence+1 RETURNING fence", key).Scan(&n)
	return n, e
}
func (s *Store) ControlAudit(ctx context.Context, a ControlAudit) error {
	_, e := s.db.ExecContext(ctx, "INSERT INTO native_control_audit(utc,host_id,engine,profile_scope,native_id,user_id,mode,fence,request_id,action,result) VALUES(?,?,?,?,?,?,?,?,?,?,?)", now(), a.HostID, a.Engine, a.Scope, a.NativeID, a.UserID, a.Mode, a.Fence, a.RequestID, a.Action, a.Result)
	return e
}
func (s *Store) FindNativeBinding(ctx context.Context, engine, scope, id string) (agent.Binding, error) {
	return scanAgent(s.db.QueryRowContext(ctx, "SELECT "+agentCols+" FROM agent_bindings WHERE engine=? AND profile_ref=? AND native_thread_id=?", engine, scope, id))
}
func (s *Store) Bindings(ctx context.Context, engine string) ([]agent.Binding, error) {
	rows, e := s.db.QueryContext(ctx, "SELECT "+agentCols+" FROM agent_bindings WHERE engine=? ORDER BY id", engine)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []agent.Binding{}
	for rows.Next() {
		b, e := scanAgent(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

var _ = sql.ErrNoRows
