package device

import (
	"context"
	"errors"
	"go.bug.st/serial"
	"io"
	"net"
	"sync"
	"time"
)

type transport interface {
	Read([]byte) (int, error)
	Write(context.Context, []byte) ([]byte, error)
	Close() error
}
type serialTransport struct {
	p    serial.Port
	once sync.Once
}

func (s *serialTransport) Read(b []byte) (int, error) { return s.p.Read(b) }
func (s *serialTransport) Write(ctx context.Context, b []byte) ([]byte, error) {
	ch := make(chan error, 1)
	go func() {
		n, e := s.p.Write(b)
		if e == nil && n != len(b) {
			e = io.ErrShortWrite
		}
		ch <- e
	}()
	select {
	case e := <-ch:
		return nil, e
	case <-ctx.Done():
		go s.Close()
		return nil, ctx.Err()
	}
}
func (s *serialTransport) Close() error { var e error; s.once.Do(func() { e = s.p.Close() }); return e }
func serialMode(t Target) *serial.Mode {
	return &serial.Mode{BaudRate: t.Baud, DataBits: 8, Parity: serial.NoParity, StopBits: serial.OneStopBit, InitialStatusBits: &serial.ModemOutputBits{DTR: false, RTS: false}}
}
func openSerial(t Target) (transport, error) {
	p, e := serial.Open(t.Port, serialMode(t))
	if e != nil {
		return nil, e
	}
	if e = p.SetReadTimeout(250 * time.Millisecond); e != nil {
		p.Close()
		return nil, e
	}
	return &serialTransport{p: p}, nil
}

type fixtureTransport struct {
	c     net.Conn
	other net.Conn
	once  sync.Once
}

func newFixture() transport {
	a, b := net.Pipe()
	f := &fixtureTransport{c: a, other: b}
	go func() {
		buf := make([]byte, 1024)
		for {
			n, e := b.Read(buf)
			if e != nil {
				return
			}
			if _, e = b.Write(append([]byte("FIXTURE:"), buf[:n]...)); e != nil {
				return
			}
		}
	}()
	return f
}
func (f *fixtureTransport) Read(b []byte) (int, error) { return f.c.Read(b) }
func (f *fixtureTransport) Write(ctx context.Context, b []byte) ([]byte, error) {
	if d, ok := ctx.Deadline(); ok {
		_ = f.c.SetWriteDeadline(d)
	}
	n, e := f.c.Write(b)
	if e == nil && n != len(b) {
		e = io.ErrShortWrite
	}
	return nil, e
}
func (f *fixtureTransport) Close() error {
	f.once.Do(func() { f.c.Close(); f.other.Close() })
	return nil
}

type telnetTransport struct {
	c       net.Conn
	mu      sync.Mutex
	pending []byte
	state   byte
	cmd     byte
}

func openTelnet(ctx context.Context, t Target) (transport, error) {
	c, e := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", t.Endpoint)
	if e != nil {
		return nil, e
	}
	return &telnetTransport{c: c}, nil
}
func (t *telnetTransport) send(b []byte, deadline time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	_ = t.c.SetWriteDeadline(deadline)
	for len(b) > 0 {
		n, e := t.c.Write(b)
		if e != nil {
			return e
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}
func (t *telnetTransport) Read(out []byte) (int, error) {
	for len(t.pending) == 0 {
		buf := make([]byte, 4096)
		n, e := t.c.Read(buf)
		if e != nil {
			return 0, e
		}
		for _, v := range buf[:n] {
			switch t.state {
			case 0:
				if v == 255 {
					t.state = 1
				} else {
					t.pending = append(t.pending, v)
				}
			case 1:
				switch v {
				case 255:
					t.pending = append(t.pending, 255)
					t.state = 0
				case 251, 252, 253, 254:
					t.cmd = v
					t.state = 2
				case 250:
					t.state = 3
				default:
					t.state = 0
				}
			case 2:
				var reject byte
				if t.cmd == 251 {
					reject = 254
				} else if t.cmd == 253 {
					reject = 252
				}
				if reject != 0 {
					if e = t.send([]byte{255, reject, v}, time.Now().Add(time.Second)); e != nil {
						return 0, e
					}
				}
				t.state = 0
			case 3:
				if v == 255 {
					t.state = 4
				}
			case 4:
				if v == 240 {
					t.state = 0
				} else {
					t.state = 3
				}
			}
		}
	}
	n := copy(out, t.pending)
	t.pending = t.pending[n:]
	return n, nil
}
func (t *telnetTransport) Write(ctx context.Context, b []byte) ([]byte, error) {
	out := make([]byte, 0, len(b)*2)
	for _, v := range b {
		out = append(out, v)
		if v == 255 {
			out = append(out, 255)
		}
	}
	d, ok := ctx.Deadline()
	if !ok {
		d = time.Now().Add(3 * time.Second)
	}
	return nil, t.send(out, d)
}
func (t *telnetTransport) Close() error { return t.c.Close() }
func open(ctx context.Context, t Target, work string) (transport, error) {
	switch t.Kind {
	case "uart":
		if t.Fixture {
			return newFixture(), nil
		}
		return openSerial(t)
	case "telnet":
		return openTelnet(ctx, t)
	case "adb":
		return openADB(ctx, t)
	case "terminal":
		return openTerminal(t, work)
	}
	return nil, errors.New("unsupported target")
}
