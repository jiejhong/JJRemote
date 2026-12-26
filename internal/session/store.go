// Package session owns the SQLite workbench state and event cursor.
package session

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/plugin"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound    = errors.New("not found")
	ErrInvalid     = errors.New("invalid input")
	ErrConflict    = errors.New("state conflict; refresh snapshot")
	ErrUnsupported = errors.New("unsupported plugin or method")
)

const MaxPanels = 64

type Store struct {
	db       *sql.DB
	registry *plugin.Registry
}

type Session struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Columns   int    `json:"columns"`
	Seq       int64  `json:"seq"`
	CreatedAt string `json:"createdAt"`
}
type Panel struct {
	ID            string          `json:"id"`
	SessionID     string          `json:"sessionId"`
	PluginID      string          `json:"pluginId"`
	PluginVersion string          `json:"pluginVersion"`
	Config        json.RawMessage `json:"config"`
	Position      int             `json:"position"`
	Closed        bool            `json:"closed"`
	LastReply     string          `json:"lastReply"`
}
type Snapshot struct {
	SchemaVersion int             `json:"schemaVersion"`
	Watermark     int64           `json:"watermark"`
	Session       Session         `json:"session"`
	Panels        []Panel         `json:"panels"`
	Agents        []agent.Binding `json:"agents"`
	Devices       []DeviceState   `json:"devices"`
}
type Event struct {
	ID         string          `json:"id"`
	Seq        int64           `json:"seq"`
	SessionID  string          `json:"sessionId"`
	Type       string          `json:"type"`
	InstanceID string          `json:"instanceId,omitempty"`
	TS         string          `json:"ts"`
	Payload    json.RawMessage `json:"payload"`
}
type EventPage struct {
	SchemaVersion int     `json:"schemaVersion"`
	SessionID     string  `json:"sessionId"`
	AfterSeq      int64   `json:"afterSeq"`
	Events        []Event `json:"events"`
	LatestSeq     int64   `json:"latestSeq"`
	HasMore       bool    `json:"hasMore"`
}

func Open(path string, r *plugin.Registry) (*Store, error) {
	if fi, e := os.Lstat(path); e == nil {
		if !fi.Mode().IsRegular() || (runtime.GOOS != "windows" && fi.Mode().Perm()&0077 != 0) {
			return nil, errors.New("database must be a private regular file")
		}
	} else if errors.Is(e, os.ErrNotExist) {
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return nil, e
		}
		if e = f.Close(); e != nil {
			return nil, e
		}
	} else {
		return nil, e
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, pragma := range []string{"PRAGMA journal_mode=WAL", "PRAGMA foreign_keys=ON", "PRAGMA busy_timeout=5000", "PRAGMA synchronous=FULL"} {
		if _, err = db.ExecContext(ctx, pragma); err != nil {
			db.Close()
			return nil, err
		}
	}
	var version int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version > 4 {
		db.Close()
		return nil, fmt.Errorf("unsupported database schema version %d: %v", version, err)
	}
	if version == 0 {
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			db.Close()
			return nil, e
		}
		schema := `CREATE TABLE IF NOT EXISTS sessions(id TEXT PRIMARY KEY,title TEXT NOT NULL,columns INTEGER NOT NULL CHECK(columns IN (1,2)),seq INTEGER NOT NULL,created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS panels(id TEXT PRIMARY KEY,session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,plugin_id TEXT NOT NULL,plugin_version TEXT NOT NULL,config TEXT NOT NULL,position INTEGER NOT NULL,closed INTEGER NOT NULL CHECK(closed IN (0,1)),last_reply TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS panels_session ON panels(session_id,position,id);
CREATE TABLE IF NOT EXISTS events(session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,seq INTEGER NOT NULL,type TEXT NOT NULL,instance_id TEXT NOT NULL DEFAULT '',ts TEXT NOT NULL,payload TEXT NOT NULL,PRIMARY KEY(session_id,seq));
PRAGMA user_version=1;`
		if _, err = tx.ExecContext(ctx, schema); err != nil {
			tx.Rollback()
			db.Close()
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			db.Close()
			return nil, err
		}
	}
	if version < 2 {
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			db.Close()
			return nil, e
		}
		if _, e = tx.ExecContext(ctx, agentSchema); e != nil {
			tx.Rollback()
			db.Close()
			return nil, e
		}
		if e = tx.Commit(); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version < 3 {
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			db.Close()
			return nil, e
		}
		if _, e = tx.ExecContext(ctx, deviceSchema); e != nil {
			tx.Rollback()
			db.Close()
			return nil, e
		}
		if e = tx.Commit(); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version < 4 {
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			db.Close()
			return nil, e
		}
		if _, e = tx.ExecContext(ctx, hostSchema); e != nil {
			tx.Rollback()
			db.Close()
			return nil, e
		}
		if e = tx.Commit(); e != nil {
			db.Close()
			return nil, e
		}
	}
	return &Store{db, r}, nil
}
func (s *Store) Close() error                   { return s.db.Close() }
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }
func identifier() (string, error) {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", e
	}
	return hex.EncodeToString(b[:]), nil
}
func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }
func checkID(id string) bool {
	b, e := hex.DecodeString(id)
	return e == nil && len(b) == 16 && id == strings.ToLower(id)
}
func missing(e error) error {
	if errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	}
	return e
}

