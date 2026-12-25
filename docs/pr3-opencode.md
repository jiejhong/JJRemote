# PR3: Native OpenCode adapter

PR3 adds an opt-in OpenCode 2.0.29 adapter alongside PR2 Codex. It does not install or replace the operator's CLI. The server runs as a private child of JJRemote, on a random authenticated literal loopback port, in the dedicated data/opencode-profile tree. Select the engine in the same agent.chat panel. A single Gateway can host both adapters; the persisted engine and profile identify the dispatch target.

## Run

Build as in README. Use an absolute **OpenCode 2.0.29** binary from the official platform package (@opencode/cli-windows-x64 or @opencode/cli-linux-x64). The existing Windows test host OpenCode 2.6.4 was not used or changed: other protocol versions are refused.

```sh
jjremote -data .jjremote -web web/dist \
  -opencode-bin /absolute/path/opencode \
  -opencode-provider http://127.0.0.1:9000/v1 \
  -opencode-model YOUR_LOCAL_MODEL
```

Use an explicitly authorized, OpenAI-compatible local service that accepts streaming chat completions with no credentials from the native client. JJRemote does not create a model proxy or relay. The local endpoint/model must be specified; no ambient cloud accounts, API keys, user profiles, or proxy settings are inherited. Add the existing -codex-bin option to enable both engines. The owner token remains required for all Gateway operations; do not expose either raw agent API.

## Exact session contract

- OpenCode native session ID is ses_...; native assistant step is msg_.... Create explicitly or attach an existing exact ID **only** if located in the target LabSession's private workspace and this dedicated profile; no automatic substitute/session creation.
- GET /api/v1/agent-engines reports the configured engine choices. POST /sessions/{sid}/agents adds an engine selector, with the PR2-compatible omitted default Codex.
- Dedicated profile uses generated inline configuration: one explicitly selected local provider, policy denying all other providers, a primary conversation Agent with a deny-all permission suffix, session deny-all rules, no MCP and built-in plugins only. Reject supplied config or symlinked profile tree before launching. Workspace native policy and exact native metadata are rechecked.
- The server's SSE subscription is established before prompt admission. Stable client message ID msg_jjr_<requestId> maps to the durable JJRemote request. Require exact inbox enqueue/delivery and matching native step start, then native session.text.started/delta/ended and assistantMessageID/ordinal. Feed only assistant text to the browser's existing authenticated journal. Validate terminal state against native persisted user/assistant/idle projection and exact input before recording completion. Reconnect/reconcile never submits uncertain input again.
- Start only when native session is idle with an empty inbox and that exact message has not been admitted. Native interrupt is available only for the active owned assistant step, not arbitrary sessions. Conflicting permission, tool, foreign input, duplicate/out-of-order durable sequence, disconnect, and unconfirmed projection fail closed; no user approval bypass.
- Native history pagination is bounded to 480 projected rows, uses an assistant-message ID cursor, and fails rather than inventing missing history. A new session may have no message history. Browser delivery remains authenticated incremental REST journal polling (not browser SSE/WSS).

## Boundary

This is conversation-only: no arbitrary personal OpenCode Desktop/TUI adoption, external agent control, MCP tools, shell, file edits, external provider credentials, device/video connections, relay, or production deployment. Native Agent deny rules are not an OS-level application sandbox; use an operator-trusted dedicated binary, private data tree and local provider. Native transport and CLI are real; deterministic fixture model replies are not proof of a paid/hosted model or arbitrary local-model compatibility.

See docs/verification/pr3-native-opencode.md.
