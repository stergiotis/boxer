---
type: how-to
audience: engineer writing a chatlet or configuring a chat deployment
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# How to hand part of the work to a fresh context

This recipe lets the chat's model give part of a task to a sub-run: a run
that starts with nothing but a brief, works in the same window, and returns
one answer
([ADR-0412](../adr/0412-sub-runs-a-fresh-context-run-the-harness-starts-for-the-model-inside-the-conversations-window.md)
(proposed), milestone M1). It does not cover runs that outlive the window,
sub-runs that open windows of their own (milestone M2), or several samples
of one request chosen by a verifier.

## When to use this recipe

A task splits into parts that each need a clean head — reviewing sections of
a document, checking several claims, reading several windows — and the
conversation's own context is getting long or would mislead the part.

## Prerequisites

- A chat conversation with the Artefact on: it is the one thing the
  conversation and its sub-runs share.
- For sub-runs that read app windows, a task holding those windows, and
  operations that declare `Fork: app.OperationForkReadShared`; a sub-run may
  call nothing else.

## Steps

1. **Turn sub-runs on.** In the plain chat, tick *Sub-runs* in Settings
   before the first message; it is fixed for the conversation. In a chatlet,
   add the key — each value is the start and the most:

   ```yaml
   artefact: true
   subruns: {max: 2, rounds: 8, artefact: write}
   ```

   `subruns` also takes `tokens`, `lane` (`near` or `far`) and `tools` (a
   list narrowing the sub-run's tools). `apps/chatlet/book/review-notes.md`
   is a complete example.

2. **Say in the prompt how the artefact is shared.** A sub-run sees only its
   brief and the artefact. Name the sections a sub-run writes to, and have
   the model write each brief so it stands alone.

3. **Let the model call `subrun`.** It passes a `brief`, `artefact: write`
   when the sub-run should write, and optionally `rounds`. A sub-run that
   answers within the call wait answers at once; a longer one is pending,
   and its answer arrives in a note that starts a turn.

## Verification

- The answer's last line lists the artefact revisions the sub-run wrote,
  taken from the artefact's record, and what it spent.
- `keelson('agent_runs')` has a run per sub-run whose `parent_run` names the
  conversation's run; `keelson('agent_grants')` names a sub-run's task's
  parent; `keelson('llm_calls')` shows its calls under purpose
  `chat/subrun`.

## Troubleshooting

- **Symptom:** "this brief is the one sub-run … was given".
  **Cause:** the same brief over an artefact that has not changed, while the
  earlier sub-run runs or after it answered.
  **Fix:** change the brief or the artefact, or use the earlier answer.
- **Symptom:** a sub-run's call to an operation is refused as "not a query"
  or not "read-shared".
  **Fix:** declare the operation's fork class, or let the conversation make
  the call itself.
- **Symptom:** "the far lane's wall does not admit the call's label".
  **Cause:** the conversation holds confined content and the sub-runs' lane
  is remote.
  **Fix:** pin the sub-runs to a local lane with `subruns.lane`.
