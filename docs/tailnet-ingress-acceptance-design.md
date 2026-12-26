# Proposed acceptance gate: existing Tailnet daemon ingress

**Design only. Not a deployment or a new authentication path.** This note
supplements the isolated PR18 observer policy and PR19 debug step-up
fixture. Neither is attached to Gateway production routes. Do not enable
Serve, request certificates, alter ACLs/DNS/Headscale, register nodes, or
configure a real IdP as part of this note. No internal hostname, concrete
node/user identifiers, private key or actual credential belongs in this
document.

## Objective and recommended order

A user on a specifically authorized personal Tailnet node should open a
private observer page in a normal browser without typing the JJRemote
token. Only the exact locally granted host, engine, profile and native
session can be observed. Debugging is a separate, explicit fresh Pocket ID
authentication and existing exclusive scoped lease/fence. Server/tagged,
shared, unknown, revoked, expired and out-of-scope nodes are denied by
default. No automatic owner, writes, lease renewal/reattachment, or
permission inheritance from network membership.

Evaluate the already installed official daemon first. Do not create a new
node just to bypass an unproved platform boundary. For now existing
Bearer operation remains unchanged; no passwordless production page is
available, and HTTP development is not a substitute.

## What official Serve actually provides

Official [Serve documentation](https://tailscale.com/docs/features/tailscale-serve)
describes private Tailnet exposure and daemon-generated user identity
headers. It recommends a localhost-only backend when trusting those
headers; that reduces remote exposure but does not authenticate the local
process invoking the backend. It does not directly provide a stable
NodeID + UserID + node public key for every backend HTTP request.

Pinned [Tailscale v1.104.7 Serve implementation](https://github.com/tailscale/tailscale/blob/v1.104.7/ipn/ipnlocal/serve.go)
is especially relevant. Its HTTP reverse proxy regenerates official
identity headers from the daemon's connection context and WhoIs lookup,
and suppresses user identity for tagged/Funnel connections. The forwarded
source address is derived from the daemon context; the user identity
headers contain display/login information, not a signed exact per-flow
stable node/key claim. The TCP forwarding source includes a note that
identity-registration integration is not complete there. Do not assume
ordinary forward-proxy or TCP backend sockets have a documented trusted
source-to-node mapping.

This makes official Serve a **candidate for authenticated ingress**, not
a sufficient application identity decision by itself. A generic reverse
proxy, unverified local process, direct backend URL, arbitrary
X-Forwarded-For/Tailscale identity headers, CGNAT address and merely
binding a socket to the local TS IP are not authentication roots.
A forwarded user name is not an immutable local user identifier and
does not exclude another device with the same account. A MAC/network
interface or TLS certificate on the server is also not proof of the
client's exact node/key.

The [v1.104.7 code](https://github.com/tailscale/tailscale/blob/v1.104.7/ipn/ipnlocal/serve.go)
also implements a local Unix-socket reverse-proxy backend. Availability
depends on platform/package variant and release. The current
[official documentation](https://tailscale.com/docs/features/tailscale-serve)
and [changelog](https://tailscale.com/changelog) identify macOS sandbox
limitations, including removal of socket/path serving in the newer
standalone variant. Verify the **actual installed** variant on every
host; don't infer from a generic CLI build or version string. A Windows
daemon's supported private backend channel and kernel-authenticated
process-identity mechanism must likewise be verified. Do not invent a
named-pipe/identity-header protocol.

Relevant official [security bulletins](https://tailscale.com/security-bulletins)
identify Serve TLS and Unix backend security fixes in v1.104.4 or newer;
the installed versions must be reviewed against current vendor guidance
before considering a protected fixture. Never forward to LocalAPI or
privileged sockets. Do not treat an old build or different package
variant as evidence.

## Candidate protected local ingress boundary

Preferred investigation: official private Serve HTTPS -> exclusively
protected local backend channel -> read-only test page only. The channel
must be accessible only to the expected trusted host component (verified
OS peer credentials and explicit daemon/service identity; protected
directory/socket or equivalent OS mechanism). The receiver must not have
a separate reachable TCP or alternate ingress path that accepts the same
metadata from ordinary clients. Local administrator privilege is outside
the app's threat boundary, but ordinary local applications and other
accounts must not be implicitly trusted. Never accept metadata from a
browser/client-selected proxy or unverified local caller.

On that verified protected channel only, evaluate whether the official
daemon can provide immutable stable node and user IDs, actual peer node
key, directly assigned source address, current approval/expiry/tag/sharer
state, and proof that these belong to **the same accepted overlay
connection**. Compare a trusted official LocalAPI WhoIs response with
the daemon's independently bound connection evidence. Source IP lookup or
display login match alone cannot establish that binding, particularly
across node/address/key changes and control-plane reconnect. Confirm
network profile/control-plane identity, fresh revocation semantics and
maximum revocation latency. When any evidence is missing or stale, reject.

The [official WhoIs structure](https://github.com/tailscale/tailscale/blob/v1.104.7/tailcfg/tailcfg.go)
describes node/user metadata; LocalAPI may report a cached netmap.
[tsnet docs](https://tailscale.com/docs/reference/tsnet-server-api) show
WhoIs on connections accepted by its own overlay listener. The latter is
not proof for arbitrary kernel TCP sockets or HTTP forwarding headers.
In the existing-daemon path the exact protected per-flow identity and
freshness remain **unverified**. We will not reduce the PR18 policy
condition to an address lookup simply to obtain passwordless access.

## HTTPS and Headscale capability gate

MagicDNS enables name resolution; it does not itself provide a trusted
server certificate. The existing read-only status check reports no
certificate domains advertised and no Serve configuration. That is a
practical blocker, not permission to use raw HTTP or disable TLS.
Serve needs a certificate valid for the selected browser DNS origin,
with normal trust/hostname verification and renewal.

Do not confuse Headscale's own coordinator HTTPS certificate with
certificates for individual Tailnet nodes. Version-specific evidence is
important: [Headscale v0.29.8 DNS docs](https://headscale.net/0.29.8/ref/dns/)
and [v0.29.8 config example](https://github.com/juanfont/headscale/blob/v0.29.8/config-example.yaml)
describe MagicDNS/extra records and the coordinator's own TLS, but do not
document the node certificate setting. The newer
[Headscale development DNS docs](https://headscale.net/development/ref/dns/)
describe an optional DNS challenge provider and node certificate issuance
for Serve/tsnet. Development documentation is not proof that the deployed
release supports it. The admin must confirm the actual release/build,
available certificate domain capability, a controlled DNS origin,
normal browser trust chain and renewal policy. Provisioning or upgrading
requires separate approval. No certificate issuance or DNS edits are
requested in this note.

## Alternatives and decision

| Path | Decision |
| --- | --- |
| Existing daemon private Serve HTTPS + proven exclusive protected backend + same-flow node/user/key/WhoIs evidence | Preferred investigation, only if every gate can be demonstrated |
| Existing daemon ordinary localhost HTTP proxy / direct TS IP TLS listener | Not sufficient for automatic verified identity |
| Generic reverse proxy with identity/source headers or insecure HTTP | Rejected |
| Official tsnet userspace overlay listener | Documented separate-node alternative, requires explicit registration, host authorization, TLS certificate and owner approval; not started |
| Existing application bearer | Unchanged transition; not a passwordless observer solution |

If official Serve cannot supply a protected channel and binding on the
installed platform, do not expose a weakened observer page. Return the
specific incompatible capability and discuss an authorized alternative.

## Minimal later acceptance (explicitly authorized staged fixture only)

**Before any activity**, administrator confirms installed variants and
patch levels, Headscale feature/cert capability and live revocation
semantics; provision exact HTTPS private test origin through an approved
process. Identify one authorized personal node + exact locally scoped
disposable read-only observer, one deny control node/user, and isolated
read-only sample data. No personal native history, actual devices or
remote operation. Verify existing ACL scope privately; no blanket grants,
new nodes or public Funnel.

Stages:
1. Inventory only: actual daemon build/OS variant, advertised certificate
   capability, documented protected local backend type, local peer
   credential verification and rights. If unavailable, stop.
2. Authorized isolated fixture: prove external browser certificate chain/
   hostname, private origin only, authenticated official ingress and local
   protected channel. Backend not accessible from alternate ingress.
   Establish source-to-node/user/key binding and correct identity
   freshness. Never return raw identity/headers to a public page.
3. First positive: approved personal node opens read-only page without
   a bearer token, sees only its exact assigned fixture scope after
   explicit selection. No automatic connection creation on page load,
   no debug lease and no actual agent/command access. Refresh continues
   only while current identity/grant remain valid; leaving view ends
   observation state.
4. Negative controls: unapproved/same-account-but-different node,
   different user, revoked/expired/offline/shared/tagged, wrong host/
   engine/profile/thread, ordinary HTTP/direct backend or untrusted
   proxy metadata, cross-origin request, stale identity after node
   change and daemon/control-plane loss. All must fail closed; no
   fallback to IP/headers. Confirm no writes or tickets or debug lease
   from Layer 1. Recheck pre-existing authenticated token behavior.
5. Record observed timing of revocation/freshness and explicit teardown;
   stop only the dedicated fixture, restore its pre-test configuration
   without affecting existing services. Capture redacted pass/fail and
   platform/version provenance, no private identifiers or credentials
   in public repo.

Only after these results are independently reviewed should a restricted
integration be designed. PR18 and PR19 are fixtures, not successful
actual ingress.

## Separate debug step-up

Use the independently reviewed PR19 design, not the observer grant as a
debug credential. Confirm actual Pocket ID release and registered client
requiring re-authentication, exact trusted issuer/redirect, permitted
group, immutable issuer+subject-to-local-scope mapping. Existing browser
SSO must still lead to a genuinely fresh Passkey ceremony with signed
freshness evidence. A login redirect or group alone is not consent.
Keep explicit exact thread and original single debug lease/fencing,
revocation and operation-level authorization. First verify synthetic
fixture, then separately authorized real authentication test with no
device or Agent commands. If provider claims/freshness or ingress proof
cannot be verified, deny debug access.

## Windows native interface evidence (additional candidate, not acceptance)

Microsoft's [MIB_IPINTERFACE_ROW](https://learn.microsoft.com/en-us/windows/win32/api/netioapi/ns-netioapi-mib_ipinterface_row)
and [Get-NetIPInterface](https://learn.microsoft.com/powershell/module/nettcpip/get-netipinterface)
documentation confirms Windows strong-host receive behavior: a packet
destined to an address assigned to a different interface is not normally
accepted there. A read-only inventory has confirmed the selected local
Tailnet address is uniquely assigned, Tailnet weak-host receive and
forwarding disabled, and other connected interfaces have weak-host receive
disabled. This is stronger evidence than merely finding a local TS address.
An additional connected interface has forwarding enabled; no setting was
changed, and forwarding/virtual-switch/redirect paths must be reviewed
rather than assumed safe. This snapshot is not an accepted connection
or per-flow node-key attestation.

If the owner separately approves an isolated Windows fixture, first verify
the actual interface identity (stable interface LUID plus current address,
not only a changeable interface index), both address families and applicable
compartments, strong-host receive and redirect/forwarding configuration;
reject unknown or changing states. A read-only observer endpoint would
require a normal trusted HTTPS origin, exclusive literal local interface
binding, and platform evidence that the actual accepted flow originated
through the expected official TS ingress, not merely that GetLocalAddr
contains a Tailnet address. Microsoft documents a connection-accept
observation point in [WFP ALE layers](https://learn.microsoft.com/en-us/windows/win32/fwp/ale-layers)
and distinguishes initial arrival interface from later routing in
[filtering identifiers](https://learn.microsoft.com/en-us/windows-hardware/drivers/network/filtering-condition-identifiers).
These are candidate sources for an independent capture/correlation during
an authorized fixture; availability from the actual Windows user-mode
diagnostic interface must be verified. Missing/ambiguous metadata is a
failure, not a reason to infer the interface. A one-time packet trace is
diagnostic evidence, not ongoing application enforcement.

Correlate the actual accept tuple, trusted initial arrival interface,
official daemon's authenticated WireGuard connection and contemporaneous
current node/user/key/direct-address identity and authorization. Obtain
documented guarantees from the official daemon/driver for identity binding;
if only an interface or an IP-to-WhoIs lookup is available, do not claim
proof of the same peer/key or issue credentials. During separately approved
fixture acceptance, include legitimate ordinary LAN clients (cannot open
the test endpoint), another TS node not granted access, valid node with
different scope, revoked/expired identity, profile/address/key change,
daemon/control-plane unavailability, and absence of valid ingress proof.
No spoofing attempts against real hosts, driver installation, new WFP
filter, global packet collection, routing/ACL/interface modification or
live listener is authorized by this design. Use narrowly scoped fixture
evidence only, then remove any temporary authorized diagnostic collection.

If Windows provides adequate documented ongoing connection-level proof
and a normal trusted certificate, it can offer a direct Windows-specific
observer route without assuming Serve socket support. Otherwise retain
the official protected Serve investigation or seek separate approval for
a controlled tsnet node. macOS does not inherit this Windows guarantee.
The current priority is observer-only; Pocket ID step-up work is paused
until the owner and administrator revisit its configuration.
