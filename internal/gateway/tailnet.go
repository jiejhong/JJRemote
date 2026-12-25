package gateway

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var dnsRE = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$")

// validateOverlayHost is shared by explicit private transport modes. The
// certificate is supplied by the operator; no public/wildcard/DNS binds.
func validateOverlayHost(addr, hostHeader string, tls bool) (net.IP, error) {
	if !tls {
		return nil, errors.New("explicit overlay binding requires TLS")
	}
	return parseOverlayHost(addr, hostHeader)
}

// Shared literal address/Host validation, without choosing a transport mode.
func parseOverlayHost(addr, hostHeader string) (net.IP, error) {
	h, p, e := net.SplitHostPort(addr)
	if e != nil {
		return nil, errors.New("explicit overlay binding requires literal address")
	}
	ip := net.ParseIP(h)
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsLoopback() {
		return nil, errors.New("invalid overlay listener IP")
	}
	n, e := strconv.Atoi(p)
	if e != nil || n < 1 || n > 65535 {
		return nil, errors.New("invalid overlay port")
	}
	hh, hp, e := net.SplitHostPort(hostHeader)
	if e != nil || hp != p || (net.ParseIP(hh) == nil && !dnsRE.MatchString(hh)) || strings.Contains(hh, "..") {
		return nil, errors.New("explicit overlay Host header and matching port required")
	}
	if loopbackHost(hostHeader) {
		return nil, errors.New("loopback Host not allowed for overlay")
	}
	if q := net.ParseIP(hh); q != nil && !q.Equal(ip) {
		return nil, errors.New("host address does not match listener")
	}
	return ip, nil
}

// Explicit TS opt-in: verify actual assigned Tailnet address and local CLI.
func ValidateTailnetAddr(addr, hostHeader string, tls bool) error {
	ip, e := validateOverlayHost(addr, hostHeader, tls)
	if e != nil {
		return e
	}
	if !isTailnetIP(ip) {
		return errors.New("not a Tailnet address")
	}
	addrs, e := net.InterfaceAddrs()
	if e != nil {
		return e
	}
	for _, a := range addrs {
		if x, _, e := net.ParseCIDR(a.String()); e == nil && x.Equal(ip) {
			return verifyTailnetCLI(ip)
		}
	}
	return errors.New("Tailnet listener IP not assigned locally")
}

func isTailnetIP(ip net.IP) bool {
	_, v4, _ := net.ParseCIDR("100.64.0.0/10")
	_, v6, _ := net.ParseCIDR("fd7a:115c:a1e0::/48")
	return ip != nil && (v4.Contains(ip) || v6.Contains(ip))
}
func verifyTailnetCLI(ip net.IP) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, e := exec.CommandContext(ctx, "tailscale", "ip").Output()
	if e != nil {
		return errors.New("cannot verify assigned Tailscale IP via local CLI")
	}
	for _, line := range strings.Fields(string(out)) {
		if q := net.ParseIP(line); q != nil && q.Equal(ip) {
			return nil
		}
	}
	return errors.New("address not reported by Tailscale CLI")
}

// Dev HTTP is intentionally narrower than normal TLS overlay mode: only exact
// literal assigned TS IP+port, never DNS, N2N or other public addresses.
func validateDevTailnetHost(addr, hostHeader string, tls bool) (net.IP, error) {
	if tls {
		return nil, errors.New("dev-ts-http must not be combined with TLS flags")
	}
	ip, e := parseOverlayHost(addr, hostHeader)
	if e != nil {
		return nil, e
	}
	h, _, e := net.SplitHostPort(hostHeader)
	if e != nil || !isTailnetIP(ip) || !net.ParseIP(h).Equal(ip) {
		return nil, errors.New("dev-ts-http requires exact literal Tailnet IP Host")
	}
	return ip, nil
}
func assignedTailnetInterface(ip net.IP) (string, error) {
	ifs, e := net.Interfaces()
	if e != nil {
		return "", e
	}
	count := 0
	selected := ""
	for _, i := range ifs {
		addrs, e := i.Addrs()
		if e != nil {
			return "", e
		}
		for _, a := range addrs {
			x, _, e := net.ParseCIDR(a.String())
			if e != nil || !x.Equal(ip) {
				continue
			}
			count++
			if i.Flags&net.FlagUp != 0 && i.Flags&net.FlagLoopback == 0 {
				selected = i.Name
			}
		}
	}
	if count != 1 || selected == "" {
		return "", errors.New("dev-ts-http address must be uniquely assigned to an up non-loopback interface")
	}
	return selected, nil
}
func ValidateDevTailnetAddr(addr, hostHeader string, tls bool) (func() error, error) {
	ip, e := validateDevTailnetHost(addr, hostHeader, tls)
	if e != nil {
		return nil, e
	}
	name, e := assignedTailnetInterface(ip)
	if e != nil {
		return nil, e
	}
	if e = verifyTailnetCLI(ip); e != nil {
		return nil, e
	}
	// No expensive CLI call per request. Recheck exact assigned interface read-only.
	return func() error {
		actual, e := assignedTailnetInterface(ip)
		if e != nil || actual != name {
			return errors.New("dev-ts-http interface unavailable or changed")
		}
		return nil
	}, nil
}
