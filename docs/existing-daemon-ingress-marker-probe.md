# Existing-daemon ingress marker evidence probe (offline fixture)

The target is the existing Tailscale address of the development host,
with the existing daemon and existing client node on the same authorized
network. Do not register new nodes, change network mode, request certificates,
change interfaces, install WFP drivers/filters, modify ACLs or start new
services. This follow-up to PR20 is **offline diagnostic code and a proposed
marker test**, not an authenticator. The nested module is fixture-only
and performs no system calls, packet capture, daemon requests, sockets,
actual identity lookup, external connection or service configuration.
No production gateway/root dependencies or real parameters are included.

## Pinned upstream findings

Official v1.104.7 source:
- [tailscaled netstack setup](https://github.com/tailscale/tailscale/blob/v1.104.7/cmd/tailscaled/netstack.go):
  general local-address netstack processing is conditional on userspace-only
  networking. [Inbound selection](https://github.com/tailscale/tailscale/blob/v1.104.7/wgengine/netstack/netstack.go)
  also intercepts selected daemon-owned ports even in TUN mode. Ordinary
  host TCP is not automatically that path.
- For actual local TCP netstack forwarding, the daemon registers the
  temporary backend-side source address/port, associated with the original
  Tailnet peer address, in its [ProxyMapper](https://github.com/tailscale/tailscale/blob/v1.104.7/proxymap/proxymap.go)
  and unregisters it when forwarding ends. The stable
  [WhoIsProto API](https://github.com/tailscale/tailscale/blob/v1.104.7/client/local/local.go)
  accepts exact TCP address/port; [daemon resolution](https://github.com/tailscale/tailscale/blob/v1.104.7/ipn/ipnlocal/local.go)
  first resolves a direct Tailnet address, then consults the mapping for
  non-Tailnet addresses with nonzero port. This is meaningfully different
  from believing a client's forwarded HTTP header or querying IP alone.
  The mapping source has a registration timing issue handled by bounded
  lookup retries. Neither the mapping nor a cached netmap is a signed
  independent per-flow node-key assertion.
- [Serve's explicit TCP forwarder](https://github.com/tailscale/tailscale/blob/v1.104.7/ipn/ipnlocal/serve.go)
  has a distinct implementation; its source still notes separate mapping
  registration work. It is not evidence that TCP Serve produces a
  ProxyMapper identity. Its HTTP reverse proxy generates user login/name
  and forwarded source from its own ingress context, but not a protected
  immutable per-flow node/key claim for an arbitrary backend. No arbitrary
  PROXY or identity header may be trusted. Protected backend capability
  and actual TLS/CertDomains must be independently established before
  investigating HTTP Serve.

Thus the existing daemon netstack path may be a useful candidate **only**
if it is already the actual operating mode, and the marker test
demonstrates verified protected local forwarding and exact live mapping.
Do not change Windows/macOS daemon mode to obtain the test. Windows
kernel/TUN and macOS Homebrew/standalone client flavors must be checked
individually; version alone is not evidence of path. If the host uses a
normal TUN, a positive direct-address WhoIs result is expected but does
not prove the actual socket entered via trusted overlay.

## Read-only observation plan (separate explicit permission before activity)

A. Inventory (no listener/config change): existing official client exact
version and variant, daemon mode and assigned interface, status/profile
online, existing authorized TLS certificate domain and private origin.
Do not record machine keys, access tokens, full status JSON or personal
peer inventory. Confirm actual certificate domain and normal trusted
HTTPS; if none, report blocked, do not use HTTP. Confirm expected
application PID and already-approved isolated marker target before any
flow observation.

B. Existing marker traffic: for a separately authorized dedicated synthetic
marker, correlate only its real accepted local/remote TCP tuple and owning
PID, start time/flow identity, initial actual arrival path, and trusted
local daemon WhoIsProto("tcp", accepted peer addr:port). Use exact tuple
derived from accepted socket or OS owner table, never input from a request
header, client-supplied IP/port or DNS. If observed through the official
daemon netstack, check the actual backend remote loopback tuple while
the flow is open; negative local-direct control and mapping absence after
close are required. Record whether official daemon LocalAPI exposes the
expected immutable StableID/UserID/Key/address and known approval/tag/
share/expiry; compare to explicit local observer grant. For a TUN direct
remote address, the same lookup is identity metadata only; require separate
trusted arrival and actual per-flow binding evidence.

C. Windows: [strong-host inventory](https://learn.microsoft.com/en-us/windows/win32/api/netioapi/ns-netioapi-mib_ipinterface_row)
is necessary, not sufficient. Read-only [TCP owner table](https://learn.microsoft.com/en-us/windows/win32/api/iphlpapi/nf-iphlpapi-getextendedtcptable)
contains addresses/ports/PID but no initial arrival interface. Route
lookup is not ingress evidence. Microsoft defines
[WFP ALE receive/accept](https://learn.microsoft.com/en-us/windows/win32/fwp/ale-layers)
and [initial arrival LUID](https://learn.microsoft.com/en-us/windows-hardware/drivers/network/filtering-condition-identifiers).
A separately authorized minimal marker diagnostic should provide exact
initial flow tuple/PID/interface LUID and correlate to verified official
driver/daemon accepted overlay path; if only a current snapshot or route
is observable, stop. WFP callout identifiers are not a supported general
user-mode API for every accept; do not install drivers/filters to force
this evidence. Existing narrow diagnostic source may be considered only
with separate approval; a one-off trace alone is not continuous runtime
enforcement. Actual macOS variant likewise needs its own trusted inbound
evidence, not Windows' strong-host inference.

D. Negative marker controls: different authorized Tailnet node not granted
the application scope, same user with different node, no current grant,
tag/server/shared/expired node, wrong host/thread, ordinary local direct
connection, untrusted forwarded identity, unrelated interface/no initial
arrival proof, stale tuple and closed mapping, changed identity/profile/
node key, daemon/control-plane loss or stale revocation view. No failure
should be treated as approval. Use ordinary authorized connections only,
not spoofed packets, exploit reproduction or unrelated network probes.
Require independent same-flow key proof and freshness/revocation evidence,
not simply a lookup that happened to match successful addresses.

E. If no protected marker exists, ask the owner and admin separately before
starting even an isolated temporary fixture. Only one explicitly selected,
unused private host port and synthetic read-only resource, pre-authorized
specific personal source and deny control, time-limited, no Agent/device
access or public Funnel. Snapshot prior config, confirm any TLS origin and
protected backend allocation first. No broad network/ACL grant. Do not
add a temporary Serve TCP port assuming it creates ProxyMapper entries;
pinned source does not support that inference. Serve HTTPS requires
confirmed provider certificate capability and a local protected entry
with same-flow identity proof. Only if officially supported and approved
may a separate marker route be proposed; roll back only the dedicated
test route/listener and verify prior configuration unchanged. No global
reset/upgrade, new node or service exposure in this draft.

## Offline checker and validation

The two synthetic evidence profiles model Windows strong host + exact
initial WFP receive/accept evidence and existing-daemon protected netstack
mapping. The checker correlates the exact local/remote address+port,
PID, flow identity, protocol, times, expected interface, identity lookup,
scope/role, explicit grant and independent control freshness. Any field
missing or mismatching results in named evidence gaps. The netstack profile
requires live mapping, negative local-direct control and absence after
close; it is an after-the-test review report, not runtime authorization.
The Windows profile requires independent initial arrival evidence and
review of forwarding/strong-host state. Both require separately verified
same-flow peer key evidence, not inferred from lookup or self-reported
headers. Fixtures simply supply synthetic evidence fields; their booleans
do not establish trust outside a reviewed collector. Output can only say
ready for manual review; production authorization is always false. The
10-second synthetic timestamp window is an example test bound, not a
real-world revocation SLA.

Run tests from tests/ingressevidence. Independent CI tests/vets across
Linux, Windows, macOS, race on Linux/macOS. Root production tests do not
traverse nested module. No actual listener was opened for this work.
Pocket ID remains paused; no debug permission changes.

## Windows existing adapter + narrowly scoped firewall marker proposal

A Windows-specific minimal marker route could be safer than a new Serve
configuration if the owner separately approves it. This is not a current
production option. Microsoft's official
[Windows Firewall rules](https://learn.microsoft.com/windows/security/operating-system-security/network-security/windows-firewall/rules)
and [NetSecurity interface filters](https://learn.microsoft.com/powershell/module/netsecurity/get-netfirewallinterfacefilter)
describe interface-specific matching and the effective policy store. The
administrator must verify the active merged policy, not simply a newly
created local rule. Default inbound block, enabled profile, exact enrolled
adapter, single local TS address/port and approved marker executable and
exact approved client address prefilter are all required. InterfaceAlias
and remote address filters reduce the exposure but are not authentication.
An explicit broader allow elsewhere, disabled or excluded interface
profile, conflicting higher-precedence GPO, local rule merge restriction,
forward/redirect/virtual switch behavior, edge traversal or unknown
address-family policy invalidates the test. An explicit broad block
overrides an allow: do not create a blanket rule then guess at precedence.
If present policy does not provide the isolation without altering shared
policy, stop and seek another approved plan.

Required approvals before a marker is enabled:
- The owner and administrator approve exactly one previously unused,
  nonproduction marker port, one explicit TS adapter/local address and
  address family, exact dedicated marker executable and one approved
  personal client, read-only fixed synthetic response, short fixed test
  window, no native history or debugging. No wildcard binds or broad
  inbound grants. The existing JJRemote port/process remains unchanged.
- Approve temporary firewall exception only if a read-only ActiveStore
  review proves the profile is enabled/default-block, interface allowed,
  no competing broad rule, and the actual resulting policy for this
  single program/address/port is restricted to the specified interface.
  No global firewall changes, no disabling profile, no changes to
  existing rules, route, daemon or ACL. No persistent exception.
- Approve narrow temporary diagnostic for the marker flow if existing
  read-only OS metadata cannot establish the actual initial interface;
  no new driver/filter/agent, no general traffic capture. Use normal
  trusted HTTPS origin/cert already available for test, or stop pending
  separate certificate authorization. Raw IP or transport encryption
  alone is not browser HTTPS.

Acceptance uses only legitimate connections in the approved test:
approved existing TS personal node on that address/port must produce its
own exact stable node/user/key WhoIs and show one scoped fixed response,
and local ordinary LAN path/other interface and a second ungranted node
must be denied. A firewall-denied node demonstrates network isolation,
not application authorization; separate local fixture proves handler
denies wrong node even if transport is permitted. Confirm exact TCP
accept tuple/PID and independently verified initial WFP arrival LUID,
current authenticated official daemon path, direct owned address and
node identity/key bound to this flow, current local observer grant plus
freshness/revocation evidence. Verify no broader path, no user data/
debug endpoints, and no continued access after allowed grant is removed.
Audit effective policy and interface state throughout, not only once.
Do not use crafted traffic or test unrelated hosts. If a single accepted
flow cannot be independently bound, control-plane freshness is unknown,
or the OS policy can be bypassed by alternate ingress, the marker is not
an acceptable production authentication path.

Rollback is narrowly limited: stop the dedicated marker process, remove
only the uniquely named temporary exception created and authorized for this
test (if present), stop only its own diagnostic session, verify the port
is no longer listening and effective profile/rules and existing service
unchanged. Do not reset firewall or Serve. Record pass/fail and redacted
provenance. This proposed marker has not been configured; the checker
adds mandatory effective-firewall evidence and regression cases for
broader allow, inactive profile, wrong interface and stale policy.
