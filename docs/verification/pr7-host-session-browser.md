# PR7 - Host / native session browser and control authority

## Start locally
Build as in README. Start with a dedicated data directory and explicitly configured native CLI binaries. The Gateway defaults to loopback and does not discover a user's personal configuration, sessions, or terminals. Sign in with the local owner-token file; the top bar opens Host / Native Session. Choose engine, exact native ID, and either debug or observer. The owner can create a dedicated Agent thread from the workbench first. Observer sessions never start or resume a native conversation.

For separate users, place the following example structure in a private, ACL-protected file outside the checkout, then pass `-host-users <absolute path>` at startup. Generate separate random tokens of at least 32 characters and fill the exact managed native ID. Do not commit them.

```json
{"users":[{"id":"observer-a","role":"observer","token":"REPLACE-WITH-RANDOM-SECRET","scopes":[{"engine":"codex","profileScopeId":"jjremote-codex","nativeSessionId":"REPLACE-WITH-NATIVE-ID"}]}]}
```

The token example is deliberately invalid. A non-owner user must list individual exact engine/profile/native-session triples; no wildcard or automatic scope expansion is supported. An observer may have up to 500 exact scopes; a debug user remains limited to 100. The complete private configuration file remains limited to 64 KiB and at most 32 users, so compact JSON is recommended for larger explicit allowlists. New sessions require separately updating the allowlist; a distinct one-session observer remains isolated. A `debug` role may contend for the exclusive session lease within its exact scopes. Owner has global local authority; a scoped principal cannot enumerate unrelated native entries or use the owner workbench. Each connection carries user, canonical host/engine/profile/native ID, mode, connection ID, and persisted monotonic fence. A 20-second lease expires without heartbeat; the Agent turn remains backend-owned. Reconnect does not resend accepted/uncertain requests. Scoped observers can see selected session history and seq-consistent projected events; other panel events are redacted with the same sequence. Two distinct scopes may each have one debugger.

## Tailnet-only opt in
Operator may explicitly bind a literal locally assigned Tailscale IP using `-addr <TS-IP>:8314 -ts-host <TLS-hostname-or-IP>:8314 -tls-cert <pem> -tls-key <pem>`. Gateway verifies local address and read-only `tailscale ip`, requires TLS, rejects wildcard/public addresses and mismatched Host headers. Configure a trusted matching cert and tailnet ACL externally. A saved host URL must use HTTPS without embedded credentials; the optional expected Host ID pins the remote identity. Credentials remain origin-specific and are not forwarded. Host identity survives restart in the dedicated data directory.

No new relay/TURN, public listener, firewall rule, credential copy or deployment is included. Actual two-computer Tailnet WSS has not been accepted here; localhost TLS and private API acceptance do not demonstrate network reachability. No personal Desktop/TUI is taken over. Existing external sessions outside JJRemote's dedicated authorized workspaces are unavailable. Unbound Claude session takeover remains unsupported; the dedicated existing native binding can be observed or debugged. Model fixture is deterministic local test transport, not a real hosted model.

## Local verification
Windows test host Windows on real installed Agent CLIs, with isolated model fixtures:
- native Codex, OpenCode and Claude browser suites: exact two IDs, history, streamed UI, explicit debug lease, restart/resume, interrupt (3/3 suites); workbench browser regression PASS.
- host browser: direct TLS / actual WSS, a single selected Codex session with two independent browser observer contexts, exact A/B seed, same output in all three contexts, 3 total fixture model calls. Scoped observers cannot enumerate neighboring B or write.
- host API: Native Codex exact two IDs during startup/restart, concurrent owner/operator debugger race (one winner), two read-only observers, non-owner scope boundaries, unrelated-panel projection redaction, real 21-second no-heartbeat expiry, higher fence, rejected stale lease, repeated accepted request no new model call (3 calls total).
- Go test/vet, web build/unit (4), existing device browser: UART explicitly mocked, Telnet/ADB loopback fixture, local controlled terminal.
- GitHub CI executes both actual native API scopes and browser tests on Windows/Ubuntu. Current PR head must be independently checked before merge.

Remaining: real cross-host TLS/Tailscale route acceptance, long-lived five-minute browser failure/reconnect suite on final SHA, macOS actual host build. Real model accounts and external TUI coordination are out of scope.
