//go:build darwin

package device

import (
	"context"
	"github.com/creack/pty"
	"go.bug.st/serial"
	"io"
	"testing"
	"time"
)

func TestActualDarwinPTYUARTTransport(t *testing.T) {
	master, slave, e := pty.Open()
	if e != nil {
		t.Fatal(e)
	}
	defer master.Close()
	name := slave.Name()
	slave.Close()
	// PTY has no physical modem lines; explicitly omit only modem-bit initialization
	// for this disposable test. Production hardware always requests both false.
	mode := serialMode(Target{Baud: 115200})
	mode.InitialStatusBits = nil
	p, e := serial.Open(name, mode)
	if e != nil {
		t.Fatal(e)
	}
	_ = p.SetReadTimeout(250 * time.Millisecond)
	tr := &serialTransport{p: p}
	defer tr.Close()
	if _, e = master.Write([]byte("UART-RX")); e != nil {
		t.Fatal(e)
	}
	buf := make([]byte, 7)
	if _, e = io.ReadFull(tr, buf); e != nil || string(buf) != "UART-RX" {
		t.Fatal(buf, e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, e = tr.Write(ctx, []byte("UART-TX")); e != nil {
		t.Fatal(e)
	}
	if _, e = io.ReadFull(master, buf); e != nil || string(buf) != "UART-TX" {
		t.Fatal(buf, e)
	}
}

func TestDarwinCalloutPathPolicy(t *testing.T) {
	if !serialPathAllowed("/dev/cu.usbserial-JJFIXTURE", "darwin") {
		t.Fatal("IOKit callout name rejected")
	}
	for _, p := range []string{"/dev/tty.usbserial-JJFIXTURE", "/dev/cu.test/../disk0", "/dev/disk0", "/tmp/cu.test"} {
		if serialPathAllowed(p, "darwin") {
			t.Fatalf("unexpected accepted path %q", p)
		}
	}
	if serialPathAllowed("/dev/cu.usbserial-JJFIXTURE", "linux") {
		t.Fatal("callout path permitted on Linux")
	}
}
