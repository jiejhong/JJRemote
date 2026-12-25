package gateway

import (
	"errors"
	"net"
	"strings"
)

// Interface facts are collected read-only from the OS. This does not install,
// enable or configure N2N. Operator explicitly designates the existing private
// overlay adapter; the Gateway validates its unique literal address and prefix.
type overlayInterface struct {
	name  string
	flags net.Flags
	addrs []string
}

func ValidateN2NAddr(addr, hostHeader, interfaceName, cidr string, tls bool) (*net.IPNet, error) {
	interfaces, e := net.Interfaces()
	if e != nil {
		return nil, e
	}
	var facts []overlayInterface
	for _, i := range interfaces {
		a, e := i.Addrs()
		if e != nil {
			return nil, e
		}
		f := overlayInterface{name: i.Name, flags: i.Flags}
		for _, x := range a {
			f.addrs = append(f.addrs, x.String())
		}
		facts = append(facts, f)
	}
	return validateN2NAddr(addr, hostHeader, interfaceName, cidr, tls, facts)
}

func validateN2NAddr(addr, hostHeader, interfaceName, cidr string, tls bool, facts []overlayInterface) (*net.IPNet, error) {
	ip, e := validateOverlayHost(addr, hostHeader, tls)
	if e != nil {
		return nil, e
	}
	if ip.To4() == nil || interfaceName == "" || len(interfaceName) > 256 || strings.ContainsAny(interfaceName, "\r\n\x00") || strings.TrimSpace(interfaceName) != interfaceName {
		return nil, errors.New("N2N requires explicit existing IPv4 interface")
	}
	configured, network, e := net.ParseCIDR(cidr)
	if e != nil || configured.To4() == nil || !configured.Equal(network.IP) {
		return nil, errors.New("N2N requires canonical IPv4 network CIDR")
	}
	ones, bits := network.Mask.Size()
	if bits != 32 || ones < 24 || ones > 30 || !network.Contains(ip) || !validPeerIP(ip, network) {
		return nil, errors.New("N2N requires an exact /24 to /30 overlay subnet and usable host address")
	}
	// Prevent accidental overlap with the separate Tailscale transport.
	_, ts, _ := net.ParseCIDR("100.64.0.0/10")
	if ts.Contains(ip) {
		return nil, errors.New("N2N and Tailscale addresses must not overlap")
	}
	count := 0
	selected := false
	for _, i := range facts {
		for _, raw := range i.addrs {
			x, n, e := net.ParseCIDR(raw)
			if e != nil || !x.Equal(ip) {
				continue
			}
			count++
			if i.name == interfaceName && i.flags&net.FlagUp != 0 && i.flags&net.FlagLoopback == 0 && n.String() == network.String() {
				selected = true
			}
		}
	}
	if count != 1 || !selected {
		return nil, errors.New("N2N IP must be uniquely assigned to the exact up interface and subnet")
	}
	return network, nil
}

// A /24–/30 Ethernet overlay has network/broadcast addresses, neither is a peer.
func validPeerIP(ip net.IP, n *net.IPNet) bool {
	if n == nil || ip.To4() == nil || !n.Contains(ip) || !ip.IsGlobalUnicast() || ip.IsLoopback() {
		return false
	}
	v := ip.To4()
	base := n.IP.To4()
	if base == nil || len(n.Mask) != 4 || v.Equal(base) {
		return false
	}
	broadcast := make(net.IP, 4)
	for i := range broadcast {
		broadcast[i] = base[i] | ^n.Mask[i]
	}
	return !v.Equal(broadcast)
}
