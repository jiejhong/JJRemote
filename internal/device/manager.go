package device

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/jiejhong/JJRemote/internal/plugin"
	"github.com/jiejhong/JJRemote/internal/session"
)

var ErrUnavailable = errors.New("device unavailable")
var ErrLease = errors.New("device write lease required or occupied")

const LeaseTTL = 20 * time.Second
const maxSeats = 8

type seat struct {
	panel, mode, token string
	expires            time.Time
}
type resource struct {
	target  Target
	sid     string
	t       transport
	seats   map[string]*seat
	writer  string
	writeMu sync.Mutex
	closing bool
}
type Manager struct {
	identity    func(context.Context, Target) error
	mu          sync.Mutex
	store       *session.Store
	targets     map[string]Target
	active      map[string]*resource
	root, runID string
	started     time.Time
	closed      bool
	stop        chan struct{}
	wg          sync.WaitGroup
}
type Lease struct {
	Token            string `json:"leaseToken"`
	Mode             string `json:"mode"`
	ExpiresInSeconds int    `json:"expiresInSeconds"`
}

func token() string {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}
func New(s *session.Store, root string, ts []Target) (*Manager, error) {
	if !filepath.IsAbs(root) {
		return nil, session.ErrInvalid
	}
	if e := Validate(ts); e != nil {
		return nil, e
	}
	m := &Manager{identity: checkIdentity, store: s, targets: map[string]Target{}, active: map[string]*resource{}, root: root, runID: token(), started: time.Now(), stop: make(chan struct{})}
	if m.runID == "" {
		return nil, ErrUnavailable
	}
	for _, t := range ts {
		m.targets[t.ID] = t
	}
	m.wg.Add(1)
	go m.expire()
	return m, nil
}
func (m *Manager) Targets() []PublicTarget {
	out := []PublicTarget{}
	for _, t := range m.targets {
		out = append(out, t.Public())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func (m *Manager) HasKind(kind string) bool {
	for _, t := range m.targets {
		if t.Kind == kind {
			return true
		}
	}
	return false
}
func (m *Manager) ValidatePanel(pluginID string, raw json.RawMessage) error {
	v, e := plugin.ValidateDevice(raw)
	if e != nil {
		return session.ErrInvalid
	}
	var c plugin.DeviceConfig
	_ = json.Unmarshal(v, &c)
	t, ok := m.targets[c.TargetID]
	if !ok || t.Kind != plugin.DeviceKind(pluginID) {
		return session.ErrNotFound
	}
	return nil
}
func (m *Manager) stamp(direction, data string) session.DeviceLog {
	return session.DeviceLog{MonoNS: time.Since(m.started).Nanoseconds(), RunID: m.runID, Direction: direction, Data: data}
}
func (m *Manager) record(sid, pid, direction, data string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return m.store.DeviceLog(ctx, sid, pid, m.stamp(direction, data))
}
func (m *Manager) status(sid, pid, status, mode, detail string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return m.store.DeviceStatus(ctx, sid, pid, status, mode, detail)
}
func (m *Manager) Connect(ctx context.Context, sid, pid, mode string) (Lease, error) {
	if mode != "writer" && mode != "observer" {
		return Lease{}, session.ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Lease{}, ErrUnavailable
	}
	d, e := m.store.DeviceOpen(ctx, sid, pid)
	if e != nil {
		return Lease{}, e
	}
	t, ok := m.targets[d.TargetID]
	if !ok || t.Kind != d.Kind {
		return Lease{}, session.ErrNotFound
	}
	r := m.active[t.ID]
	created := false
	if r != nil {
		if r.closing || r.sid != sid {
			return Lease{}, ErrLease
		}
		if r.seats[pid] != nil || len(r.seats) >= maxSeats || (mode == "writer" && r.writer != "") {
			return Lease{}, ErrLease
		}
	} else {
		if mode == "observer" {
			return Lease{}, ErrUnavailable
		}
		tc, cancel := context.WithTimeout(ctx, 4*time.Second)
		if e = m.identity(tc, t); e != nil {
			cancel()
			_ = m.status(sid, pid, "error", "", "selected identity unavailable; reselect explicitly")
			return Lease{}, ErrUnavailable
		}
		tr, e := open(tc, t, filepath.Join(m.root, sid, t.ID))
		if e == nil {
			if e = m.identity(tc, t); e != nil {
				tr.Close()
			}
		}
		cancel()
		if e != nil {
			_ = m.status(sid, pid, "error", "", "connect failed")
			return Lease{}, ErrUnavailable
		}
		r = &resource{target: t, sid: sid, t: tr, seats: map[string]*seat{}}
		m.active[t.ID] = r
		created = true
	}
	tok := token()
	if tok == "" {
		if created {
			m.closeRunLocked(r)
		}
		return Lease{}, ErrUnavailable
	}
	if e = m.status(sid, pid, "connected", mode, ""); e != nil {
		if created {
			m.closeRunLocked(r)
		}
		return Lease{}, e
	}
	r.seats[pid] = &seat{panel: pid, mode: mode, token: tok, expires: time.Now().Add(LeaseTTL)}
	if mode == "writer" {
		r.writer = pid
	}
	if created {
		m.wg.Add(1)
		go m.read(r)
		if t.Kind == "uart" || t.Kind == "adb" {
			m.wg.Add(1)
			go m.watchIdentity(r)
		}
	}
	return Lease{tok, mode, int(LeaseTTL.Seconds())}, nil
}
func check(s *seat, tok string) bool {
	return s != nil && s.expires.After(time.Now()) && subtle.ConstantTimeCompare([]byte(s.token), []byte(tok)) == 1
}
func (m *Manager) find(sid, pid string) (*resource, *seat) {
	for _, r := range m.active {
		if r.sid == sid && r.seats[pid] != nil {
			return r, r.seats[pid]
		}
	}
	return nil, nil
}
func (m *Manager) Heartbeat(sid, pid, tok string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, s := m.find(sid, pid)
	if !check(s, tok) {
		return ErrLease
	}
	s.expires = time.Now().Add(LeaseTTL)
	return nil
}
func (m *Manager) detachLocked(r *resource, pid, detail string) {
	if r.seats[pid] == nil {
		return
	}
	delete(r.seats, pid)
	if r.writer == pid {
		r.writer = ""
	}
	_ = m.status(r.sid, pid, "disconnected", "", detail)
	if len(r.seats) == 0 {
		m.closeRunLocked(r)
	}
}
func (m *Manager) Disconnect(sid, pid, tok string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, s := m.find(sid, pid)
	if !check(s, tok) {
		return ErrLease
	}
	m.detachLocked(r, pid, "user disconnected")
	return nil
}
func (m *Manager) ClosePanel(ctx context.Context, sid, pid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.store.SetClosed(ctx, sid, pid, true); e != nil {
		return e
	}
	r, _ := m.find(sid, pid)
	if r != nil {
		m.detachLocked(r, pid, "panel closed")
	}
	return nil
}
func (m *Manager) fail(r *resource, detail string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active[r.target.ID] != r {
		return
	}
	if r.closing {
		return
	}
	for p := range r.seats {
		_ = m.status(r.sid, p, "error", "", detail)
	}
	r.seats = map[string]*seat{}
	r.writer = ""
	m.closeRunLocked(r)
}
func (m *Manager) broadcast(r *resource, direction string, data []byte) bool {
	m.mu.Lock()
	if m.active[r.target.ID] != r || r.closing {
		m.mu.Unlock()
		return false
	}
	pids := []string{}
	for p, s := range r.seats {
		if s.expires.After(time.Now()) {
			pids = append(pids, p)
		}
	}
	m.mu.Unlock()
	encoded := base64.StdEncoding.EncodeToString(data)
	for _, p := range pids {
		if e := m.record(r.sid, p, direction, encoded); e != nil {
			m.fail(r, "audit journal backpressure; disconnected")
			return false
		}
	}
	return true
}
func (m *Manager) read(r *resource) {
	defer m.wg.Done()
	buf := make([]byte, 1024)
	var window time.Time
	amount := 0
	chunks := 0
	for {
		n, e := r.t.Read(buf)
		if n > 0 {
			now := time.Now()
			if now.Sub(window) >= time.Second {
				window = now
				amount = 0
				chunks = 0
			}
			amount += n
			chunks++
			if amount > 256<<10 || chunks > 128 {
				m.fail(r, "output rate exceeded; disconnected")
				return
			}
			if !m.broadcast(r, "rx", buf[:n]) {
				return
			}
		}
		if e != nil {
			m.fail(r, "device disconnected or read failed")
			return
		}
		if n == 0 {
			select {
			case <-m.stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
}
func (m *Manager) Write(ctx context.Context, sid, pid, tok, id string, b []byte) (session.DeviceReceipt, error) {
	if len(b) == 0 || len(b) > 1024 {
		return session.DeviceReceipt{}, session.ErrInvalid
	}
	m.mu.Lock()
	r, s := m.find(sid, pid)
	if !check(s, tok) || s.mode != "writer" || r.writer != pid {
		m.mu.Unlock()
		return session.DeviceReceipt{}, ErrLease
	}
	m.mu.Unlock()
	// No unbounded pending write queue; one in-flight write per target.
	if !r.writeMu.TryLock() {
		return session.DeviceReceipt{}, ErrLease
	}
	defer r.writeMu.Unlock()
	if r.target.Kind == "uart" || r.target.Kind == "adb" {
		ic, icancel := context.WithTimeout(ctx, 3*time.Second)
		e := m.identity(ic, r.target)
		icancel()
		if e != nil {
			m.fail(r, "selected identity lost; lease revoked; explicitly reselect")
			return session.DeviceReceipt{}, ErrUnavailable
		}
	}
	m.mu.Lock()
	r2, s := m.find(sid, pid)
	if r2 != r || !check(s, tok) || s.mode != "writer" || r.writer != pid {
		m.mu.Unlock()
		return session.DeviceReceipt{}, ErrLease
	}
	if r.target.Kind == "adb" {
		switch string(b) {
		case "get-state", "model", "android-version", "uptime":
		default:
			m.mu.Unlock()
			return session.DeviceReceipt{}, session.ErrInvalid
		}
	}
	rec, fresh, e := m.store.BeginDeviceWrite(ctx, sid, pid, id, b, m.stamp("intent", ""))
	m.mu.Unlock()
	if e != nil || !fresh {
		return rec, e
	}
	// An accepted intent is not tied to a browser connection; no automatic replay.
	wctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	out, e := r.t.Write(wctx, b)
	cancel()
	status := "sent"
	l := m.stamp("tx", base64.StdEncoding.EncodeToString(b))
	if e != nil {
		status = "uncertain"
		l = m.stamp("error", "write outcome uncertain; never replayed")
	}
	fctx, fc := context.WithTimeout(context.Background(), 3*time.Second)
	err := m.store.FinishDeviceWrite(fctx, sid, pid, id, status, l)
	fc()
	if err != nil {
		m.fail(r, "write receipt persistence failed; disconnected")
		return session.DeviceReceipt{ID: id, Status: "uncertain"}, ErrUnavailable
	}
	if e != nil {
		m.fail(r, "write outcome uncertain; disconnected")
		return session.DeviceReceipt{ID: id, Status: status}, nil
	}
	// Other observers get the same accepted TX audit and any bounded query reply.
	m.mu.Lock()
	others := []string{}
	for p, s := range r.seats {
		if p != pid && s.expires.After(time.Now()) {
			others = append(others, p)
		}
	}
	m.mu.Unlock()
	for _, p := range others {
		if err = m.record(sid, p, "tx", l.Data); err != nil {
			m.fail(r, "audit journal backpressure; disconnected")
			break
		}
	}
	if len(out) > 0 {
		if len(out) > 4096 {
			m.fail(r, "query result exceeded boundary; disconnected")
		} else {
			_ = m.broadcast(r, "rx", out)
		}
	}
	return session.DeviceReceipt{ID: id, Status: status}, nil
}
func (m *Manager) expire() {
	defer m.wg.Done()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-tick.C:
			m.mu.Lock()
			for _, r := range m.active {
				for p, s := range r.seats {
					if !s.expires.After(time.Now()) {
						m.detachLocked(r, p, "lease expired")
					}
				}
			}
			m.mu.Unlock()
		}
	}
}
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.stop)
	for _, r := range m.active {
		for p := range r.seats {
			m.detachLocked(r, p, "gateway stopping")
		}
	}
	m.mu.Unlock()
	done := make(chan struct{})
	go func() { m.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

// Keep a closing resource reserved until transport and in-flight write stop.
// A new lease cannot overlap a previous generation.
func (m *Manager) closeRunLocked(r *resource) {
	if r.closing {
		return
	}
	r.closing = true
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		_ = r.t.Close()
		r.writeMu.Lock()
		r.writeMu.Unlock()
		m.mu.Lock()
		if m.active[r.target.ID] == r {
			delete(m.active, r.target.ID)
		}
		m.mu.Unlock()
	}()
}

func (m *Manager) watchIdentity(r *resource) {
	defer m.wg.Done()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-tick.C:
			m.mu.Lock()
			live := m.active[r.target.ID] == r && !r.closing
			m.mu.Unlock()
			if !live {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			e := m.identity(ctx, r.target)
			cancel()
			if e != nil {
				m.fail(r, "selected identity lost or changed; lease revoked; explicitly reselect")
				return
			}
		}
	}
}
