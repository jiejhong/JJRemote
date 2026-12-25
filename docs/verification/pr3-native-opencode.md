# PR3 real OpenCode acceptance

2026-12-25. Isolated Windows test host Windows and WSL Linux. Official npm platform binaries pinned OpenCode 2.0.29; no changes to the user's installed 2.6.4. Actual Go Gateway, SQLite ledger, native HTTP API, native SSE, and real browser; only the model provider is a deterministic local loopback chat-completions streaming fixture. No personal credentials/threads, hosted model, production, relay, or device operations.

## Real API probe

On each platform:
1. Owner-token authorization and cross-LabSession denial.
2. Two native ses_ IDs, distinct assistant msg_ IDs; parallel requests route to the correct native session.
3. Stable request ID, duplicate retries return existing ledger, different payload/duplicate busy input is rejected; native SSE deltas precede completion.
4. Persisted native history proves exact client ID/input/assistant ID and no neighbor output.
5. Stop and restart Gateway + native server; original ID resumes and new message succeeds.
6. Independently start the same private native profile, seed a genuine native conversation before Gateway attachment; wrong workspace denied, exact existing native ID attached and its prior history retained.
7. Interrupt exact active step after partial output; repeat interrupt is idempotent.
8. Exactly six fixture calls, including seed and interrupted generation. No repeated input, no external provider or tool calls.

Commands:
```sh
python tests/native_opencode_probe.py --opencode /absolute/opencode --gateway bin/jjremote --web web/dist
```

Windows actual Edge full suite PASS 3/3, including both configured engines in one Gateway and native Codex + OpenCode panels; Linux API probe PASS on Go 1.23.4 with test/vet/race/build. GitHub Actions also runs actual pinned CLI on both OSes and Playwright browser acceptance, alongside original PR1/PR2 tests. Verify current CI run separately.

Test coverage: native event correlation/rejected foreign inputs and out-of-order durable sequence; deny-all suffix; exact persisted history/terminal state, forbidden tool output; profile config rejection; existing durable request and restart reconciliation tests. Actual fixture user/assistant messages are synthetic. OS sandbox confinement, arbitrary TUI injection, uploaded credentials, and non-fixture model behavior are not accepted.
