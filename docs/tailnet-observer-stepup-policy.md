# Draft: two-layer Tailnet observer / Pocket ID step-up policy

## Current status

This is an isolated, fail-closed policy and synthetic test fixture only.
No production Gateway route, authentication middleware, listener, LocalAPI
client, UI, token behavior, existing service, network or device configuration
is changed. The evaluator and its ingress proof are package-private; there
is no production constructor for a trusted proof. No authorization path in
the live Gateway calls this package. Do not describe this as deployed SSO or
real browser/Tailnet acceptance.

## Threat and transport boundary

Tailscale's official LocalAPI WhoIs identifies the node/user for an address
(see https://tailscale.com/docs/reference/tsnet-server-api and
https://tailscale.com/docs/concepts/tailscale-identity). It is not, by itself,
proof that an arbitrary TCP connection bearing that source address traversed
an authenticated WireGuard ingress. The present JJRemote listener validates
assigned local Tailnet address and a CLI report but does not attach proven
per-connection ingress identity. Do not turn that address plus WhoIs into
automatic application authentication. Neither forwarded identity/IP headers,
source addresses, CGNAT membership, even an ordinary socket bind, nor
unencrypted dev-ts-http are sufficient.

A reviewed future deployment would need a cryptographically authenticated
overlay-terminated listener, trusted evidence that the accepted connection
is bound to the exact current node key and direct peer address, and a
standard WhoIs lookup over a trusted local daemon transport. An official
userspace tsnet listener can terminate its own overlay, but would introduce
a separate managed node, registration and policy decisions; not a substitute
for proving current existing-node macOS ingress. A platform-specific
interface-bound listener or official local ingress component must have
documented inbound guarantees, no ordinary TCP/proxy fallback or header
trust, and separate positive/negative acceptance. No such adapter is
implemented here. Do not install a listener, change ACLs, or register nodes
based on this draft.

Official Node metadata has StableID, User, Sharer, Key, KeyExpiry, direct
Addresses, MachineAuthorized, Tags, Expired and Online; StableTailnetID is
also defined (https://github.com/tailscale/tailscale/blob/main/tailcfg/tailcfg.go).
The actual Headscale/local client versions, macOS network extension ingress
properties, exact stable node and user identifiers, local daemon trust
boundary, response freshness/revocation semantics, shared/tagged
representation and expiry fields still need real authenticated verification.
If fields or trusted ingress proof are absent, refuse. No permissive fallback.
A stale local netmap during disconnected control-plane operation is a
remaining risk: evaluating WhoIs every request alone is insufficient to
prove fresh revocation. The real adapter must prove current control-plane
authorization freshness or deny, and define an explicit maximum revocation
latency with documented behavior before enabling. A compromised approved
personal node is not equivalent to a verified person at the keyboard.

## Layer 1: expressly authorized personal node, observer only

Operator supplies an explicit local grant binding stable tailnet + node ID +
user ID to an existing locally scoped observer role, exact engine/profile/
native session IDs, and revocable expiry. No automatic owner, wildcard scope,
tag/server, shared node, anonymous user, different user/node, unknown/expired
or offline device. Node key and direct owned address must match the verified
ingress; no subnet routes. Grant resolver must consult current authorization
and verify actual local role/scope, not trust client claims. Per request,
require trusted HTTPS host/origin and same-origin custom header with no CORS,
no forwarding identity; recheck daemon and grant. No authentication cookie
or recovered connection/lease assumed. Explicit read-only selection will
need a separately reviewed route-specific adapter; this policy only evaluates
one exact requested scope. Existing principal/owner/token routes remain
unaltered. No POST or DELETE is accepted by this candidate evaluator.

## Layer 2: debugging requires independent Pocket ID OIDC step-up

Per owner instruction, never translate Layer 1 identity into debug authority.
Use a maintained OIDC library, trusted HTTPS issuer/discovery, registered
client and exact HTTPS callback, authorization code + PKCE S256, state and
nonce, verifiable signatures/issuer/audience/expiry, permitted group and
explicit immutable issuer+subject mapping to an existing local debug role
and precise scopes. Group membership does not grant owner. No automatic
owner, arbitrary thread or device write. No real IdP configuration/credentials
until administrator-provided exact parameters and separate authorization.
The held OIDC draft is not a debug credential and must not be promoted.

The step-up session needs a separate server-side opaque short-lived cookie
(Secure/HttpOnly/SameSite, host-only), bound to exact node + user, subject,
local principal and explicitly authorized host/scope. Bind the selected
thread and purpose, recheck current Layer 1 proof and independently validated
step-up at every protected operation, retain existing explicit independent
exclusive write lease/fence, consent, limits and revocation. No automatic
lease recovery after refresh/reconnect, no debug grant if observer status,
node proof, OIDC session, scope or lease is missing/changed. Logout, expiry,
identity change and administrator revocation disable step-up; release associated
lease safely. Resolve ACR/auth_time or equivalent explicit fresh-login policy
with the IdP administrator; ordinary cached SSO without verified fresh step-up
does not establish debugging consent. Separate local token transition remains
unchanged until a reviewed migration. Do not use source IP or tag as credential,
persist owner token, or change TS HTTP dev behavior.

## Test matrix (current vs future)

Current: isolated synthetic WhoIs and trusted-ingress proof fixture, real
localhost TLS HTTP client transport (synthetic overlay connection only).
Positive exact node/user/scope plus negatives for absent proof/key, wrong
address/node/user/tailnet, shared/tagged, anonymous, expiry/no expiry,
offline/unknown, non-approved, subnet address, revoked grant, wrong scope,
owner, HTTP, missing header, cross-host/origin/site, forwarded identity,
bad explicit authorization, POST/DELETE, malformed response, daemon outage.
Recheck same synthetic TLS connection across grant removal and daemon loss:
fail closed, no cookie. Existing full tests remain independent.

Future real ingress review: authenticated actual personal node and allowed
scope; unapproved node/UserID mismatch/shared/tagged; no valid ingress from
ordinary TCP/untrusted proxy/HTTP; control-plane/daemon outage and revocation;
direct address/key and re-auth changes. Confirm no side effects, no actual
device or debug execution, and no exposure of personal sessions. Actual
browser only after trusted HTTPS ingress and explicit UI scope are approved.

Future step-up acceptance with synthetic issuer before live: forged or wrong
issuer/audience/signature/state/nonce/PKCE, expired token, missing group,
unknown subject, insufficient role/scope, mismatched node/user, failed
fresh-auth requirement, cross-origin CSRF, cookie replay/logout/revoke/
expiry/restart; owner must not be assigned; two concurrent browser clients
cannot gain two write leases, stale fence rejected, wrong thread/host and
existing unapproved device paths denied, no auto restore on refresh or
reconnect. Then separately verify configured live IdP with owner-approved
disposable scope. No real credential or private data in code/test/example.
