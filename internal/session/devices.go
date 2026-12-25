package session

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

const deviceSchema = `
CREATE TABLE IF NOT EXISTS device_states(panel_id TEXT PRIMARY KEY REFERENCES panels(id) ON DELETE CASCADE,session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,target_id TEXT NOT NULL,kind TEXT NOT NULL,status TEXT NOT NULL,mode TEXT NOT NULL,detail TEXT NOT NULL,log_seq INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS device_logs(panel_id TEXT NOT NULL REFERENCES device_states(panel_id) ON DELETE CASCADE,seq INTEGER NOT NULL,utc TEXT NOT NULL,mono_ns INTEGER NOT NULL,run_id TEXT NOT NULL,direction TEXT NOT NULL,data TEXT NOT NULL,request_id TEXT NOT NULL,PRIMARY KEY(panel_id,seq));
CREATE TABLE IF NOT EXISTS device_writes(panel_id TEXT NOT NULL REFERENCES device_states(panel_id) ON DELETE CASCADE,id TEXT NOT NULL,digest TEXT NOT NULL,status TEXT NOT NULL,PRIMARY KEY(panel_id,id));
PRAGMA user_version=3;`
const deviceCols = "panel_id,session_id,target_id,kind,status,mode,detail,log_seq"
const logCols = "seq,utc,mono_ns,run_id,direction,data,request_id"
const DeviceRetention = 2048

