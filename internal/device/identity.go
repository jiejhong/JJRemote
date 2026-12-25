package device

import (
	"context"
	"errors"
	"go.bug.st/serial/enumerator"
	"runtime"
	"strings"
)

func matchUART(t Target, ports []*enumerator.PortDetails) error {
	matching := 0
	correctPort := false
	for _, p := range ports {
		if p == nil || !p.IsUSB || p.SerialNumber != t.USBSerial || !strings.EqualFold(p.VID, t.VID) || !strings.EqualFold(p.PID, t.PID) {
			continue
		}
		matching++
		if (runtime.GOOS == "windows" && strings.EqualFold(p.Name, t.Port)) || p.Name == t.Port {
			correctPort = true
		}
	}
	if matching != 1 || !correctPort {
		return errors.New("selected USB serial identity missing, duplicated or port changed")
	}
	return nil
}
func checkIdentity(ctx context.Context, t Target) error {
	switch t.Kind {
	case "uart":
		if t.Fixture {
			return nil
		}
		ch := make(chan error, 1)
		go func() {
			ports, e := enumerator.GetDetailedPortsList()
			if e == nil {
				e = matchUART(t, ports)
			}
			ch <- e
		}()
		select {
		case e := <-ch:
			return e
		case <-ctx.Done():
			return ctx.Err()
		}
	case "adb":
		return adbUSB(ctx, t)
	default:
		return nil
	}
}
