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

Sources: Codex threads state SQLite table (known metadata columns), session_index.jsonl, and exact rollout filenames/stat-only fallback; OpenCode session SQLite table; Claude sessions-index and filenames. SQLite opens read-only immutable checkpoint views (latest uncheckpointed rows can be absent). Unrecognized schemas or unavailable metadata fail closed; no conversation bodies during catalog enumeration, no credentials or automatic CLI invocation. Metadata can be stale and cannot prove a process is running; status stays unknown unless archived. 100 per page, bounded at 1000 recent rows; reloading refreshes the checkpoint. Search is within loaded pages, not a server-wide index; grouping is by full workspace, with basename shown by default. Owner can expand individual details to copy the exact ID. No fabricated IDs or sessions.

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

## Local controlled-source handoff (same native store, no clone)

This is a cooperative ownership mode for an explicitly controlled dedicated store. It is **not** automatic takeover of an arbitrary desktop/TUI session. First close the original local native client normally. All writers of the controlled store must cooperate with JJRemote's existing OS data-directory lock; do not open the same profile outside that control while managed. The local operator uses a previously authorized, existing LabSession workspace and exact native ID. Stop the Gateway gracefully before running the local source command (this initial implementation deliberately uses the conservative whole-data-store lock). No program kills an external personal client.

Use the same pinned native binary and same dedicated profile/provider startup flags as the existing managed adapter; select exactly one engine. Example (generic placeholders, do not type a model/service credential here):

```sh
jjremote -data /absolute/private/controlled-data \
  -codex-bin /absolute/path/to/codex \
  -handoff-source-engine codex \
  -handoff-source-lab-session EXISTING_LAB_ID \
  -handoff-source-native-id EXACT_EXISTING_THREAD_ID \
  -handoff-confirm-controlled-store
```

The local operator explicitly supplies one bounded message on stdin then EOF; it is not generated or sent automatically. Use the corresponding existing `-opencode-bin/-opencode-provider/-opencode-model` or `-claude-bin/-claude-provider/-claude-model` flags for other engines. The source command never opens a network listener, cannot run alongside the Gateway due to the same OS lock, cannot create a new native ID, and does not copy a session. It attaches to the existing native store/workspace, records one durable request through the native adapter, waits for an actual native turn completion and verifies owned native subprocess shutdown before recording the private release proof. If the source crashes, has uncertain outcome or fails validation it leaves a required marker and **no usable release proof**. A new Gateway must hold the lock, verify the local source PID is gone and match the precise engine/profile/workspace/lab/native/binding/version scope. Remote debug still uses one fenced writer lease; multiple read-only connections are supported. To return native control to the cooperative local source, gracefully stop the Gateway; releasing a browser lease alone does not release the whole controlled store.

The catalog labels distinguish a default external profile (observer-only, not enrolled), a controlled store ID waiting for verified release, and a completed controlled handoff. An opted-in external profile that exactly matches a proven controlled store can link to the managed tab, but the external scope itself still cannot issue writes. Access to the managed scope is separately checked; identity never changes.

### Boundaries for existing default personal profiles

Do not point the handoff command at an arbitrary personal default profile or copy its content/credentials into the controlled store. The current handoff supports sessions **already in a compatible, dedicated JJRemote native store** and its registered workspace, including actual native CLI-seeded sessions not created by the Gateway. For general pre-existing default profiles:

- Codex: require a separately verified local control endpoint/profile adapter that preserves the selected user's native login, exact CWD, original thread and approval/sandbox policy. A personal profile's ambient config/MCP and authentication must not be silently adopted; the current dedicated adapter deliberately refuses incompatible profile configuration.
- OpenCode: a controlled existing server/store with an explicit native auth channel and exact session authorization is needed. The current managed adapter uses its own private profile and explicit local provider; the default personal SQLite is observation-only.
- Claude Code: ordinary concurrent resume of a default profile is not a verified exclusive writer. A dedicated native runner with explicit existing transcript/authorization and same UUID, rather than a second independently launched personal `--resume`, is required. The current supported store has dedicated per-ID native persistence.

The actual personal Mac directory probe (12 Codex and 41 OpenCode records) does not establish these arbitrary default-profile handoff conditions. Its sessions remain read-only until locally and explicitly enrolled with verified original storage/native authority. No credentials or personal conversation were used for the handoff fixture.

### Native race evidence behind fail-closed external writes

Actual isolated Codex 0.179.0 authenticated shared App Server: two independent clients submitted simultaneous `turn/start` on one already-materialized thread. Both were accepted, returned the same in-progress native turn ID, and an additional busy input was accepted; an earlier response stream was interrupted. This is not an atomic independent turn admission.

Actual isolated OpenCode 2.0.29 shared server: two simultaneous idle preflights both admitted explicit queue prompts; a third busy queue prompt was also accepted. Native serial execution had one concurrent provider call and no sibling-session effect. The admission receipt echoed exact message/session/text/delivery, and duplicate IDs did not replace the original. However step events have no direct inbox-ID→assistant-ID field, the execution completion can encompass multiple queued prompts, and the tested native log endpoint only returned `log.synced`, not historical events, during and after execution. Durable message order matched SQLite sequence in that fixture, but this does not prove general per-request causality under external steering or reconnect; a typed completion cannot be manufactured from adjacency.

Actual isolated Claude Code 2.1.353: two processes `--resume` the same UUID while the first provider request remained blocked. Both executed and returned success; each request context lacked the other's input, and the transcript reflected completion order, not one shared sequential context. The [official session documentation](https://code.claude.com/docs/en/sessions#branch-a-session) describes the concurrent-resume history risk. Consequently a second standalone personal CLI process is not a safe external writer.

These are synthetic provider tests with actual installed native CLIs, not hosted-model, personal profile or remote production tests. The controlled-source fixture for each of the three pinned CLI adapters instead seeds a genuine native ID outside Gateway, waits for that original seed client to exit, denies a concurrent source while Gateway owns the lock, runs the exact same native ID through the local guarded source, verifies local release and original native history, restarts Gateway on that same store and tests one debugger plus two viewers, denial after the local proof is removed, subsequent write to the original ID, and renewed verification on another Gateway restart. No alternate native ID is created.
