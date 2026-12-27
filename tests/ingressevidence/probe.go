// Package ingressevidence is an offline fixture diagnostic, not an authorizer.
// It makes no OS, daemon, socket, HTTP or network calls and exposes no
// authentication entry point. Real evidence must be independently reviewed.
package ingressevidence

import (
	"net/netip"
	"time"
)

type scope struct{ host, engine, profile, thread string }
type tuple struct {
	local, remote netip.AddrPort
	pid           uint32
	id, protocol  string
}
type flow struct {
	tuple                                             tuple
	accepted, observed                                time.Time
	exactProcess, normalTLS, explicitOrigin, readOnly bool
	requestScope                                      scope
}
type iface struct {
	luid                                                           string
	family                                                         int
	address                                                        netip.Addr
	up, weakReceiveKnown, weakReceive, forwardingKnown, forwarding bool
}
type firewallEvidence struct{ activeReviewed, profileEnabled, defaultInboundBlock, exclusiveProgram, exactLocalAddressPort, exactExpectedInterface, exactApprovedSource, noBroaderAllow, edgeTraversalDisabled, policyCurrent bool }
type windowsEvidence struct {
	firewall           firewallEvidence
	interfaces         []iface
	expectedLUID       string
	forwardingReviewed bool
	arrival            struct {
		tuple                              tuple
		luid, layer                        string
		initial, independentKernelEvidence bool
		observed                           time.Time
	}
}
type proxyEvidence struct {
	officialNetstackPath, exclusiveBackend, verifiedLocalComponent bool
	mappingTuple                                                   tuple
	lookupWhileOpen, alternateLocalDenied, closedMappingAbsent     bool
	lookupAt, closedAt, postCloseAt                                time.Time
}
type identity struct {
	lookupTuple                                                                tuple
	daemonVerified, lookupWhileOpen                                            bool
	sameFlowKeyEvidence                                                        bool
	at                                                                         time.Time
	tailnet, node, key                                                         string
	user, profileUser                                                          uint64
	addresses                                                                  []netip.Prefix
	sourceDirectIP                                                             netip.Addr
	approved, online, expired, tagged, shared, wireGuardOnly, jailed, unsigned bool
	keyExpiry                                                                  time.Time
	// Must be provided from independent validated control-plane evidence,
	// never guessed from status Running or successful WhoIs alone.
	freshnessVerified bool
	freshnessAt       time.Time
}
type grant struct {
	tailnet, node, key string
	user               uint64
	role               string
	scope              scope
	expires            time.Time
}
type evidence struct {
	mode     string
	flow     flow
	windows  windowsEvidence
	proxy    proxyEvidence
	identity identity
	grant    grant
	at       time.Time
}
type report struct {
	missing []string
	// Even a complete synthetic record cannot authorize a real connection.
	reviewReady             bool
	productionAuthorization bool
}

func isTS(ip netip.Addr) bool {
	return netip.MustParsePrefix("100.64.0.0/10").Contains(ip) || netip.MustParsePrefix("fd7a:115c:a1e0::/48").Contains(ip)
}
func validTuple(t tuple) bool {
	return t.local.IsValid() && t.remote.IsValid() && t.local.Port() != 0 && t.remote.Port() != 0 && t.pid != 0 && t.id != "" && t.protocol == "tcp"
}
func near(t, reference time.Time, window time.Duration) bool {
	return !t.IsZero() && !reference.IsZero() && !t.After(reference) && reference.Sub(t) <= window
}
func validScope(s scope) bool {
	return s.host != "" && (s.engine == "codex" || s.engine == "opencode" || s.engine == "claude") && s.profile != "" && s.thread != ""
}

