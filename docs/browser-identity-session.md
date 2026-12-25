# Candidate: short-lived HTTPS browser identity

This is a read-only directory identity candidate, not general passwordless operation, a new debugging credential, or a deployed feature. The original explicit owner/user Bearer authentication remains required for every write, connection, stream-ticket, device operation, and native debugging lease. No previously authorized connection or lease is restored by a cookie.

## Contract

Use only on the Gateway's existing trusted HTTPS transport. No forwarded scheme/header substitutes for direct TLS. Existing Host, overlay and origin controls remain in force. Use browser fetch with credentials: "same-origin", cache: "no-store", and custom X-JJRemote-Browser-Session: 1 header. For mutations, the browser's genuine Origin must exactly match the request origin; no cross-origin CORS access.

* Explicit opt-in POST /api/v1/auth/session with existing valid Bearer authenticates the same principal using the existing validator. Returns principal ID/role, UTC expiresAt and mode read_only_directory.
* GET /api/v1/auth/session returns current identity and expiry or 401. Session lasts at most 30 minutes after issuance, not rolling.
* DELETE /api/v1/auth/session revokes server-side credential and clears browser cookie. Bearer auth remains unaffected. Login with a prior recognized cookie rotates and revokes that session.
* Independent 256-bit random opaque host-only __Host-jjremote-session Cookie: Secure, HttpOnly, SameSite=Strict, Path=/. No original bearer in body, URL, cookie or localStorage. Only SHA-256 lookup key, original scoped principal, exact origin and expiry are held in bounded process memory. Restart invalidates all cookies. No cross-host transfer; user/owner config changes requiring restart invalidate sessions.
* Cookie-only access solely GET /host, /agents, /agents/{engine}/sessions (original principal scope), and owner GET /sessions, /plugins, /agent-engines (all under /api/v1). Other routes retain existing Bearer-only authorization. Bad Bearer never falls back to cookie. UI must distinguish read-only mode and prompt explicitly for the required credential before connecting, viewing connection history, or controlling any agent. No auto-refresh of observer/debug leases. Does not yet provide observer reconnection or complete workbench restoration.
* Replay after expiry, logout, rotation, process restart or on another origin is rejected. Theft while still valid cannot be completely prevented by this protocol: TLS, browser protections, short lifetime and immediate logout limit exposure. No IP-based identity.

## Explicit Tailnet HTTP development

HTTPS is required; do not weaken Secure or Origin checks, interpret a Tailnet address as authorization, or install global trust/network changes. HTTP development keeps old explicit bearer in current tab memory only. To reduce repeated typing safely on HTTP, keep the tab alive or use a user-managed password manager's explicit fill of the existing credential. Future durable login must first obtain a trusted HTTPS origin and per-device explicit authorization, with separate scoped observer/debug consent. No automatic debug authority inheritance.

## Validation

TestBrowserSessionTLSReadOnly uses a real localhost HTTPS test server and synthetic owner/observer credentials. It checks secure cookie attributes, initial authentication, status and read-only directory access, original role and scope, no write/connection/stream authorization, CSRF and cross-origin rejection, rotation/logout/expiry/restart replay rejection, and unchanged HTTP bearer behavior. No real device, production credentials or network config used. Browser/UI adoption is separate.

## Preferred future identity provider: Pocket ID (design only)

If the owner confirms existing Pocket ID service authorization, use a standard
OIDC client rather than extending custom password/token issuance. This
proposal does not connect to any live provider or create clients. Required
inputs from the administrator are the independently verified HTTPS issuer and
discovery, registered client ID and exact HTTPS callback, approved access
group(s), an explicit per-host mapping of immutable issuer + subject to the
existing local principal/role/scope, and the trusted certificate/transport
configuration. Use a maintained OIDC library and authorization code flow with
PKCE, state and nonce, verify issuer/audience/signature/expiry and callback,
and fail closed on unknown identities. Keep client secrets server-side if
the registered client requires them. Do not use email alone as identity or
infer permission from membership of the Tailnet. The application session
remains separate from IdP login and existing resource/connection leases;
logout/revocation/expiry must be enforced locally. Group membership and local
permissions must be validated rather than implicitly granted by authentication.
No non-loopback HTTP OAuth callback: obtain a trusted HTTPS origin before live
integration. No changes to existing HTTP development, ACLs, host identity,
or remote debugging grants. This candidate's limited browser session module
can be reassessed for integration only after configuration and review.
