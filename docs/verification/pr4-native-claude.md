# PR4 native Claude Code verification

Real installed/pinned CLI 2.1.353, isolated Anthropic-compatible deterministic loopback fixture; no hosted model, personal login, provider keys, arbitrary existing personal sessions, or deployment.
The native adapter runs an actual native CLI process and reads the native transcript, rather than emulating the CLI protocol. The browser uses the actual compiled Gateway and separate private profiles.

- Windows Windows test host native CLI probe: two UUIDs, original user ID and body correlation, separate workspace, exact native history, partial delta, busy/duplicate and foreign session rejection, restart/resume, explicit attach to separately seeded dedicated native UUID, wrong-cwd refusal. Six synthetic fixture messages. Interrupt cancellation can be terminal interrupted or explicitly uncertain if durable native transcript proof is unavailable. The interrupted request is never redispatched even after restart.
- Windows actual Edge browser: native engine selection, two native threads, streaming partial text, history, same-ID reconnect, interruption. Initial Playwright Chromium cache was unavailable locally; actual Edge was used instead. GitHub CI installs its own Chromium.
- Unit tests cover native exact history/identity, no attach on unmateralized UUID, deny injected settings, endpoint restriction and terminal receipts. Windows Go test/vet and Web build/unit tested. Linux/Windows CI runs actual native CLI probes and browser regression.
- No hosted provider acceptance. Native initialization/settings/permission capabilities are a controlled CLI policy, not an OS sandbox. Arbitrary TUI/Desktop session attachment and network relay/remote deployment are outside this PR.
