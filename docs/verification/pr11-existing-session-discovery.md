# Existing native Session catalog

The Host Browser has a distinct **existing profile catalog and selected-session read-only observer** capability, separate from its managed native runner integration. It does not adopt an external writer or start a CLI. Opt-in only; no home directory auto-scan.

Example private config (use absolute canonical paths, no symlinks; Unix chmod 600):

```json
{"profiles":[
  {"id":"existing-codex","engine":"codex","label":"Existing Codex","path":"/Users/yourname/.codex"},
  {"id":"existing-opencode","engine":"opencode","label":"Existing OpenCode","path":"/Users/yourname/.local/share/opencode"}
]}
```

Run the usual Gateway with the additional argument `-existing-profile-config /absolute/private/existing-profiles.json`. Windows uses JSON-escaped absolute paths to the selected actual profile root. A Claude profile points at its `.claude` root, if present; only its projects session index and UUID filenames/stat metadata are read during discovery. Leaving the option unset discovers nothing. Existing agent managed/lease operations are unchanged; external profile scope IDs cannot enter the managed connection/write endpoint, even for an owner. The separate external observer connection requires an explicit selected native ID and authorizes read-only history. Nonowners need explicitly authorized exact native IDs; counts and displayed metadata reflect only those IDs. Do not expose the owner token or reuse it across hosts.

Sources: Codex threads state SQLite table (known metadata columns) and session_index.jsonl; OpenCode session SQLite table; Claude sessions-index and filenames. SQLite opens read-only immutable checkpoint views (latest uncheckpointed rows can be absent). Unrecognized schemas or unavailable metadata fail closed; no conversation bodies during catalog enumeration, no credentials or automatic CLI invocation. Metadata can be stale and cannot prove a process is running; status stays unknown unless archived. 100 per page, bounded at 1000 recent rows; reloading refreshes the checkpoint. Search is within loaded pages, not a server-wide index; grouping is by full workspace, with basename shown by default. Owner can expand individual details to copy the exact ID. No fabricated IDs or sessions.

Actual macOS test host independent read-only Gateway test: Codex state/index yielded 12 distinct existing native IDs in seven workspace groups; OpenCode yielded 41 in eight groups. Claude profile directory absent, so no existing Claude session validation. No personal conversation text accessed, no production/shared service touched during the probe. Unauthenticated request rejected; external debug rejected. This catalog probe did not read any personal session history. The synthetic native tests below validate observer connections and selected-session history, not personal-session debugging.

Synthetic tests cover 115 actual-format fixture IDs across three projects, pagination, archived/unknown state, exact per-user filtering, read-only databases, omitted body/preview fields, and browser UI. Managed native browser regression remains separate.

## Exact existing-session observer connections

Select one external row and click **旁观连接**. The authenticated host checks the exact engine/profile/native ID against the principal scope, creates a short-lived observer-only connection, then reads only that session's projected user/assistant messages. Catalog requests never load bodies. No write, resume, interrupt, shell, tool or raw native RPC endpoint exists for external observers. The viewer polls incremental cursors while open; it merges stable IDs, rejects foreign/expired connections, and never resends a model prompt. Closing the panel releases the observer; server idle expiry is 30 seconds. Same browser/exact scope connection requests are idempotent.

- Codex: validate exact rollout native ID from header and item_completed thread identity; project UserMessage/AgentMessage text only, or legacy user_message/agent_message records. Never expose response_item context/developer/system/tool data. A bounded append cursor waits for a complete JSONL line.
- Claude Code: exact UUID JSONL under the canonical project path, verify session/project identity; no sidechain/meta/system reminders, tool or reasoning content. A prefix-attested cursor follows only complete records.
- OpenCode: v2 and legacy exact-session SQLite checkpoint projection, with scoped incremental cursor. No WAL/SHM sidecar changes or bulk database copies; **checkpoint delay is possible**, not token streaming. See [OpenCode history](pr11-opencode-history.md).

Native fixture acceptance: Windows, Codex 0.179.0 actual App Server + local deterministic provider, two real native IDs and two observers of one ID; same ID after Gateway restart, no prior-message replay, sibling unchanged, explicit debug denied for external profile. Claude actual CLI with two independent native UUIDs and local deterministic provider, OpenCode 2.0.29 actual native sessions with checkpointed isolated SQLite, exact ID/history and isolation. Chromium/Edge E2E covers all three reader projections, 115-entry pagination and project groups, scope denial, partial-line completion and no UI exposure of tool/reasoning/system fields. No personal conversation was read or written, no hosted model called.

## Existing-session debug handoff boundary

Native identifiers and exclusive writers are different. [Codex App Server](https://developers.openai.com/blog/codex-as-a-platform) has thread/resume and turn/start, [OpenCode API](https://opencode.ai/docs/build/api) admits exact-session prompts and streams execution, and [Claude CLI](https://code.claude.com/docs/en/cli-reference) can resume or attach to an existing process. The cited mechanisms do not by themselves establish a JJRemote exclusive writer across independently running clients. Native idle state or a JJRemote-local lease is insufficient. The supported debugger is a JJRemote-owned dedicated profile/runner with exact native identity, native busy checks, fenced one-writer admission and multiple read-only viewers, including a pre-existing native session seeded in that managed profile. An independently running external UI must remain observer-only until a verified native admission gate/controlled handoff can prove that the same native ID has exactly one controlled writing authority. Do not stop external personal processes automatically, clone a profile, create a replacement ID, or claim profile copies as the original session.

A future one-click login should verify an explicitly allowed peer/device identity via the trusted local overlay supervisor, require actual user pairing/consent, issue bounded short-lived scoped session credentials and retain RBAC, same-origin validation, writer fence and revocation. An IP address or membership in a shared Tailnet alone does not authenticate the browser user. No unauthenticated debug mode or automatic token transfer is implemented.
