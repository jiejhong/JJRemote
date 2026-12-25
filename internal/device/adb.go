package device

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

type adbTransport struct {
	target Target
	done   chan struct{}
	once   sync.Once
}

func adbConn(ctx context.Context, t Target) (net.Conn, error) {
	c, e := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", t.Endpoint)
	if e != nil {
		return nil, e
	}
	d, ok := ctx.Deadline()
	if !ok {
		d = time.Now().Add(3 * time.Second)
	}
	_ = c.SetDeadline(d)
	return c, nil
}
func adbSend(c net.Conn, command string) error {
	frame := fmt.Sprintf("%04x%s", len(command), command)
	if n, e := io.WriteString(c, frame); e != nil {
		return e
	} else if n != len(frame) {
		return io.ErrShortWrite
	}
	reply := make([]byte, 4)
	if _, e := io.ReadFull(c, reply); e != nil {
		return e
	}
	if string(reply) != "OKAY" {
		return errors.New("ADB service refused")
	}
	return nil
}
func adbPayload(c net.Conn) ([]byte, error) {
	b := make([]byte, 4)
	if _, e := io.ReadFull(c, b); e != nil {
		return nil, e
	}
	n, e := strconv.ParseUint(string(b), 16, 16)
	if e != nil || n > 16384 {
		return nil, errors.New("ADB response too large")
	}
	p := make([]byte, n)
	_, e = io.ReadFull(c, p)
	return p, e
}
func adbUSB(ctx context.Context, t Target) error {
	c, e := adbConn(ctx, t)
	if e != nil {
		return e
	}
	defer c.Close()
	if e = adbSend(c, "host:devices-l"); e != nil {
		return e
	}
	p, e := adbPayload(c)
	if e != nil {
		return e
	}
	count := 0
	valid := false
	for _, line := range strings.Split(string(p), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != t.Serial {
			continue
		}
		count++
		if f[1] != "device" {
			continue
		}
		for _, v := range f[2:] {
			if strings.HasPrefix(v, "usb:") && len(v) > 4 {
				valid = true
			}
		}
	}
	if count == 1 && valid {
		return nil
	}
	return errors.New("selected authorized USB serial not available or ambiguous")
}
func openADB(ctx context.Context, t Target) (transport, error) {
	if e := adbUSB(ctx, t); e != nil {
		return nil, e
	}
	return &adbTransport{target: t, done: make(chan struct{})}, nil
}
func (a *adbTransport) Read(_ []byte) (int, error) { <-a.done; return 0, io.EOF }
func (a *adbTransport) Write(ctx context.Context, b []byte) ([]byte, error) {
	action := string(b)
	services := map[string]string{"model": "shell:getprop ro.product.model", "android-version": "shell:getprop ro.build.version.release", "uptime": "shell:uptime"}
	if action != "get-state" && services[action] == "" {
		return nil, errors.New("unsupported ADB read-only action")
	}
	if e := adbUSB(ctx, a.target); e != nil {
		return nil, e
	}
	c, e := adbConn(ctx, a.target)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	if action == "get-state" {
		if e = adbSend(c, "host-serial:"+a.target.Serial+":get-state"); e != nil {
			return nil, e
		}
		return adbPayload(c)
	}
	if e = adbSend(c, "host:transport:"+a.target.Serial); e != nil {
		return nil, e
	}
	if e = adbSend(c, services[action]); e != nil {
		return nil, e
	}
	p, e := io.ReadAll(io.LimitReader(c, 4097))
	if len(p) > 4096 {
		return nil, errors.New("ADB output too large")
	}
	return p, e
}
func (a *adbTransport) Close() error { a.once.Do(func() { close(a.done) }); return nil }
