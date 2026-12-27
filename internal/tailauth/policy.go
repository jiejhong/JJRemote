// Package tailauth is an isolated policy candidate. It intentionally has no
// production ingress adapter, no credential issuance, and no Gateway routes.
// No HTTP caller can manufacture the package-private ingress proof.
package tailauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

var errDenied = errors.New("tailnet observer identity unavailable or unauthorized")

type scope struct{ engine, profile, session string }
type grant struct {
	tailnet, nodeID string
	userID          uint64
	localObserver   string
	role            string
	scopes          []scope
	expires         time.Time
}

// ingressProof may only be produced by a reviewed cryptographically
// authenticated ingress adapter. None is shipped. An ordinary r.RemoteAddr,
// socket bind or HTTP header cannot create this proof.
type ingressProof struct {
	peer          netip.AddrPort
	nodeKey       string
	tailnet       string
	gatewayOrigin string
	authenticated bool
}
type whoIs struct {
	Node *struct {
		StableID            string
		StableTailnetID     string
		User                uint64
		Sharer              uint64
		Key                 string
		KeyExpiry           time.Time
		MachineAuthorized   bool
		Expired             bool
		Tags                []string
		Addresses           []netip.Prefix
		Online              *bool
		IsWireGuardOnly     bool
		IsJailed            bool
		UnsignedPeerAPIOnly bool
	}
	UserProfile *struct{ ID uint64 }
}

// The caller must obtain this only from the authorized local daemon by an
// authenticated local transport. No production lookup is supplied. Decode
// only fields needed by policy, never export complete peer identity records.
func decodeWhoIs(r io.Reader) (whoIs, error) {
	var w whoIs
	d := json.NewDecoder(io.LimitReader(r, 64<<10))
	if d.Decode(&w) != nil || d.Decode(new(any)) != io.EOF || w.Node == nil || w.UserProfile == nil {
		return whoIs{}, errDenied
	}
	return w, nil
}

type policy struct {
	localOrigin string
	now         func() time.Time
	lookup      func(context.Context, netip.AddrPort) (whoIs, error)
	// Resolver must consult current local owner authorization on every request.
	// No cached autonomous grant, no owner or debug role can be represented.
	resolveGrant func(nodeID string, userID uint64) (grant, bool)
}
type decision struct {
	localObserver string
	scope         scope
}

func tailAddress(ip netip.Addr) bool {
	return netip.MustParsePrefix("100.64.0.0/10").Contains(ip) || netip.MustParsePrefix("fd7a:115c:a1e0::/48").Contains(ip)
}
func validScope(s scope) bool {
	return (s.engine == "codex" || s.engine == "opencode" || s.engine == "claude") && s.profile != "" && s.session != "" && len(s.profile) <= 128 && len(s.session) <= 128
}
func untrustedForwarding(r *http.Request) bool {
	for key := range r.Header {
		k := strings.ToLower(key)
		if strings.HasPrefix(k, "x-forwarded-") || strings.HasPrefix(k, "tailscale-") || strings.HasPrefix(k, "x-tailscale-") || k == "forwarded" || k == "via" || k == "x-real-ip" || k == "proxy-connection" {
			return true
		}
	}
	return false
}
func (p policy) authorize(r *http.Request, proof ingressProof, wanted scope) (decision, error) {
	deny := func() (decision, error) { return decision{}, errDenied }
	// Policy is restricted to observer reads. No writes/connection creation
	// are authorized by this evaluator, including POST/stream ticket.
	if r == nil || r.TLS == nil || r.Method != http.MethodGet || r.URL == nil || r.URL.IsAbs() || untrustedForwarding(r) || p.lookup == nil || p.resolveGrant == nil || p.now == nil || !validScope(wanted) {
		return deny()
	}
	origin := "https://" + r.Host
	if origin != p.localOrigin || proof.gatewayOrigin != origin || !proof.authenticated || proof.nodeKey == "" || proof.tailnet == "" {
		return deny()
	}
	if len(r.Header.Values("Authorization")) != 0 {
		return deny()
	} // existing explicit auth is handled independently
	if len(r.Header.Values("X-JJRemote-Tailnet-Observer")) != 1 || r.Header.Get("X-JJRemote-Tailnet-Observer") != "1" {
		return deny()
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return deny()
	}
	if o := r.Header.Get("Origin"); len(r.Header.Values("Origin")) > 1 || (o != "" && o != origin) {
		return deny()
	}
	peer, e := netip.ParseAddrPort(r.RemoteAddr)
	if e != nil || !peer.IsValid() || peer.Port() == 0 || peer != proof.peer || !tailAddress(peer.Addr()) {
		return deny()
	}
	// Re-evaluate on every request. No remembered IP/identity/Cookie.
	w, e := p.lookup(r.Context(), peer)
	if e != nil || w.Node == nil || w.UserProfile == nil {
		return deny()
	}
	n := w.Node
	now := p.now()
	if n.StableID == "" || n.StableTailnetID == "" || n.StableTailnetID != proof.tailnet || n.User == 0 || w.UserProfile.ID != n.User || n.Sharer != 0 || len(n.Tags) != 0 || n.Key == "" || n.Key != proof.nodeKey || !n.MachineAuthorized || n.Expired || n.KeyExpiry.IsZero() || !now.Before(n.KeyExpiry) || n.Online == nil || !*n.Online || n.IsWireGuardOnly || n.IsJailed || n.UnsignedPeerAPIOnly {
		return deny()
	}
	direct := false
	for _, a := range n.Addresses {
		if a.IsValid() && a.Bits() == a.Addr().BitLen() && a.Addr() == peer.Addr() {
			direct = true
		}
	}
	if !direct {
		return deny()
	} // routed subnet peer not equivalent to owned address.
	g, ok := p.resolveGrant(n.StableID, n.User)
	if !ok || g.tailnet != proof.tailnet || g.nodeID != n.StableID || g.userID != n.User || g.localObserver == "" || g.localObserver == "owner" || g.role != "observer" || g.expires.IsZero() || !now.Before(g.expires) {
		return deny()
	}
	for _, s := range g.scopes {
		if s == wanted {
			return decision{g.localObserver, s}, nil
		}
	}
	return deny()
}
