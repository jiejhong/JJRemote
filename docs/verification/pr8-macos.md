# PR8 - macOS native Gateway and process lifecycle

Validated on actual macOS test host Darwin/arm64 macOS 26.6.2 using the exact PR7 main snapshot (Git tree 29add01d9a6c2c7f7393f401cba9c685652833c3). No personal session, CLI configuration or model credentials were read/copied; the user’s installed Codex 0.170 was not updated. Downloaded official pinned isolated Codex 0.180.0 and Claude Code 2.1.353 native Darwin artifacts. Existing OpenCode 2.0.29 executable was invoked only with a dedicated JJRemote profile. Go 1.27.4, Node 26.10.0/npm 11.19.1, isolated Chrome for Testing.

Original failures:
- Native child lifecycle explicitly rejected Darwin; the three adapters now share a private macOS process group and EOF guardian. A fixed shell wrapper execs the actual CLI with argv unchanged (no shell evaluation of supplied args), a dedicated inherited pipe detects owner process death and kills only the group's members. A process intentionally escaping the group is not promised to be contained. Normal release and SIGKILL of the fixture owner were tested three times on Mac. Linux Pdeathsig and Windows Job Object are unchanged.
- macOS temporary paths may begin in /var while the true path is /private/var. The Gateway already canonicalizes the private data root; tests now use canonical temporary directories rather than weakening workspace/symlink checks.
- Darwin IOKit serial enumerator reports IOCalloutDevice (/dev/cu.*), not the dial-in alias. Exact callout path is permitted only on Darwin, still must be a canonical character device with the exact USB VID/PID/serial and explicit line-change acknowledgement. PTY RX/TX tested with modem-bit initialization omitted only in the virtual PTY test. Physical USB serial, DTR/RTS electrical behavior, real USB ADB board and recorders are NOT accepted.

Local tests:
- Go test, vet, race and native Gateway build PASS; web build and four unit tests PASS.
- Original exact main local HTTP and TLS startup with 0700 synthetic data directory, token 0600, 401 without auth, create and restore synthetic session after restart, real certificate trust using explicitly supplied test CA, SIGINT and both listening ports confirmed closed.
- Actual native Codex 5, OpenCode 6, Claude Code 6 deterministic loopback-model calls. Exact thread/session ID, stream/history, reconnect/restart/attach, adjacent session isolation, interrupt and uncertainty verified. No hosted model.
- Actual native host API: exact catalog, one debug race winner, two observers, scoped redaction, expiry/higher fence, idempotence (3 fixture calls).
- Real Chromium device workbench (UART mock, Telnet/ADB protocol fixture, actual controlled terminal), TLS/WSS host browser and native Codex/Claude browser pass. Full macOS regression including the five-minute browser close runs in CI.
- Added macOS to Workbench CI (Go race, pinned native CLI API, browser suites) alongside Windows/Linux. Inspect both exact final head and all three job results before merging.

No Tailnet listener, shared network, ACL, firewall, routes or hosts modified. Cross-host route verification remains out of scope until an isolated test is authorized. No production deployment.

CI follow-up: macOS browser run exposed a binding-projection vs connect-response ordering race in the PR7 workbench: a native panel rendered before its debug lease entered the SDK map, and never received the subsequent connection update. The SDK now publishes scoped binding connection changes and the panel subscribes, including expiry and release; an old heartbeat failure cannot clear a new lease. Browser regression intentionally holds the real connect response until the projected panel appears, then requires the debug mode to become available without an extra click before continuing the existing WSS gap test.
