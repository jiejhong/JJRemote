package ingressevidence

import (
	"net/netip"
	"testing"
	"time"
)

func synthetic(mode string) evidence {
	now := time.Now().UTC()
	local := netip.MustParseAddrPort("100.64.10.1:8443")
	remote := netip.MustParseAddrPort("100.64.10.2:54321")
	sc := scope{"fixture-host", "codex", "fixture-profile", "fixture-thread"}
	if mode == "existing-daemon-netstack" {
		local = netip.MustParseAddrPort("127.0.0.1:8443")
		remote = netip.MustParseAddrPort("127.0.0.1:54321")
	}
	tu := tuple{local, remote, 100, "fixture-flow", "tcp"}
	e := evidence{mode: mode, at: now, flow: flow{tu, now.Add(-4 * time.Second), now.Add(-3 * time.Second), true, true, true, true, sc}}
	e.identity = identity{lookupTuple: tu, daemonVerified: true, lookupWhileOpen: true, sameFlowKeyEvidence: true, at: now.Add(-2 * time.Second), tailnet: "fixture-tailnet", node: "fixture-node", key: "fixture-key", user: 42, profileUser: 42, addresses: []netip.Prefix{netip.MustParsePrefix("100.64.10.2/32")}, sourceDirectIP: netip.MustParseAddr("100.64.10.2"), approved: true, online: true, keyExpiry: now.Add(time.Hour), freshnessVerified: true, freshnessAt: now.Add(-2 * time.Second)}
	e.grant = grant{"fixture-tailnet", "fixture-node", "fixture-key", 42, "observer", sc, now.Add(time.Hour)}
	e.windows.firewall = firewallEvidence{true, true, true, true, true, true, true, true, true, true}
	e.windows.expectedLUID = "fixture-ts-luid"
	e.windows.forwardingReviewed = true
	e.windows.interfaces = []iface{{"fixture-ts-luid", 4, netip.MustParseAddr("100.64.10.1"), true, true, false, true, false}, {"fixture-lan-luid", 4, netip.MustParseAddr("192.0.2.1"), true, true, false, true, true}}
	e.windows.arrival.tuple = tu
	e.windows.arrival.luid = "fixture-ts-luid"
	e.windows.arrival.layer = "ALE_AUTH_RECV_ACCEPT"
	e.windows.arrival.initial = true
	e.windows.arrival.independentKernelEvidence = true
	e.windows.arrival.observed = now.Add(-3 * time.Second)
	e.proxy = proxyEvidence{true, true, true, tu, true, true, true, now.Add(-2 * time.Second), now.Add(-time.Second), now}
	return e
}
func TestProbeSyntheticReadinessIsNeverAuthorization(t *testing.T) {
	for _, mode := range []string{"windows-kernel", "existing-daemon-netstack"} {
		t.Run(mode, func(t *testing.T) {
			r := inspect(synthetic(mode))
			if !r.reviewReady || len(r.missing) != 0 || r.productionAuthorization {
				t.Fatalf("synthetic review fixture %+v", r)
			}
		})
	}
}
func TestProbeMissingEvidence(t *testing.T) {
	cases := []struct {
		name, mode, want string
		change           func(*evidence)
	}{
		{"firewall_broader_allow", "windows-kernel", "effective_scoped_firewall_boundary", func(e *evidence) { e.windows.firewall.noBroaderAllow = false }}, {"firewall_profile_disabled", "windows-kernel", "effective_scoped_firewall_boundary", func(e *evidence) { e.windows.firewall.profileEnabled = false }}, {"firewall_other_interface", "windows-kernel", "effective_scoped_firewall_boundary", func(e *evidence) { e.windows.firewall.exactExpectedInterface = false }}, {"firewall_stale", "windows-kernel", "effective_scoped_firewall_boundary", func(e *evidence) { e.windows.firewall.policyCurrent = false }}, {"snapshot_only", "windows-kernel", "independent_initial_arrival_interface", func(e *evidence) { e.windows.arrival.independentKernelEvidence = false }},
		{"route_not_initial_arrival", "windows-kernel", "independent_initial_arrival_interface", func(e *evidence) { e.windows.arrival.layer = "route-table" }},
		{"wrong_arrival", "windows-kernel", "independent_initial_arrival_interface", func(e *evidence) { e.windows.arrival.luid = "other" }},
		{"wrong_pid", "windows-kernel", "independent_initial_arrival_interface", func(e *evidence) { e.windows.arrival.tuple.pid++ }},
		{"reauthorization", "windows-kernel", "independent_initial_arrival_interface", func(e *evidence) { e.windows.arrival.initial = false }},
		{"weak_host", "windows-kernel", "strong_host_inventory_complete", func(e *evidence) { e.windows.interfaces[1].weakReceive = true }},
		{"unknown_interface", "windows-kernel", "strong_host_inventory_complete", func(e *evidence) { e.windows.interfaces[1].weakReceiveKnown = false }},
		{"forwarding_unreviewed", "windows-kernel", "interface_and_forwarding_review", func(e *evidence) { e.windows.forwardingReviewed = false }},
		{"duplicate_assign", "windows-kernel", "unique_strong_host_tailnet_interface", func(e *evidence) { e.windows.interfaces[1].address = e.flow.tuple.local.Addr() }},
		{"proxy_not_protected", "existing-daemon-netstack", "verified_protected_existing_daemon_path", func(e *evidence) { e.proxy.exclusiveBackend = false }},
		{"ordinary_loopback", "existing-daemon-netstack", "verified_protected_existing_daemon_path", func(e *evidence) { e.proxy.officialNetstackPath = false }},
		{"different_port", "existing-daemon-netstack", "exact_tcp_proxy_mapping", func(e *evidence) { e.proxy.mappingTuple.remote = netip.MustParseAddrPort("127.0.0.1:1") }},
		{"direct_local_allowed", "existing-daemon-netstack", "mapping_lifecycle_controls", func(e *evidence) { e.proxy.alternateLocalDenied = false }},
		{"stale_mapping", "existing-daemon-netstack", "mapping_lifecycle_controls", func(e *evidence) { e.proxy.closedMappingAbsent = false }},
		{"unknown_daemon", "existing-daemon-netstack", "same_flow_authenticated_local_whois", func(e *evidence) { e.identity.daemonVerified = false }},
		{"unknown_sameflow_key", "windows-kernel", "independent_same_flow_node_key_proof", func(e *evidence) { e.identity.sameFlowKeyEvidence = false }},
		{"stale_control_map", "existing-daemon-netstack", "independent_control_freshness", func(e *evidence) { e.identity.freshnessAt = e.at.Add(-time.Hour) }},
		{"missing_control_freshness", "windows-kernel", "independent_control_freshness", func(e *evidence) { e.identity.freshnessVerified = false }},
		{"wrong_node", "windows-kernel", "current_explicit_identity_grant", func(e *evidence) { e.identity.node = "other" }},
		{"wrong_user", "windows-kernel", "current_explicit_identity_grant", func(e *evidence) { e.identity.user = 43; e.identity.profileUser = 43 }},
		{"wrong_key", "existing-daemon-netstack", "current_explicit_identity_grant", func(e *evidence) { e.identity.key = "other" }},
		{"tagged", "windows-kernel", "current_personal_identity", func(e *evidence) { e.identity.tagged = true }},
		{"shared", "windows-kernel", "current_personal_identity", func(e *evidence) { e.identity.shared = true }},
		{"expired", "windows-kernel", "current_personal_identity", func(e *evidence) { e.identity.keyExpiry = e.at }},
		{"offline", "windows-kernel", "current_personal_identity", func(e *evidence) { e.identity.online = false }},
		{"revoked_grant", "windows-kernel", "current_explicit_identity_grant", func(e *evidence) { e.grant.expires = e.at }},
		{"wrong_scope", "existing-daemon-netstack", "explicit_read_only_scope", func(e *evidence) { e.flow.requestScope.thread = "other" }},
		{"wrong_role", "existing-daemon-netstack", "explicit_read_only_scope", func(e *evidence) { e.grant.role = "owner" }},
		{"http", "windows-kernel", "trusted_https_origin", func(e *evidence) { e.flow.normalTLS = false }},
		{"write", "windows-kernel", "explicit_read_only_scope", func(e *evidence) { e.flow.readOnly = false }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := synthetic(c.mode)
			c.change(&e)
			r := inspect(e)
			found := false
			for _, m := range r.missing {
				if m == c.want {
					found = true
				}
			}
			if !found || r.reviewReady || r.productionAuthorization {
				t.Fatalf("fixture failed closed: %+v", r)
			}
		})
	}
}
