# Existing OpenCode session history (read-only)

The existing-profile catalog supports the older `session` table and native
OpenCode 2.0.29 `session_v2`. When both exist, the current schema takes
precedence for an identical session ID.

After an authorized caller selects an exact native session, history uses the
native SQLite checkpoint directly. For 2.0.29, it reads bounded user text and
assistant text blocks from `session_message`, keyed by exact `session_id`. For
legacy schema, verified against the [OpenCode v1.2.0 schema](https://github.com/anomalyco/opencode/blob/v1.2.0/packages/opencode/src/session/session.sql.ts),
it reads text parts only; both sides of the join must match the selected
session. Reasoning, system prompts, tool calls/results, files, unsupported
content, synthetic/ignored legacy parts, account/credential and instruction
tables are not projected.

History uses a scoped opaque cursor over the native update timestamp,
sequence and item ID; the boundary record is checked again for a same-
millisecond edit. New revisions are returned under the same native item
ID; clients merge by ID rather than append a duplicate. Requests have row,
serialized-byte and per-item limits. Oversized text previews are visibly
truncated; oversized/malformed or unsupported records are not interpreted.
This is an incremental checkpoint observer, not an event stream. SQLite
opens with `mode=ro&immutable=1` and `query_only`: no writes to the live agent,
no sidecar creation, no whole-database copies. An uncheckpointed WAL can
make new session rows or updates temporarily invisible, even after the
agent exits unexpectedly. Changes that never reach a checkpoint, deletions,
and older updates that share an already traversed timestamp are not a
reliable live event history. Restart the observer to refresh current history
from the beginning. Do not checkpoint a personal profile from JJRemote.

Use the same pinned OpenCode CLI as PR3 to repeat the synthetic native
fixture test:

```sh
python tests/native_opencode_history_probe.py --opencode /absolute/path/to/opencode
```

The test creates two actual native sessions in an isolated temporary profile,
generates distinguishable deterministic text replies via a loopback fixture
provider, stops the fixture server, checkpoints the fixture database only,
and verifies exact ID and text isolation through the Go adapter. No hosted
model, real credentials or personal conversation were accessed. Windows
verification additionally observed that an uncheckpointed synthetic WAL
was invisible to immutable reads while a conventional read-only sqlite3
connection could read its committed WAL rows without changing the fixture
DB/WAL/SHM hashes in that run. This does not establish a cross-platform
sidecar race guarantee, so the application does not use that mode for
personal profiles.
