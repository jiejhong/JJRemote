package device

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"go.bug.st/serial/enumerator"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jiejhong/JJRemote/internal/plugin"
	"github.com/jiejhong/JJRemote/internal/session"
)

func waitFor(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition timed out")
}
func add(t *testing.T, s *session.Store, sid, kind, target string) session.Panel {
	t.Helper()
	b, _ := json.Marshal(plugin.DeviceConfig{Label: target, TargetID: target})
	p, e := s.AddPanel(context.Background(), sid, "device."+kind, b)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func TestLeaseAuditIsolation(t *testing.T) {
	ctx := context.Background()
	reg, _ := plugin.BuiltinsDevices()
	s, e := session.Open(filepath.Join(t.TempDir(), "db"), reg)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a, _ := s.Create(ctx, "A")
	b, _ := s.Create(ctx, "B")
	w := add(t, s, a.ID, "uart", "fixture")
	o := add(t, s, a.ID, "uart", "fixture")
	n := add(t, s, a.ID, "uart", "fixture")
	foreign := add(t, s, b.ID, "uart", "fixture")
	m, e := New(s, t.TempDir(), []Target{{ID: "fixture", Kind: "uart", Label: "Mock UART", Fixture: true}})
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close()
	if _, e = m.Connect(ctx, a.ID, o.ID, "observer"); e != ErrUnavailable {
		t.Fatal("observer must not activate device", e)
	}
	wl, e := m.Connect(ctx, a.ID, w.ID, "writer")
	if e != nil {
		t.Fatal(e)
	}
	ol, e := m.Connect(ctx, a.ID, o.ID, "observer")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.Connect(ctx, a.ID, n.ID, "writer"); e != ErrLease {
		t.Fatal("second writer", e)
	}
	if _, e = m.Connect(ctx, b.ID, foreign.ID, "writer"); e != ErrLease {
		t.Fatal("foreign target", e)
	}
	id := "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	if _, e = m.Write(ctx, a.ID, o.ID, ol.Token, id, []byte("bad")); e != ErrLease {
		t.Fatal("observer wrote", e)
	}
	if _, e = m.Write(ctx, b.ID, w.ID, wl.Token, id, []byte("bad")); e != ErrLease {
		t.Fatal("cross session", e)
	}
	r, e := m.Write(ctx, a.ID, w.ID, wl.Token, id, []byte("PING"))
	if e != nil || r.Status != "sent" {
		t.Fatal(r, e)
	}
	r, e = m.Write(ctx, a.ID, w.ID, wl.Token, id, []byte("PING"))
	if e != nil || r.Status != "sent" {
		t.Fatal("duplicate", r, e)
	}
	if _, e = m.Write(ctx, a.ID, w.ID, wl.Token, id, []byte("DIFF")); e != session.ErrConflict {
		t.Fatal("different payload", e)
	}
	has := func(pid string) bool {
		p, e := s.DeviceLogs(ctx, a.ID, pid, 0)
		if e != nil {
			return false
		}
		for _, l := range p.Logs {
			if l.Direction == "rx" && l.Data == base64.StdEncoding.EncodeToString([]byte("FIXTURE:PING")) {
				return true
			}
		}
		return false
	}
	waitFor(t, func() bool { return has(w.ID) && has(o.ID) })
	p, _ := s.DeviceLogs(ctx, a.ID, w.ID, 0)
	rx, tx := 0, 0
	var mono int64
	for _, l := range p.Logs {
		if l.MonoNS <= mono || l.UTC == "" || l.RunID == "" {
			t.Fatal("audit", l)
		}
		mono = l.MonoNS
		if l.Direction == "rx" {
			rx++
		}
		if l.Direction == "tx" {
			tx++
		}
	}
	if rx != 1 || tx != 1 {
		t.Fatal("duplicate dispatch", p)
	}
	if e = m.ClosePanel(ctx, a.ID, w.ID); e != nil {
		t.Fatal(e)
	}
	d, _ := s.Device(ctx, a.ID, o.ID)
	if d.Status != "connected" || d.Mode != "observer" {
		t.Fatal("closing writer killed observer", d)
	}
	nl, e := m.Connect(ctx, a.ID, n.ID, "writer")
	if e != nil {
		t.Fatal("replacement writer", e)
	}
	if e = m.Heartbeat(a.ID, w.ID, wl.Token); e != ErrLease {
		t.Fatal("old lease survived")
	}
	m.mu.Lock()
	rr, ss := m.find(a.ID, n.ID)
	ss.expires = time.Now().Add(-time.Second)
	m.mu.Unlock()
	_ = rr
	_ = nl
	waitFor(t, func() bool { d, _ := s.Device(ctx, a.ID, n.ID); return d.Status == "disconnected" })
	if e = m.Heartbeat(a.ID, o.ID, ol.Token); e != nil {
		t.Fatal("observer not preserved", e)
	}
	if e = m.Disconnect(a.ID, o.ID, ol.Token); e != nil {
		t.Fatal(e)
	}
	waitFor(t, func() bool { m.mu.Lock(); defer m.mu.Unlock(); return len(m.active) == 0 })
	snap, e := s.Snapshot(ctx, a.ID)
	if e != nil || len(snap.Devices) != 3 || snap.Watermark != snap.Session.Seq {
		t.Fatal(snap, e)
	}
}
func TestTelnetIAC(t *testing.T) {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	done := make(chan error, 1)
	go func() {
		c, e := ln.Accept()
		if e != nil {
			done <- e
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		_, e = c.Write([]byte{255, 251, 1, 'O', 'K', 255, 255})
		if e != nil {
			done <- e
			return
		}
		r := make([]byte, 3)
		if _, e = io.ReadFull(c, r); e != nil || string(r) != string([]byte{255, 254, 1}) {
			done <- fmt.Errorf("negotiation %v %v", r, e)
			return
		}
		b := make([]byte, 4)
		if _, e = io.ReadFull(c, b); e != nil || string(b) != string([]byte{'X', 255, 255, 'Y'}) {
			done <- fmt.Errorf("IAC escaping %v %v", b, e)
			return
		}
		done <- nil
	}()
	c, e := openTelnet(context.Background(), Target{Endpoint: ln.Addr().String()})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	buf := make([]byte, 3)
	if _, e = io.ReadFull(c, buf); e != nil || string(buf) != string([]byte{'O', 'K', 255}) {
		t.Fatal(buf, e)
	}
	ctx, can := context.WithTimeout(context.Background(), 3*time.Second)
	defer can()
	if _, e = c.Write(ctx, []byte{'X', 255, 'Y'}); e != nil {
		t.Fatal(e)
	}
	if e = <-done; e != nil {
		t.Fatal(e)
	}
}
func TestADBSelectedReadOnly(t *testing.T) {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	var mu sync.Mutex
	var commands []string
	var removed atomic.Bool
	var unauthorized atomic.Bool
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					var length int
					if _, e := fmt.Fscanf(r, "%04x", &length); e != nil {
						return
					}
					b := make([]byte, length)
					if _, e := io.ReadFull(r, b); e != nil {
						return
					}
					cmd := string(b)
					mu.Lock()
					commands = append(commands, cmd)
					mu.Unlock()
					switch cmd {
					case "host:devices-l":
						p := "SERIAL1 device usb:1-1\nOTHER device usb:2-1\n"
						if removed.Load() {
							p = "OTHER device usb:2-1\n"
						} else if unauthorized.Load() {
							p = "SERIAL1 unauthorized usb:1-1\nOTHER device usb:2-1\n"
						}
						fmt.Fprintf(c, "OKAY%04x%s", len(p), p)
						return
					case "host-serial:SERIAL1:get-state":
						fmt.Fprint(c, "OKAY0006device")
						return
					case "host:transport:SERIAL1":
						fmt.Fprint(c, "OKAY")
					case "shell:getprop ro.product.model":
						fmt.Fprint(c, "OKAYFIXTURE MODEL\n")
						return
					default:
						fmt.Fprint(c, "FAIL0000")
						return
					}
				}
			}()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, e := openADB(ctx, Target{Endpoint: ln.Addr().String(), Serial: "SERIAL1"})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	p, e := a.Write(ctx, []byte("get-state"))
	if e != nil || string(p) != "device" {
		t.Fatal(string(p), e)
	}
	p, e = a.Write(ctx, []byte("model"))
	if e != nil || string(p) != "FIXTURE MODEL\n" {
		t.Fatal(string(p), e)
	}
	if _, e = a.Write(ctx, []byte("shell reboot")); e == nil {
		t.Fatal("arbitrary ADB command accepted")
	}
	unauthorized.Store(true)
	if _, e = a.Write(ctx, []byte("get-state")); e == nil {
		t.Fatal("unauthorized selected device accepted")
	}
	unauthorized.Store(false)
	removed.Store(true)
	if _, e = a.Write(ctx, []byte("get-state")); e == nil {
		t.Fatal("missing selected ADB target fell back to B")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, c := range commands {
		if strings.Contains(c, "OTHER") || strings.Contains(c, "reboot") {
			t.Fatal(c)
		}
	}
}
func TestTerminalHelper(t *testing.T) {
	if os.Args[len(os.Args)-1] != "JJREMOTE_TERMINAL_HELPER" {
		return
	}
	s := bufio.NewScanner(os.Stdin)
	for s.Scan() {
		fmt.Println("HELPER:" + s.Text())
	}
	os.Exit(0)
}
func TestControlledTerminal(t *testing.T) {
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	work, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	p, e := openTerminal(Target{Executable: exe, Args: []string{"-test.run=^TestTerminalHelper$", "--", "JJREMOTE_TERMINAL_HELPER"}}, work)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, e = p.Write(ctx, []byte("PING\n")); e != nil {
		t.Fatal(e)
	}
	ch := make(chan string, 1)
	go func() {
		buf := make([]byte, 1024)
		s := ""
		for {
			n, e := p.Read(buf)
			s += string(buf[:n])
			if strings.Contains(s, "HELPER:PING") || e != nil {
				ch <- s
				return
			}
		}
	}()
	select {
	case s := <-ch:
		if !strings.Contains(s, "HELPER:PING") {
			t.Fatal(s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("terminal helper timeout")
	}
}
func TestRejectUnapprovedTargets(t *testing.T) {
	for _, v := range []Target{{ID: "x", Kind: "telnet", Label: "public", Endpoint: "8.8.8.8:23"}, {ID: "x", Kind: "telnet", Label: "dns", Endpoint: "localhost:23"}, {ID: "x", Kind: "adb", Label: "unknown", Endpoint: "127.0.0.1:5037", Serial: "emulator-5554"}, {ID: "x", Kind: "uart", Label: "bad", Port: "unknown", Baud: 115200}} {
		if e := Validate([]Target{v}); e == nil {
			t.Fatal(v)
		}
	}
}

func TestUARTIdentityAndModemPolicy(t *testing.T) {
	mode := serialMode(Target{Baud: 115200})
	if mode.InitialStatusBits == nil || mode.InitialStatusBits.DTR || mode.InitialStatusBits.RTS {
		t.Fatal("unsafe default modem output")
	}
	t1 := Target{Port: "COM7", USBSerial: "USB-A", VID: "1234", PID: "ABCD"}
	a := &enumerator.PortDetails{Name: "COM7", IsUSB: true, VID: "1234", PID: "abcd", SerialNumber: "USB-A"}
	b := &enumerator.PortDetails{Name: "COM7", IsUSB: true, VID: "1234", PID: "abcd", SerialNumber: "USB-B"}
	if e := matchUART(t1, []*enumerator.PortDetails{a}); e != nil {
		t.Fatal(e)
	}
	if e := matchUART(t1, []*enumerator.PortDetails{b}); e == nil {
		t.Fatal("reused COM name silently matched another USB device")
	}
	if e := matchUART(t1, []*enumerator.PortDetails{a, a}); e == nil {
		t.Fatal("duplicate USB serial identity accepted")
	}
}
func TestFixtureHotUnplugLeaseRevocation(t *testing.T) {
	ctx := context.Background()
	reg, _ := plugin.BuiltinsDevices()
	s, e := session.Open(filepath.Join(t.TempDir(), "db"), reg)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a, _ := s.Create(ctx, "A")
	pa := add(t, s, a.ID, "uart", "A")
	pb := add(t, s, a.ID, "uart", "B")
	m, e := New(s, t.TempDir(), []Target{{ID: "A", Kind: "uart", Label: "Fixture A", Fixture: true}, {ID: "B", Kind: "uart", Label: "Fixture B", Fixture: true}})
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close()
	var gone atomic.Bool
	m.identity = func(_ context.Context, t Target) error {
		if t.ID == "A" && gone.Load() {
			return errors.New("fixture A removed; B remains")
		}
		return nil
	}
	la, e := m.Connect(ctx, a.ID, pa.ID, "writer")
	if e != nil {
		t.Fatal(e)
	}
	gone.Store(true)
	waitFor(t, func() bool { d, _ := s.Device(ctx, a.ID, pa.ID); return d.Status == "error" })
	if _, e = m.Write(ctx, a.ID, pa.ID, la.Token, "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa", []byte("BAD")); e != ErrLease {
		t.Fatal("old A lease still usable", e)
	}
	if _, e = m.Connect(ctx, a.ID, pa.ID, "writer"); e == nil {
		t.Fatal("A silently substituted")
	}
	lb, e := m.Connect(ctx, a.ID, pb.ID, "writer")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.Write(ctx, a.ID, pb.ID, la.Token, "bbbbbbbb-bbbb-4bbb-bbbb-bbbbbbbbbbbb", []byte("BAD")); e != ErrLease {
		t.Fatal("A token accepted on B", e)
	}
	if _, e = m.Write(ctx, a.ID, pb.ID, lb.Token, "cccccccc-cccc-4ccc-cccc-cccccccccccc", []byte("GOOD")); e != nil {
		t.Fatal(e)
	}
	waitFor(t, func() bool {
		p, _ := s.DeviceLogs(ctx, a.ID, pb.ID, 0)
		for _, x := range p.Logs {
			if x.Direction == "rx" && x.Data == base64.StdEncoding.EncodeToString([]byte("FIXTURE:GOOD")) {
				return true
			}
		}
		return false
	})
}