func inspect(e evidence) report {
	var r report
	require := func(ok bool, code string) {
		if !ok {
			r.missing = append(r.missing, code)
		}
	}
	f, i, g := e.flow, e.identity, e.grant
	require(validTuple(f.tuple) && f.exactProcess, "accepted_tuple_identity")
	require(near(f.accepted, f.observed, 10*time.Second) && near(f.observed, e.at, 10*time.Second), "accepted_tuple_freshness")
	require(f.normalTLS && f.explicitOrigin, "trusted_https_origin")
	require(f.readOnly && validScope(f.requestScope) && f.requestScope == g.scope && g.role == "observer", "explicit_read_only_scope")
	require(i.daemonVerified && i.lookupWhileOpen && i.lookupTuple == f.tuple, "same_flow_authenticated_local_whois")
	require(near(i.at, e.at, 10*time.Second) && !i.at.Before(f.accepted), "identity_lookup_freshness")
	require(i.freshnessVerified && near(i.freshnessAt, e.at, 10*time.Second), "independent_control_freshness")
	require(i.sameFlowKeyEvidence, "independent_same_flow_node_key_proof")
	require(i.tailnet != "" && i.node != "" && i.key != "" && i.user != 0 && i.user == i.profileUser, "complete_immutable_identity")
	require(i.approved && i.online && !i.expired && !i.shared && !i.tagged && !i.wireGuardOnly && !i.jailed && !i.unsigned && !i.keyExpiry.IsZero() && e.at.Before(i.keyExpiry), "current_personal_identity")
	direct := false
	for _, a := range i.addresses {
		if a.IsValid() && a.Bits() == a.Addr().BitLen() && a.Addr() == i.sourceDirectIP {
			direct = true
		}
	}
	require(direct && isTS(i.sourceDirectIP), "exact_direct_node_address")
	require(g.tailnet == i.tailnet && g.node == i.node && g.key == i.key && g.user == i.user && !g.expires.IsZero() && e.at.Before(g.expires), "current_explicit_identity_grant")
	switch e.mode {
	case "windows-kernel":
		w := e.windows
		fw := w.firewall
		require(fw.activeReviewed && fw.profileEnabled && fw.defaultInboundBlock && fw.exclusiveProgram && fw.exactLocalAddressPort && fw.exactExpectedInterface && fw.exactApprovedSource && fw.noBroaderAllow && fw.edgeTraversalDisabled && fw.policyCurrent, "effective_scoped_firewall_boundary")
		local := f.tuple.local.Addr()
		require(isTS(local) && f.tuple.remote.Addr() == i.sourceDirectIP, "direct_overlay_tuple")
		assigned, exact := 0, false
		require(w.expectedLUID != "" && w.forwardingReviewed, "interface_and_forwarding_review")
		for _, n := range w.interfaces {
			if n.address == local {
				assigned++
				exact = n.luid == w.expectedLUID && n.up && n.weakReceiveKnown && !n.weakReceive && n.forwardingKnown && !n.forwarding
			}
			if n.up {
				require(n.luid != "" && n.weakReceiveKnown && !n.weakReceive && n.forwardingKnown, "strong_host_inventory_complete")
			}
		}
		require(assigned == 1 && exact, "unique_strong_host_tailnet_interface")
		a := w.arrival
		require(a.initial && a.independentKernelEvidence && a.layer == "ALE_AUTH_RECV_ACCEPT" && a.luid == w.expectedLUID && a.tuple == f.tuple && near(a.observed, f.observed, 10*time.Second) && !a.observed.Before(f.accepted), "independent_initial_arrival_interface")
	case "existing-daemon-netstack":
		p := e.proxy
		require(f.tuple.remote.Addr().IsLoopback() && p.officialNetstackPath && p.exclusiveBackend && p.verifiedLocalComponent, "verified_protected_existing_daemon_path")
		require(p.mappingTuple == f.tuple && p.lookupWhileOpen && near(p.lookupAt, e.at, 10*time.Second) && !p.lookupAt.Before(f.accepted), "exact_tcp_proxy_mapping")
		require(p.alternateLocalDenied && p.closedMappingAbsent && !p.closedAt.IsZero() && !p.closedAt.Before(p.lookupAt) && !p.postCloseAt.Before(p.closedAt) && near(p.postCloseAt, e.at, 10*time.Second), "mapping_lifecycle_controls")
	default:
		require(false, "unverified_transport_mode")
	}
	// Independent grant key is not itself a same-flow node-key proof. Require
	// a separately reviewed trusted transport evidence item before reporting
	// readiness, even if all ordinary inventory/lookup fields matched.
	// This remains diagnostic only, with no real authorization result.
	r.reviewReady = len(r.missing) == 0
	return r
}
