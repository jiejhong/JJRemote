# P0: Debug existing native Sessions, not just historical observers

## Product acceptance

A user connects to a development host, selects an existing Codex/OpenCode/Claude Code session, and chooses observer or debug. An observer sees the authorized history and available live updates. A debugger must interact with the selected original native session, preserving native ID, history, working directory and the original authority. A newly created replacement session is not a pass.

The existing external profile catalog currently authorizes historical observation only. A separately controlled, already registered native store supports managed debugging; it is not evidence of general external-session support. This distinction is a P0 gap, not a login-token issue. Do not advertise an external session as debug-ready simply because its history or native ID is present.

## First increment: explicit read-only readiness projection

The catalog reports advisory readiness for each visible row, independently of history availability. UI presents this even on narrow screens. States distinguish observer-only role, local handoff required, registered handoff, occupied debug seat, native unavailable and ready to request debugging. The projection never acquires a lease or changes permissions. Registered external rows remain external and cannot send. The backend continues to enforce exact scope, explicit authorized handoff, lease and native capability on every operation.

## Remaining acceptance gates (not implemented by this increment)

- Per harness, prove an authorized local operator can make an existing native session available for an explicit controlled handoff, with evidence that the original native ID and context are preserved and an independently running writer cannot conflict. Unsupported versions and unverified local clients remain observer-only.
- On a designated test host, use at least two actual authorized test sessions for each installed supported adapter. For each, observe actual history, complete two harmless text-only prompts and see the new reply in the original session. Distinguish deterministic fixtures from hosted-model and actual existing work-session results.
- Verify one debugger, two observers, denial of a second writer, no observer mutation, disconnect and reconnect without duplicate prompts, release and local continuation, and clean refusal of stale or unavailable authority. Never expose arbitrary terminals, raw agent RPC, device access, personal credentials or unrelated session histories for a test.
- Cross-machine acceptance: actual browser, authorized test-only credentials, known test questions and expected results, observer and debugging outcomes separately recorded. Mobile browser layout and actual device/browser testing are distinct.

Report the installed adapter/version matrix and which sessions passed, rather than conflating catalog counts with tested histories or debugging. The P0 gate takes priority over additional media panels and optional login enhancements. No general-purpose external-session debug support is claimed until these gates pass.
