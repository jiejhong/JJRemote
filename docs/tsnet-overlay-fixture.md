# Draft: real overlay transport, synthetic isolated tsnet observer

Companion fixture to the document-only ingress plan and PR18 policy. No
production Gateway code, dependencies or authorization entry point is
changed. No existing Tailscale daemon, Headscale, Pocket ID, actual
credentials, personal session, application listener or device is contacted.
No real node is registered, certificate requested, or network setting
changed. This independent Go module pins official Tailscale v1.104.7,
whose upstream Go requirement is 1.27.4; root JJRemote Go1.23 is unchanged.

The official upstream
[tsnet tests](https://github.com/tailscale/tailscale/blob/v1.104.7/tsnet/tsnet_test.go)
use a local fake control server, DERP and STUN. We use the same exported
test components under an enforced loopback-only Linux user/network
namespace. Runtime starts with sanitized environment and disposable HOME,
each node has independent temporary state and in-memory store, and its
control URL and synthetic key are explicitly bound to the localhost test
control. There is no actual daemon access. The fixture fails if namespace,
temporary HOME or loopback-only checks fail. Ordinary CI root tests do
not execute the nested module. A separate CI job builds and vets the
fixture, then executes normal and race binaries only in the isolated
namespace; it fails rather than falling back onto a normal network.

## Evidence

Two subtests (separate synthetic networks, four ephemeral tsnet nodes
each) use genuine userspace overlay TCP listeners and TLS with locally
generated certificate/root pinned to fixture clients only. The accepted
overlay connection is inspected by the official LocalClient.WhoIs API.
A separately specified synthetic grant compares exact stable tailnet,
node, current key, user, direct assigned address, approval, tag/share,
expiry/online and exact read-only thread scope; no arbitrary header or
source IP alone is accepted. No data beyond a fixed read-only string.
The fake control fixture explicitly populates StableTailnetID and
KeyExpiry, which its upstream default omits; no inference that the real
deployed Headscale supplies them.

Positive: exactly one successful read from explicitly allowed personal
node. Negative: a different user and node, same-user but different node
(second subtest), tagged node, wrong thread, POST, forwarding header,
foreign origin, local grant revocation, and control-plane retagging
after the initial allowed request. No writes or debug leases. The
test waits for the actual daemon WhoIs view of the synthetic retagging
before checking denial; this demonstrates denial after observed update,
not a real deployment's refresh/revocation SLA.

This is real overlay transport with local fake control-plane metadata,
not real Tailnet membership or an existing native-daemon/macOS/Windows
acceptance. The fixture validates the official tsnet API on its own
userspace listener; it does not export an independent per-flow signed node
claim for arbitrary OS sockets, nor prove freshness under a live control
server. Do not convert this test into production auth or replace PR18
fail-closed conditions. Existing daemon path remains the preferred
option after proof; a separate real tsnet node would require additional
owner/admin registration, certificate/domain and authorization decisions.
No real browser path was attempted. Pocket ID work remains paused.

## Run only in isolated Linux

Build the independent module with Go1.27.4 and standard dependency
verification. The CI workflow documents the isolated execution. No
unrestricted test invocation with the enable flag is accepted. Normal
Go tests intentionally skip the fixture unless the explicit flag is set;
when set, the runtime requires the private temporary HOME and only
loopback interface. Do not point any part at an actual control server.
