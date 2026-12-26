# Read-only native JSONL recent history

The external observer uses the existing authenticated exact-native-session history endpoint. Codex SQLite projection and OpenCode already support an initial recent page; Codex rollout JSONL and Claude JSONL previously interpreted `recent` as the old forward-from-start cursor. Long conversations therefore initially displayed their oldest page and required repeated polling to reach the latest messages.

This change does not enable another profile, another session, native control, authentication bypass, or a new endpoint.

## Paging contract

- `recent` returns at most the most recent 100 visible conversation messages, in chronological order. The forward `nextCursor` anchors the newest complete record. A separate optional `olderCursor` points strictly before the visible window.
- A request with `olderCursor` returns an earlier page in chronological order and another older cursor if needed. It does not overwrite the forward cursor. Appending a new complete record is delivered through the original forward cursor, even after older pages are loaded.
- Existing empty/forward cursors remain supported. Partial trailing JSONL records are not consumed until newline-terminated. Only the existing user/assistant text projection is displayed; hidden tool, developer, reasoning and sidechain records stay excluded.
- Codex JSONL recent/older scans a bounded tail of at most 16 MiB/10,000 complete records per request, with the existing 2 MiB line and 100-message/256 KiB page limits. Its new cursor additionally binds the exact profile/native ID/path identity, header and boundary hash. A long tool-only window may yield no visible messages but an older cursor, permitting explicit earlier paging rather than an unbounded read. Codex SQLite projection behavior is unchanged.
- Claude JSONL retains the existing 64 MiB file cap, line/text limits, exact per-record identity/turn reconstruction and digest of the consumed prefix. Its rolling page contains only the last bounded set of visible records; older cursors bind the previous prefix. A rewritten/truncated/mismatched cursor is rejected rather than silently attaching another file.

The browser's existing `加载更早消息` action preserves the visible scroll anchor when prepending. Entry into a session starts at the latest page; live append follows only near the bottom. A reader who scrolls up remains at their chosen position and may select `回到最新`.

## Verification

Synthetic 250-message JSONL conversations for both engines reproduce the original oldest-page bug and verify the latest 151–250 window, two earlier pages (51–150 and 1–50), exact order, partial append exclusion, completed append replay prevention, foreign/malformed/rewritten cursors, hidden-message suppression, and preserved Claude native turn identity. Separate synthetic Codex tests exercise a tool-heavy tail exceeding the scan window and a text-byte-limited page boundary.

`web/e2e/jsonl-recent.spec.ts` exercises the real local Gateway and mobile browser with a non-owner scoped synthetic observer: first recent view, two older pages without a scroll jump, append while reading older content, return-to-latest, and new-message following. It does not use any real personal profile, transcript or hosted model.
