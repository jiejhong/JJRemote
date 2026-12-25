# 001 — Claude interruption can leave native transcript unconfirmed

## Observed

PR4 native Claude Code 2.1.353, Windows and Linux WSL, official CLI stream-json with isolated Anthropic-compatible SSE fixture. The model emitted a partial response, then the user interrupted. Initial runs sometimes reported interrupted and sometimes uncertain. A dedicated diagnostic showed the exact native control_response success for the interrupt request, but no terminal result UUID for that run. Earlier assertions requiring every interrupted run to be terminal failed. This was observed in actual native CLI, not a fabricated event.

## Cause and boundary

Acknowledging a native interrupt does not prove the native transcript has durably committed the original input and terminal state. Process termination races transcript writes. The available evidence does not establish the internal cause of every incomplete transcript. A received control ACK must not be treated as successful completion, and the Gateway must not replay the same message automatically.

## Corrective action and regression

PR4 records explicit interrupted only when native history and exact original user UUID/body prove the outcome. Otherwise state remains uncertain, with the request ledger preventing new input and duplicate dispatch. The real CLI probe accepts the explicit bounded uncertain state, restarts the Gateway, submits the same request ID as an idempotency test, and proves no extra fixture call. PR5 preserves this invariant across WebSocket/REST replay and the client pending receipt. A user can inspect history/resume; no automatically launched replacement session.

## Remaining validation

Hosted model behavior and arbitrary pre-existing personal TUI/Desktop session interruption are not covered. Native proof of a durably completed interrupted transcript still depends on the installed CLI's behavior. No deployment change or guarantee of crash-free transcript persistence.
