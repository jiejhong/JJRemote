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
	h, p, e := net.SplitHostPort(addr)
	if e != nil || !tls {
		return nil, errors.New("explicit overlay binding requires TLS and literal address")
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
	_, v4, _ := net.ParseCIDR("100.64.0.0/10")
	_, v6, _ := net.ParseCIDR("fd7a:115c:a1e0::/48")
	if !v4.Contains(ip) && !v6.Contains(ip) {
		return errors.New("not a Tailnet address")
	}
	addrs, e := net.InterfaceAddrs()
	if e != nil {
		return e
	}
	for _, a := range addrs {
		if x, _, e := net.ParseCIDR(a.String()); e == nil && x.Equal(ip) {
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
	}
	return errors.New("Tailnet listener IP not assigned locally")
}
