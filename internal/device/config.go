package device

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

var idRE = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")
var comRE = regexp.MustCompile("(?i)^COM[1-9][0-9]{0,3}$")
var hex4 = regexp.MustCompile("^[0-9a-fA-F]{4}$")
var serialRE = regexp.MustCompile("^[A-Za-z0-9_.-]{1,100}$")

type Target struct {
	ID              string   `json:"id"`
	Kind            string   `json:"kind"`
	Label           string   `json:"label"`
	Endpoint        string   `json:"endpoint,omitempty"`
	Port            string   `json:"port,omitempty"`
	Baud            int      `json:"baud,omitempty"`
	Serial          string   `json:"serial,omitempty"`
	Executable      string   `json:"executable,omitempty"`
	Args            []string `json:"args,omitempty"`
	Fixture         bool     `json:"fixture,omitempty"`
	USBSerial       string   `json:"usbSerial,omitempty"`
	VID             string   `json:"vid,omitempty"`
	PID             string   `json:"pid,omitempty"`
	AllowLineChange bool     `json:"allowLineChange,omitempty"`
}
type PublicTarget struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Label     string `json:"label"`
	Fixture   bool   `json:"fixture"`
	Transport string `json:"transport"`
	Identity  string `json:"identity,omitempty"`
}