type DeviceState struct {
	PanelID   string      `json:"panelId"`
	SessionID string      `json:"sessionId"`
	TargetID  string      `json:"targetId"`
	Kind      string      `json:"kind"`
	Status    string      `json:"status"`
	Mode      string      `json:"mode"`
	Detail    string      `json:"detail"`
	LogSeq    int64       `json:"logSeq"`
	Logs      []DeviceLog `json:"logs"`
}
type DeviceLog struct {
	Seq       int64  `json:"seq"`
	UTC       string `json:"utc"`
	MonoNS    int64  `json:"monoNs"`
	RunID     string `json:"runId"`
	Direction string `json:"direction"`
	Data      string `json:"data"`
	RequestID string `json:"requestId,omitempty"`
}
type DeviceLogPage struct {
	Logs        []DeviceLog `json:"logs"`
	EarliestSeq int64       `json:"earliestSeq"`
	LatestSeq   int64       `json:"latestSeq"`
	HasMore     bool        `json:"hasMore"`
}
type DeviceReceipt struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func scanDevice(r scanner) (DeviceState, error) {
	var d DeviceState
	e := r.Scan(&d.PanelID, &d.SessionID, &d.TargetID, &d.Kind, &d.Status, &d.Mode, &d.Detail, &d.LogSeq)
	d.Logs = []DeviceLog{}
	return d, missing(e)
}
func scanLog(r scanner) (DeviceLog, error) {
	var l DeviceLog
	e := r.Scan(&l.Seq, &l.UTC, &l.MonoNS, &l.RunID, &l.Direction, &l.Data, &l.RequestID)
	return l, e
}
func (s *Store) Device(ctx context.Context, sid, pid string) (DeviceState, error) {
	if !checkID(sid) || !checkID(pid) {
		return DeviceState{}, ErrNotFound
	}
	return scanDevice(s.db.QueryRowContext(ctx, "SELECT "+deviceCols+" FROM device_states WHERE session_id=? AND panel_id=?", sid, pid))
}
func (s *Store) DeviceOpen(ctx context.Context, sid, pid string) (DeviceState, error) {
	d, e := s.Device(ctx, sid, pid)
	if e != nil {
		return d, e
	}
	var closed bool
	e = s.db.QueryRowContext(ctx, "SELECT closed FROM panels WHERE id=? AND session_id=?", pid, sid).Scan(&closed)
	if e != nil {
		return d, missing(e)
	}
	if closed {
		return d, ErrConflict
	}
	return d, nil
}
func listDevices(ctx context.Context, tx *sql.Tx, sid string) ([]DeviceState, error) {
	rows, e := tx.QueryContext(ctx, "SELECT "+deviceCols+" FROM device_states WHERE session_id=? ORDER BY panel_id", sid)
	if e != nil {
		return nil, e
	}
	out := []DeviceState{}
	for rows.Next() {
		d, e := scanDevice(rows)
		if e != nil {
			rows.Close()
			return nil, e
		}
		out = append(out, d)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	for i := range out {
		rows, e = tx.QueryContext(ctx, "SELECT "+logCols+" FROM device_logs WHERE panel_id=? ORDER BY seq DESC LIMIT 64", out[i].PanelID)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			l, e := scanLog(rows)
			if e != nil {
				rows.Close()
				return nil, e
			}
			out[i].Logs = append(out[i].Logs, l)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, e
		}
		for j, k := 0, len(out[i].Logs)-1; j < k; j, k = j+1, k-1 {
			out[i].Logs[j], out[i].Logs[k] = out[i].Logs[k], out[i].Logs[j]
		}
	}
	return out, nil
}
func (s *Store) DeviceStatus(ctx context.Context, sid, pid, status, mode, detail string) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	d, e := scanDevice(tx.QueryRowContext(ctx, "SELECT "+deviceCols+" FROM device_states WHERE session_id=? AND panel_id=?", sid, pid))
	if e != nil {
		return e
	}
	if d.Status == status && d.Mode == mode && d.Detail == detail {
		return tx.Commit()
	}
	d.Status = status
	d.Mode = mode
	d.Detail = bounded(detail, 256)
	if _, e = tx.ExecContext(ctx, "UPDATE device_states SET status=?,mode=?,detail=? WHERE session_id=? AND panel_id=?", status, mode, d.Detail, sid, pid); e != nil {
		return e
	}
	if e = event(ctx, tx, sid, "device.state", pid, map[string]any{"device": d}); e != nil {
		return e
	}
	return tx.Commit()
}
func addDeviceLog(ctx context.Context, tx *sql.Tx, sid, pid string, l DeviceLog) error {
	if len(l.Data) > 8192 || len(l.RunID) > 64 || l.MonoNS < 0 {
		return ErrInvalid
	}
	if e := tx.QueryRowContext(ctx, "UPDATE device_states SET log_seq=log_seq+1 WHERE session_id=? AND panel_id=? RETURNING log_seq", sid, pid).Scan(&l.Seq); e != nil {
		return missing(e)
	}
	var priorRun string
	var priorMono int64
	e := tx.QueryRowContext(ctx, "SELECT run_id,mono_ns FROM device_logs WHERE panel_id=? AND seq=?", pid, l.Seq-1).Scan(&priorRun, &priorMono)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if e == nil && priorRun == l.RunID && l.MonoNS <= priorMono {
		l.MonoNS = priorMono + 1
	}
	l.UTC = time.Now().UTC().Format(time.RFC3339Nano)
	if _, e := tx.ExecContext(ctx, "INSERT INTO device_logs(panel_id,"+logCols+") VALUES(?,?,?,?,?,?,?,?)", pid, l.Seq, l.UTC, l.MonoNS, l.RunID, l.Direction, l.Data, l.RequestID); e != nil {
		return e
	}
	if _, e := tx.ExecContext(ctx, "DELETE FROM device_logs WHERE panel_id=? AND seq<=?", pid, l.Seq-DeviceRetention); e != nil {
		return e
	}
	return event(ctx, tx, sid, "device.log", pid, map[string]any{"log": l})
}
func (s *Store) DeviceLog(ctx context.Context, sid, pid string, l DeviceLog) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = addDeviceLog(ctx, tx, sid, pid, l); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) DeviceLogs(ctx context.Context, sid, pid string, after int64) (DeviceLogPage, error) {
	if after < 0 {
		return DeviceLogPage{}, ErrInvalid
	}
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return DeviceLogPage{}, e
	}
	defer tx.Rollback()
	d, e := scanDevice(tx.QueryRowContext(ctx, "SELECT "+deviceCols+" FROM device_states WHERE session_id=? AND panel_id=?", sid, pid))
	if e != nil {
		return DeviceLogPage{}, e
	}
	p := DeviceLogPage{Logs: []DeviceLog{}, LatestSeq: d.LogSeq}
	if after > d.LogSeq {
		return p, ErrConflict
	}
	if e = tx.QueryRowContext(ctx, "SELECT COALESCE(MIN(seq),0) FROM device_logs WHERE panel_id=?", pid).Scan(&p.EarliestSeq); e != nil {
		return p, e
	}
	rows, e := tx.QueryContext(ctx, "SELECT "+logCols+" FROM device_logs WHERE panel_id=? AND seq>? ORDER BY seq LIMIT 100", pid, after)
	if e != nil {
		return p, e
	}
	for rows.Next() {
		l, e := scanLog(rows)
		if e != nil {
			rows.Close()
			return p, e
		}
		p.Logs = append(p.Logs, l)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return p, e
	}
	if len(p.Logs) > 0 {
		p.HasMore = p.Logs[len(p.Logs)-1].Seq < p.LatestSeq
	}
	return p, tx.Commit()
}
func (s *Store) BeginDeviceWrite(ctx context.Context, sid, pid, id string, data []byte, l DeviceLog) (DeviceReceipt, bool, error) {
	if !requestID.MatchString(id) || len(data) == 0 || len(data) > 1024 {
		return DeviceReceipt{}, false, ErrInvalid
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return DeviceReceipt{}, false, e
	}
	defer tx.Rollback()
	if _, e = scanDevice(tx.QueryRowContext(ctx, "SELECT "+deviceCols+" FROM device_states WHERE session_id=? AND panel_id=?", sid, pid)); e != nil {
		return DeviceReceipt{}, false, e
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	var prior, st string
	e = tx.QueryRowContext(ctx, "SELECT digest,status FROM device_writes WHERE panel_id=? AND id=?", pid, id).Scan(&prior, &st)
	if e == nil {
		if prior != digest {
			return DeviceReceipt{}, false, ErrConflict
		}
		return DeviceReceipt{id, st}, false, tx.Commit()
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return DeviceReceipt{}, false, e
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO device_writes(panel_id,id,digest,status) VALUES(?,?,?,'dispatching')", pid, id, digest); e != nil {
		return DeviceReceipt{}, false, e
	}
	l.Direction = "intent"
	l.Data = fmt.Sprintf("sha256:%s bytes:%d", digest, len(data))
	l.RequestID = id
	if e = addDeviceLog(ctx, tx, sid, pid, l); e != nil {
		return DeviceReceipt{}, false, e
	}
	return DeviceReceipt{id, "dispatching"}, true, tx.Commit()
}
func (s *Store) FinishDeviceWrite(ctx context.Context, sid, pid, id, status string, l DeviceLog) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	result, e := tx.ExecContext(ctx, "UPDATE device_writes SET status=? WHERE panel_id=? AND id=? AND status='dispatching' AND EXISTS(SELECT 1 FROM device_states WHERE panel_id=? AND session_id=?)", status, pid, id, pid, sid)
	if e != nil {
		return e
	}
	n, e := result.RowsAffected()
	if e != nil || n != 1 {
		return ErrConflict
	}
	l.RequestID = id
	if e = addDeviceLog(ctx, tx, sid, pid, l); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) ResetDevices(ctx context.Context) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	pendingRows, e := tx.QueryContext(ctx, "SELECT d.session_id,w.panel_id,w.id FROM device_writes w JOIN device_states d ON d.panel_id=w.panel_id WHERE w.status='dispatching'")
	if e != nil {
		return e
	}
	type pending struct{ sid, pid, id string }
	items := []pending{}
	for pendingRows.Next() {
		var p pending
		if e = pendingRows.Scan(&p.sid, &p.pid, &p.id); e != nil {
			pendingRows.Close()
			return e
		}
		items = append(items, p)
	}
	e = pendingRows.Err()
	pendingRows.Close()
	if e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "UPDATE device_writes SET status='uncertain' WHERE status='dispatching'"); e != nil {
		return e
	}
	for _, p := range items {
		if e = addDeviceLog(ctx, tx, p.sid, p.pid, DeviceLog{RunID: "gateway-restart", Direction: "error", Data: "gateway restarted before write receipt; outcome uncertain; no replay", RequestID: p.id}); e != nil {
			return e
		}
	}

	rows, e := tx.QueryContext(ctx, "SELECT "+deviceCols+" FROM device_states WHERE status!='disconnected' OR mode!=''")
	if e != nil {
		return e
	}
	ds := []DeviceState{}
	for rows.Next() {
		d, e := scanDevice(rows)
		if e != nil {
			rows.Close()
			return e
		}
		ds = append(ds, d)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, d := range ds {
		d.Status = "disconnected"
		d.Mode = ""
		d.Detail = "gateway restarted; lease released; no replay"
		if _, e = tx.ExecContext(ctx, "UPDATE device_states SET status=?,mode='',detail=? WHERE panel_id=?", d.Status, d.Detail, d.PanelID); e != nil {
			return e
		}
		if e = event(ctx, tx, d.SessionID, "device.state", d.PanelID, map[string]any{"device": d}); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (s *Store) DeviceReceipt(ctx context.Context, sid, pid, id string) (DeviceReceipt, error) {
	if _, e := s.Device(ctx, sid, pid); e != nil {
		return DeviceReceipt{}, e
	}
	var r DeviceReceipt
	r.ID = id
	e := s.db.QueryRowContext(ctx, "SELECT status FROM device_writes WHERE panel_id=? AND id=?", pid, id).Scan(&r.Status)
	return r, missing(e)
}
