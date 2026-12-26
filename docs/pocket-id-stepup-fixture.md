# Draft: Pocket ID fresh debug step-up (fixture only)

This branch is intentionally independent of PR18 and the held earlier OIDC
draft. No production gateway route, CLI option, UI, listener, LocalAPI
adapter, real IdP call, device, agent, command, or actual thread access is
added. Separate nested fixture-only Go module (no root dependency changes). Package-private code models a trusted synthetic ingress proof and
exact scoped local grant. The existing token and exclusive debugging routes
are untouched; no new real debugging authorization exists.

## Candidate behavior

- Start requires an operator-selected exact host/engine/profile/native
  thread, local explicit non-owner debug grant, trusted current personal
  node/user/tailnet/key proof. No IP- or header-derived identity.
- Standard go-oidc and oauth2 libraries perform discovery and authorization
  code flow with PKCE S256, state, nonce, exact HTTPS callback,
  prompt=login/max_age=0. No global certificate/proxy alteration.
- Callback consumes one-time state tied to the browser's short-lived Lax
  flow cookie, same verified peer + grant, then verifies RSA JWT signature,
  issuer, exact audience/authorized party, expiry, nonce, mapped subject
  and explicitly permitted group. Reject absent/wrong authentication method.
  This fixture deliberately requires signed auth_time strictly after
  the one-time request's integer-second timestamp, not in the future,
  so ambiguous same-second timing fails closed. Real provider AMR / fresh
  authentication policy must be verified independently; the fixture's
  fictional method string is not a claim that Pocket ID emits it.
- Separate opaque 256-bit local session credential (server hash lookup),
  Secure HttpOnly host-only SameSite=Strict cookie. Five-minute absolute
  expiry capped by signed expiry and grant expiry; no access/ID/refresh
  token delivered to the browser or stored in session state. Per-operation
  same verified peer and current exact local scope/role/subject/expiry grant,
  strict same-origin custom header, no forwarded identity. No implicit lease.
- Fixture mock leases enforce one holder for exact scope, explicit
  selection, monotonically increasing fence, exact session/lease/fence
  match. Mock action increments only an in-memory counter. Logout/revoke/
  expiry block subsequent requests; release invalidates old fence.
  No real lease reuse/recovery or operational privilege is enabled.
- No production use until actual PR18 trusted overlay ingestion, freshness
  and revocation semantics are independently validated. Ordinary TCP/IP plus
  WhoIs, identity headers, tagged node and plain HTTP are not sufficient.

## Actual synthetic verification

Go test fixture launches two actual local HTTPS servers, with ephemeral RSA
key, signed JWT, PKCE verification and synthetic explicitly configured
node/user/role/scope. Tests cover valid flow; old/same-second SSO, missing/
future auth_time, missing/wrong method, bad signature, issuer, audience,
subject, group, nonce, azp, expiry, state, PKCE, callback replay; loss of
trusted node/user/grant and non-personal node; logout/expiry; wrong scope,
lease/fence, CSRF and two competing sessions. Mock counter increments exactly
once. Never invokes real Agent or hardware.

Optional browser fixture: install locked web dev dependencies; then run
from tests/stepupfixture: JJREMOTE_STEPUP_BROWSER=1 go test ./... -run TestChromiumSyntheticStepup.
Set JJREMOTE_STEPUP_CHROMIUM to a compatible local Chrome/Chromium executable
only if Playwright's pinned browser is unavailable. It opens a new isolated
temporary browser profile and restricts requests to the exact two local
fixture HTTPS origins. Chromium recognizes only the test certificate SPKI
pin, not a global TLS exception. The user explicitly clicks a synthetic
fresh-passkey confirmation (not real WebAuthn); callback, secure/HttpOnly
cookie, explicit lease, mock counter and logout/rejection verified in real
Chromium. Browser fixture does not establish real cross-site Pocket ID,
transport identity, provider claims or production UI behavior.

## Required live review, not performed

- Administrator-supplied, independently verified exact HTTPS issuer,
  discovery, client registration, callback and allowed groups; no secret
  in browser/source/log. Existing Pocket ID official "Requires
  re-authentication" client setting must be enabled and verified for deployed
  version. Test existing IdP browser SSO then prove a new actual Passkey
  ceremony on each debug step-up and independently verify the signed
  auth_time/method or equivalent documented evidence. If unavailable, deny.
  A generic prompt/login redirect alone is not proof.
- Verify trustworthy ingress on actual macOS/Headscale node and fresh local
  node/user association, no IP/HTTP-header trust, explicit local mapping and
  revocation. Tag/shared/server/default unknown remain denied. No automatic
  owner or resource grants, no network changes or new node enrollment.
- Explicitly authorized and separately reviewed mapping of immutable
  issuer+subject and node identity to existing principal/finite scopes.
  Existing debug lease/fencing and operation-specific checks remain
  mandatory. The test lease is not a replacement. Validate concurrency,
  revoke/timing including in-flight requests, real browser CSRF, stale
  session/grant, node rotation, relogin and explicit user consent before
  integrating a restricted real scoped fixture; no actual device/agent
  access without a separate approved acceptance.

CI: dedicated stepup-fixture workflow tests the nested module on Linux,
Windows and macOS (race on Linux/macOS). A distinct Linux job installs
pinned Chromium and sets the explicit browser flag, so missing browser or
fixture failure fails CI. Local default Go tests skip browser explicitly;
root Go tests intentionally do not traverse this separate module.
