# Existing native Session catalog

The Host Browser has a distinct **existing profile metadata** capability, separate from its managed native runner integration. It does not adopt an external session, start a CLI or claim live access. Opt-in only; no home directory auto-scan.

Example private config (use absolute canonical paths, no symlinks; Unix chmod 600):

```json
{"profiles":[
  {"id":"existing-codex","engine":"codex","label":"Existing Codex","path":"/Users/yourname/.codex"},
  {"id":"existing-opencode","engine":"opencode","label":"Existing OpenCode","path":"/Users/yourname/.local/share/opencode"}
]}
```

Run the usual Gateway with the additional argument `-existing-profile-config /absolute/private/existing-profiles.json`. Windows uses JSON-escaped absolute paths to the selected actual profile root. A Claude profile points at its `.claude` root, if present; only its projects session index and UUID filenames/stat metadata are read. Leaving the option unset discovers nothing. Existing agent managed/lease operations are unchanged; external profile scope IDs cannot enter the connection endpoint, even for an owner. Nonowners need explicitly authorized exact native IDs; counts and displayed metadata reflect only those IDs. Do not expose the owner token or reuse it across hosts.

Sources: Codex threads state SQLite table (known metadata columns) and session_index.jsonl; OpenCode session SQLite table; Claude sessions-index and filenames. SQLite opens read-only immutable checkpoint views (latest uncheckpointed rows can be absent). Unrecognized schemas or unavailable metadata fail closed; no transcript/rollout/message bodies, credentials or automatic CLI invocation. Metadata can be stale and cannot prove a process is running; status stays unknown unless archived. 100 per page, bounded at 1000 recent rows; reloading refreshes the checkpoint. Search is within loaded pages, not a server-wide index; grouping is by full workspace, with basename shown by default. Owner can expand individual details to copy the exact ID. No fabricated IDs or sessions.

Actual macOS test host independent read-only Gateway test: Codex state/index yielded 12 distinct existing native IDs in seven workspace groups; OpenCode yielded 41 in eight groups. Claude profile directory absent, so no existing Claude session validation. No personal conversation text accessed, no production/shared service touched during the probe. Unauthenticated request rejected; external debug rejected. This does not validate external history, streaming, or debugging, which require a separate narrowly scoped adapter and verified coordination with the external native process.

Synthetic tests cover 115 actual-format fixture IDs across three projects, pagination, archived/unknown state, exact per-user filtering, read-only databases, omitted body/preview fields, and browser UI. Managed native browser regression remains separate.
