# PR9 — existing N2N overlay (Tailscale preferred)

Default remains loopback. Existing Tailscale option is unchanged; do not run both overlay modes in one Gateway instance. N2N is an explicitly opted-in transport using preconfigured N2N, not an implementation or installer of N2N, supernode, relay, NAT, ACL, routes or IP allocation.

Example only (do not bind this illustrative corporate address on a shared network):

```sh
./bin/jjremote -addr 192.0.2.45:8314 \
  -n2n-host 192.0.2.45:8314 -n2n-interface 'N2N-TEST' \
  -n2n-cidr 192.0.2.0/24 -tls-cert /private/test/cert.pem -tls-key /private/test/key.pem \
  -data /private/test/jjremote
```

Select the exact existing adapter/interface name as reported by the OS, and canonical IPv4 /24 through /30 subnet with the actual assigned mask; do not use example IPs on shared networks. Windows uses the same flags after selecting its real N2N TAP interface. Existing company mapping 198.51.100.x → 192.0.2.x is an operator convention only: JJRemote never assigns, guesses or changes a device or computer IP. The whole an arbitrary public /8 is not assumed private. No wildcard/IP guessing, no loopback Host bypass, no mixed TS/N2N flags, no TLS bypass, no forwarded source trust, no automatic fallback. The operator explicitly designates an existing controlled N2N overlay interface; the Gateway reads actual interface facts, validates unique IP, up/non-loopback and exact mask at startup and each new HTTP request/WSS handshake. It rejects network/broadcast and direct source IP outside the chosen subnet, while requiring ordinary app authorization and scoped native write leases. This is an app transport guard, not a driver/authenticated N2N membership check, network firewall or ongoing ingress-route proof for existing TCP sessions.

Verification uses synthetic interface facts, direct HTTP handler and WSS handshake negative tests (no OS network modifications, actual listener or existing N2N/TS route touched). Cases include valid explicit fixture, wrong/down/duplicate interface, wrong mask, unassigned IP, broad an arbitrary public /8, network/broadcast, overlapping Tailscale, default wildcard/no explicit network, no TLS, wrong Host/port, foreign source, X-Forwarded-For spoof, interface removed, cross-origin and app auth. Existing native scope/observer/lease/CI regressions remain required. Actual compiled CLI negative preflight checks on Windows test host reject six malformed/nonassigned modes before creating a data directory or opening any listener. Windows Go test/vet and Web build/unit pass. No production deployment. Real Windows test host/Mac/phone N2N and TS route validation is separately pending an authorized isolated test.

CI follow-up: the first Ubuntu run exposed a timing assumption in the existing WSS replay test, which required two separate committed events to share one page. The replay protocol correctly permits a polling tick between commits. The revised test deliberately forces separate live pages, then reconnects after both commits to validate one bounded replay page, then reconnects from seq2 for exact seq3. Every event ID, session, type, contiguous sequence and AfterSeq is asserted; no product protocol code was changed.