type scanner interface{ Scan(...any) error }

func scanSession(r scanner) (Session, error) {
	var x Session
	e := r.Scan(&x.ID, &x.Title, &x.Columns, &x.Seq, &x.CreatedAt)
	return x, missing(e)
}
func scanPanel(r scanner) (Panel, error) {
	var x Panel
	var cfg string
	e := r.Scan(&x.ID, &x.SessionID, &x.PluginID, &x.PluginVersion, &cfg, &x.Position, &x.Closed, &x.LastReply)
	x.Config = json.RawMessage(cfg)
	return x, missing(e)
}

const sessionCols = "id,title,columns,seq,created_at"
const panelCols = "id,session_id,plugin_id,plugin_version,config,position,closed,last_reply"

func (s *Store) List(ctx context.Context) ([]Session, error) {
	rows, e := s.db.QueryContext(ctx, "SELECT "+sessionCols+" FROM sessions ORDER BY created_at,id")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		x, e := scanSession(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (s *Store) Create(ctx context.Context, title string) (Session, error) {
	title = strings.TrimSpace(title)
	if !utf8.ValidString(title) || utf8.RuneCountInString(title) < 1 || utf8.RuneCountInString(title) > 120 {
		return Session{}, ErrInvalid
	}
	id, e := identifier()
	if e != nil {
		return Session{}, e
	}
	x := Session{ID: id, Title: title, Columns: 2, Seq: 1, CreatedAt: now()}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return Session{}, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "INSERT INTO sessions("+sessionCols+") VALUES(?,?,?,?,?)", x.ID, x.Title, x.Columns, 0, x.CreatedAt); e != nil {
		return Session{}, e
	}
	if e = event(ctx, tx, id, "session.created", "", map[string]any{"title": title}); e != nil {
		return Session{}, e
	}
	return x, tx.Commit()
}
func (s *Store) Snapshot(ctx context.Context, id string) (Snapshot, error) {
	if !checkID(id) {
		return Snapshot{}, ErrNotFound
	}
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return Snapshot{}, e
	}
	defer tx.Rollback()
	x, e := scanSession(tx.QueryRowContext(ctx, "SELECT "+sessionCols+" FROM sessions WHERE id=?", id))
	if e != nil {
		return Snapshot{}, e
	}
	rows, e := tx.QueryContext(ctx, "SELECT "+panelCols+" FROM panels WHERE session_id=? ORDER BY closed,position,id", id)
	if e != nil {
		return Snapshot{}, e
	}
	defer rows.Close()
	out := Snapshot{SchemaVersion: 1, Watermark: x.Seq, Session: x, Panels: []Panel{}}
	for rows.Next() {
		p, e := scanPanel(rows)
		if e != nil {
			return Snapshot{}, e
		}
		out.Panels = append(out.Panels, p)
	}
	if e = rows.Err(); e != nil {
		return Snapshot{}, e
	}
	rows.Close()
	out.Devices, e = listDevices(ctx, tx, id)
	if e != nil {
		return Snapshot{}, e
	}
	out.Agents, e = listAgents(ctx, tx, id)
	if e != nil {
		return Snapshot{}, e
	}
	return out, tx.Commit()
}
func (s *Store) Events(ctx context.Context, id string, after int64) (EventPage, error) {
	if !checkID(id) {
		return EventPage{}, ErrNotFound
	}
	if after < 0 {
		return EventPage{}, ErrInvalid
	}
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return EventPage{}, e
	}
	defer tx.Rollback()
	var latest int64
	if e = tx.QueryRowContext(ctx, "SELECT seq FROM sessions WHERE id=?", id).Scan(&latest); e != nil {
		return EventPage{}, missing(e)
	}
	if after > latest {
		return EventPage{}, ErrConflict
	}
	rows, e := tx.QueryContext(ctx, "SELECT seq,session_id,type,instance_id,ts,payload FROM events WHERE session_id=? AND seq>? ORDER BY seq LIMIT 100", id, after)
	if e != nil {
		return EventPage{}, e
	}
	defer rows.Close()
	page := EventPage{SchemaVersion: 1, SessionID: id, AfterSeq: after, Events: []Event{}, LatestSeq: latest}
	bytes := 0
	for rows.Next() {
		var x Event
		var p string
		if e = rows.Scan(&x.Seq, &x.SessionID, &x.Type, &x.InstanceID, &x.TS, &p); e != nil {
			return EventPage{}, e
		}
		if len(page.Events) > 0 && bytes+len(p) > 512<<10 {
			break
		}
		bytes += len(p)
		x.ID = fmt.Sprintf("%s:%d", x.SessionID, x.Seq)
		x.Payload = json.RawMessage(p)
		page.Events = append(page.Events, x)
	}
	if e = rows.Err(); e != nil {
		return EventPage{}, e
	}
	rows.Close()
	for i, x := range page.Events {
		if x.Seq != after+int64(i)+1 {
			return EventPage{}, ErrConflict
		}
	}
	page.HasMore = after+int64(len(page.Events)) < latest
	return page, tx.Commit()
}
func event(ctx context.Context, tx *sql.Tx, sid, kind, pid string, payload any) error {
	body, e := json.Marshal(payload)
	if e != nil {
		return e
	}
	var v map[string]any
	if e = json.Unmarshal(body, &v); e != nil {
		return e
	}
	v["projectionVersion"] = 1
	body, e = json.Marshal(v)
	if e != nil {
		return e
	}
	var seq int64
	if e = tx.QueryRowContext(ctx, "UPDATE sessions SET seq=seq+1 WHERE id=? RETURNING seq", sid).Scan(&seq); e != nil {
		return missing(e)
	}
	_, e = tx.ExecContext(ctx, "INSERT INTO events(session_id,seq,type,instance_id,ts,payload) VALUES(?,?,?,?,?,?)", sid, seq, kind, pid, now(), string(body))
	return e
}
func sessionExists(ctx context.Context, tx *sql.Tx, id string) error {
	if !checkID(id) {
		return ErrNotFound
	}
	var v string
	return missing(tx.QueryRowContext(ctx, "SELECT id FROM sessions WHERE id=?", id).Scan(&v))
}
func (s *Store) AddPanel(ctx context.Context, sid, pluginID string, config json.RawMessage) (Panel, error) {
	entry, ok := s.registry.Find(pluginID)
	if !ok || (!entry.Manifest.Simulated && !plugin.IsDevice(pluginID) && pluginID != "artifact.browser") {
		return Panel{}, ErrUnsupported
	}
	cfg, e := entry.Validate(config)
	if e != nil {
		return Panel{}, ErrInvalid
	}
	id, e := identifier()
	if e != nil {
		return Panel{}, e
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return Panel{}, e
	}
	defer tx.Rollback()
	if e = sessionExists(ctx, tx, sid); e != nil {
		return Panel{}, e
	}
	var n, pos int
	if e = tx.QueryRowContext(ctx, "SELECT COUNT(*),COALESCE(MAX(position),-1)+1 FROM panels WHERE session_id=?", sid).Scan(&n, &pos); e != nil {
		return Panel{}, e
	}
	if n >= MaxPanels {
		return Panel{}, ErrConflict
	}
	if !entry.Manifest.MultiInstance {
		if e = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM panels WHERE session_id=? AND plugin_id=?", sid, pluginID).Scan(&n); e != nil {
			return Panel{}, e
		}
		if n > 0 {
			return Panel{}, ErrConflict
		}
	}
	x := Panel{ID: id, SessionID: sid, PluginID: pluginID, PluginVersion: entry.Manifest.Version, Config: cfg, Position: pos}
	if _, e = tx.ExecContext(ctx, "INSERT INTO panels("+panelCols+") VALUES(?,?,?,?,?,?,?,?)", id, sid, pluginID, x.PluginVersion, string(cfg), pos, 0, ""); e != nil {
		return Panel{}, e
	}
	if e = event(ctx, tx, sid, "panel.created", id, x); e != nil {
		return Panel{}, e
	}
	if plugin.IsDevice(pluginID) {
		var c plugin.DeviceConfig
		if e = json.Unmarshal(cfg, &c); e != nil {
			return Panel{}, e
		}
		d := DeviceState{PanelID: id, SessionID: sid, TargetID: c.TargetID, Kind: plugin.DeviceKind(pluginID), Status: "disconnected", Logs: []DeviceLog{}}
		if _, e = tx.ExecContext(ctx, "INSERT INTO device_states(panel_id,session_id,target_id,kind,status,mode,detail,log_seq) VALUES(?,?,?,?,?,'','',0)", id, sid, d.TargetID, d.Kind, d.Status); e != nil {
			return Panel{}, e
		}
		if e = event(ctx, tx, sid, "device.created", id, map[string]any{"device": d}); e != nil {
			return Panel{}, e
		}
	}
	return x, tx.Commit()
}
func (s *Store) SetClosed(ctx context.Context, sid, pid string, closed bool) error {
	if !checkID(sid) || !checkID(pid) {
		return ErrNotFound
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	x, e := scanPanel(tx.QueryRowContext(ctx, "SELECT "+panelCols+" FROM panels WHERE session_id=? AND id=?", sid, pid))
	if e != nil {
		return e
	}
	if x.Closed == closed {
		return tx.Commit()
	}
	if !closed {
		if e = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(position),-1)+1 FROM panels WHERE session_id=? AND closed=0", sid).Scan(&x.Position); e != nil {
			return e
		}
	}
	if _, e = tx.ExecContext(ctx, "UPDATE panels SET closed=?,position=? WHERE session_id=? AND id=?", closed, x.Position, sid, pid); e != nil {
		return e
	}
	kind := "panel.reopened"
	if closed {
		kind = "panel.closed"
	}
	if e = event(ctx, tx, sid, kind, pid, map[string]any{"closed": closed, "position": x.Position}); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) Layout(ctx context.Context, sid string, expected int64, columns int, order []string) error {
	if !checkID(sid) {
		return ErrNotFound
	}
	if expected < 1 || (columns != 1 && columns != 2) || order == nil || len(order) > MaxPanels {
		return ErrInvalid
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var seq int64
	if e = tx.QueryRowContext(ctx, "SELECT seq FROM sessions WHERE id=?", sid).Scan(&seq); e != nil {
		return missing(e)
	}
	if seq != expected {
		return ErrConflict
	}
	rows, e := tx.QueryContext(ctx, "SELECT id FROM panels WHERE session_id=? AND closed=0", sid)
	if e != nil {
		return e
	}
	active := map[string]bool{}
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		active[id] = true
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	if len(active) != len(order) {
		return ErrInvalid
	}
	for i, id := range order {
		if !active[id] {
			return ErrInvalid
		}
		delete(active, id)
		if _, e = tx.ExecContext(ctx, "UPDATE panels SET position=? WHERE session_id=? AND id=?", i, sid, id); e != nil {
			return e
		}
	}
	if _, e = tx.ExecContext(ctx, "UPDATE sessions SET columns=? WHERE id=?", columns, sid); e != nil {
		return e
	}
	if e = event(ctx, tx, sid, "layout.changed", "", map[string]any{"columns": columns, "order": order}); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) Invoke(ctx context.Context, sid, pid, method string, params json.RawMessage) (string, error) {
	if !checkID(sid) || !checkID(pid) {
		return "", ErrNotFound
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	x, e := scanPanel(tx.QueryRowContext(ctx, "SELECT "+panelCols+" FROM panels WHERE session_id=? AND id=?", sid, pid))
	if e != nil {
		return "", e
	}
	if x.Closed {
		return "", ErrConflict
	}
	reply, e := s.registry.Invoke(x.PluginID, x.PluginVersion, x.Config, method, params)
	if errors.Is(e, plugin.ErrUnsupported) {
		return "", ErrUnsupported
	}
	if errors.Is(e, plugin.ErrInvalid) {
		return "", ErrInvalid
	}
	if e != nil {
		return "", e
	}
	if _, e = tx.ExecContext(ctx, "UPDATE panels SET last_reply=? WHERE session_id=? AND id=?", reply, sid, pid); e != nil {
		return "", e
	}
	if e = event(ctx, tx, sid, "plugin.invoked", pid, map[string]string{"method": method, "reply": reply}); e != nil {
		return "", e
	}
	return reply, tx.Commit()
}
