# Existing daemon: Darwin and Headscale compatibility review

Status: design only. No production authentication changes, no listener or service configuration, and no deployment. Existing desktop authentication and exclusive write authorization remain unchanged.

## Darwin ingress

Apple's published XNU implementation of `IP_BOUND_IF` concerns interface-scoped routing. TCP PCB lookup is aware of the receive interface, and an accepted child may inherit the listening socket's interface setting. This does not establish an unconditional, externally verifiable receive-path identity guarantee on every interface or every macOS release. Reading back the socket option reports a configured setting, not independent evidence of the actual accepted flow. Do not use it in isolation as authentication. The published source is not proof of behavior on an installed kernel.

References: [ip_output](https://github.com/apple-oss-distributions/xnu/blob/main/bsd/netinet/ip_output.c), [tcp_input](https://github.com/apple-oss-distributions/xnu/blob/main/bsd/netinet/tcp_input.c), [in_pcb](https://github.com/apple-oss-distributions/xnu/blob/main/bsd/netinet/in_pcb.c).

## Official Serve and protected local backends

The [Tailscale Serve documentation](https://tailscale.com/docs/features/tailscale-serve) describes Unix socket backends on supported platforms, and the [pinned 1.104.7 implementation](https://github.com/tailscale/tailscale/blob/v1.104.7/ipn/ipnlocal/serve.go) has an HTTP reverse proxy using Unix sockets. It regenerates user identity headers from internal connection context. Documented identity headers provide login/display metadata, not the complete stable device and user identifiers or a cryptographically bound authorization receipt. Forwarded address metadata is not an independent identity. Apple's [getpeereid](https://developer.apple.com/library/archive/documentation/System/Conceptual/ManPages_iPhoneOS/man3/getpeereid.3.html) can identify effective Unix peer credentials; that alone does not attest an exact executable or remote Tailnet peer. A private local backend and correctly authenticated proxy are prerequisites, not sufficient end-to-end authorization evidence.

Review the current [security bulletins](https://tailscale.com/security-bulletins), deployed client version and platform support before considering an isolated test. A synthetic link-only test does not validate an observer login and cannot authorize a real session. Any proposed real test requires separate scope and explicit approval, an isolated synthetic response with no sensitive content, preflight/rollback checks and a bounded lifetime. Do not alter an existing service, global firewall, ACL, routes or certificates. Do not expose a user data endpoint over unauthenticated HTTP. No new Tailnet node is required for this review.

## Headscale compatibility

A missing StableTailnetID is not itself evidence of invalid authorization; it is missing evidence for the strict policy. A separately reviewed trust domain might be configured using an administrator-verified controller identity and uniquely identified network instance, matched to the local daemon's current authenticated profile. A URL, a running daemon, or a cached IP result is not sufficient proof. A different controller or profile, ambiguous node identity, unknown freshness, or disconnected authority must fail closed.

In [Tailscale 1.104.7 tailcfg](https://github.com/tailscale/tailscale/blob/v1.104.7/tailcfg/tailcfg.go), a zero KeyExpiry means no expiry and the JSON encoding can omit that zero value. Thus omission cannot alone distinguish a legitimate non-expiring policy from unavailable or incomplete information. [Headscale OIDC documentation](https://headscale.net/stable/ref/oidc/) also describes configurable node expiry and administrative expiration. Verify the actual deployed version and authoritative per-node effective policy, including its revocation and freshness semantics. Short locally revocable grants may limit exposure, but cannot replace authentic peer identification or current control authorization. A non-expiry policy does not imply irrevocable authorization.

Before any integration, require an administrator-confirmed stable network-instance identity and a supported method to validate fresh authorization, including explicit handling of expiry/no-expiry, revoked and unknown nodes. Retain exact node ID/user binding, explicit scoped observer grants, tag rejection, denial on stale or unavailable evidence, and unchanged independent debug authorization. No real endpoint or credentials are needed to review this design. Do not weaken the existing policy until the replacement evidence is independently established.

## Acceptance boundary

A positive isolated transport marker must be followed by independent proof of exact authenticated node and user, current authorization and revocation checks, integrity of the protected backend, read-only scope, and trusted transport. Otherwise report only link-level evidence. Real observer access remains unimplemented by this document.