func (t Target) Public() PublicTarget {
	transport := t.Kind
	if t.Fixture {
		transport = "mock.fixture"
	} else if t.Kind == "terminal" {
		if runtime.GOOS == "windows" {
			transport = "isolated process pipes"
		} else {
			transport = "PTY"
		}
	} else if t.Kind == "adb" {
		transport = "ADB host smart socket (read-only)"
	}
	identity := ""
	if t.Kind == "uart" && !t.Fixture {
		identity = t.Port + " / " + t.VID + ":" + t.PID + " / " + t.USBSerial
	} else if t.Kind == "adb" {
		identity = t.Serial
	}
	return PublicTarget{ID: t.ID, Kind: t.Kind, Label: t.Label, Fixture: t.Fixture, Transport: transport, Identity: identity}
}
func Load(path string) ([]Target, error) {
	if path == "" {
		return []Target{}, nil
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("device allowlist must be an absolute local file")
	}
	f, e := os.Lstat(path)
	if e != nil || !f.Mode().IsRegular() || f.Size() > 64<<10 || (runtime.GOOS != "windows" && f.Mode().Perm()&0077 != 0) {
		return nil, errors.New("allowlist must be a private regular file")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var cfg struct {
		Targets []Target `json:"targets"`
	}
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid device allowlist")
	}
	if e = Validate(cfg.Targets); e != nil {
		return nil, e
	}
	return cfg.Targets, nil
}
func endpoint(s string, loopOnly bool) bool {
	host, port, e := net.SplitHostPort(s)
	if e != nil {
		return false
	}
	ip := net.ParseIP(host)
	n, e := strconv.Atoi(port)
	if ip == nil || e != nil || n < 1 || n > 65535 {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	if loopOnly {
		return false
	}
	_, cg, _ := net.ParseCIDR("100.64.0.0/10")
	return ip.IsPrivate() || cg.Contains(ip)
}
func Validate(ts []Target) error {
	if len(ts) > 32 {
		return errors.New("too many device targets")
	}
	ids := map[string]bool{}
	resources := map[string]bool{}
	for i := range ts {
		t := &ts[i]
		if !idRE.MatchString(t.ID) || ids[t.ID] || len(t.Label) > 80 || strings.TrimSpace(t.Label) == "" {
			return errors.New("invalid or duplicate target")
		}
		ids[t.ID] = true
		key := t.Kind + ":"
		if t.Kind != "uart" && (t.USBSerial != "" || t.VID != "" || t.PID != "" || t.AllowLineChange) {
			return errors.New("UART identity fields only permitted for UART")
		}
		switch t.Kind {
		case "uart":
			if t.Fixture {
				if t.Port != "" || t.Endpoint != "" || t.Baud != 0 || t.Serial != "" || t.Executable != "" || len(t.Args) > 0 || t.USBSerial != "" || t.VID != "" || t.PID != "" || t.AllowLineChange {
					return errors.New("invalid UART fixture")
				}
				key += t.ID
				break
			}
			if !t.AllowLineChange || !serialRE.MatchString(t.USBSerial) || !hex4.MatchString(t.VID) || !hex4.MatchString(t.PID) {
				return errors.New("UART requires explicit line-change attestation and exact USB VID/PID/serial")
			}
			if t.Baud < 1200 || t.Baud > 4000000 || t.Endpoint != "" || t.Serial != "" || t.Executable != "" || len(t.Args) > 0 {
				return errors.New("invalid UART configuration")
			}
			if runtime.GOOS == "windows" {
				if !comRE.MatchString(t.Port) {
					return errors.New("invalid COM port")
				}
				t.Port = strings.ToUpper(t.Port)
			} else {
				if !serialPathAllowed(t.Port, runtime.GOOS) {
					return errors.New("invalid serial path")
				}
				actual, e := filepath.EvalSymlinks(t.Port)
				if e != nil || actual != filepath.Clean(t.Port) {
					return errors.New("serial path must be canonical")
				}
				s, e := os.Stat(actual)
				if e != nil || s.Mode()&os.ModeCharDevice == 0 {
					return errors.New("serial target is not a character device")
				}
			}
			key += t.Port
		case "telnet":
			if t.Fixture || !endpoint(t.Endpoint, false) || t.Port != "" || t.Baud != 0 || t.Serial != "" || t.Executable != "" || len(t.Args) > 0 {
				return errors.New("invalid Telnet allowlist target")
			}
			host, port, _ := net.SplitHostPort(t.Endpoint)
			n, _ := strconv.Atoi(port)
			t.Endpoint = net.JoinHostPort(net.ParseIP(host).String(), strconv.Itoa(n))
			key += t.Endpoint
		case "adb":
			if t.Fixture || !endpoint(t.Endpoint, true) || !serialRE.MatchString(t.Serial) || strings.HasPrefix(t.Serial, "emulator-") || t.Port != "" || t.Baud != 0 || t.Executable != "" || len(t.Args) > 0 {
				return errors.New("invalid selected ADB USB serial")
			}
			host, port, _ := net.SplitHostPort(t.Endpoint)
			n, _ := strconv.Atoi(port)
			t.Endpoint = net.JoinHostPort(net.ParseIP(host).String(), strconv.Itoa(n))
			key += t.Endpoint + ":" + t.Serial
		case "terminal":
			if t.Fixture || !filepath.IsAbs(t.Executable) || t.Port != "" || t.Baud != 0 || t.Serial != "" || t.Endpoint != "" || len(t.Args) > 16 {
				return errors.New("invalid terminal program")
			}
			f, e := os.Stat(t.Executable)
			if e != nil || !f.Mode().IsRegular() {
				return errors.New("terminal executable not available")
			}
			for _, arg := range t.Args {
				if len(arg) > 1024 || strings.ContainsRune(arg, 0) {
					return errors.New("invalid fixed terminal argument")
				}
			}
			key += t.ID
		default:
			return fmt.Errorf("unsupported target kind")
		}
		if resources[key] {
			return errors.New("duplicate physical target alias")
		}
		resources[key] = true
	}
	return nil
}

// Darwin's IOKit serial enumerator reports IOCalloutDevice (/dev/cu.*),
// not the paired dial-in /dev/tty.* alias. Keep the configured exact callout
// path aligned with the identity check; never fall back to another port.
func serialPathAllowed(port, platform string) bool {
	if platform == "darwin" {
		return strings.HasPrefix(port, "/dev/cu.") && filepath.Base(port) == strings.TrimPrefix(port, "/dev/")
	}
	return strings.HasPrefix(port, "/dev/tty") || strings.HasPrefix(port, "/dev/pts/")
}
