# Leader business activity UI (Owner workspace)

Scope: frontend change on candidate 683d5e0b27bcc4c0ee0fc19b1c8315d75b06353d. It consumes the existing authenticated Leader activity SSE/history endpoints and the optional center-projected business summary/facts; no new execution, dispatch, or activity-writing endpoint.

## Reference review

- T3 Code pinned f5923bdea434ba6f1637f0c27a3c5b6e8722e0bd, `apps/web/src/components/chat/TimelineWorkGroupRows.tsx`: grouping routine tool entries with a compact summary and expanding detail separately. We use the distinction, not its rendering or any reasoning trace.
- Orca ADE pinned 4804877ce9824a3d984670827b549170149ff9d7, `src/renderer/src/components/activity/events/activity-event-builder.ts` and `src/renderer/src/components/activity/inbox/ActivityInboxRow.tsx`: associate events with their actual context/source and give the activity title/state/timing a clear hierarchy. No external implementation is copied.

## Display contract and boundaries

1. Render the selected execution's current center-confirmed business summary and bounded facts before status milestones. Counts are the center's counts, not counts inferred from displayed references, tool calls, timers, or model text. Facts may refer to exact requirement, task, scope, decision, consultation or other known object IDs.
2. Resolve names/links only against exact, already-authorized Owner snapshot objects; other references remain neutral opaque identifiers. Current snapshot link names do not imply historical values. Do not project future facts into historical/unavailable heads.
3. Show authoritative state, confirmed/unconfirmed process stop and settlement separately. A received result or completed tool step never means task completion, admission or authorization. With no structured business facts, explicitly show that the Leader is processing and results are not yet confirmed (or that the execution's business result is unavailable).
4. Keep routine technical activity folded, using fixed event-kind labels; legacy or malformed messages never expose raw command/prose/paths/credentials or model-internal reasoning. Preserve gap and truncation warnings, live connection, cursor reconnect, history selection and generation labels.
5. The optional projection is bounded: at most 12 facts/execution, 8 opaque references/fact, 128 across a page; finite labels/kinds/counts; malformed payloads fail the compatibility check. No changes to authenticated stream limits, authorization or scheduling.

## Verification

Targeted component and HTTP/SSE parser tests exercise confirmed summary/count/reference identity, collapsed diagnostics and raw-text exclusion, older-center empty facts, historical selection, reconnect, cursor reset, event retention, truncation and malformed fact bounds. Existing user-visible navigation and the Leader controls/feedback remain available. Browser installation and live model are separate acceptance; no provider call was made.
