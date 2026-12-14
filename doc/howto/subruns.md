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
(proposed)). It does not cover runs that outlive the window, several
samples of one request chosen by a verifier, or a host that moves a turn to
another model after failures.

## When to use this recipe

A task splits into parts that each need a clean head — reviewing sections of
a document, checking several claims, reading several windows — and the
conversation's own context is getting long or would mislead the part. Or
the work should be checked by a context that did not do it, or one question
should go to the host's other model.

## Prerequisites

- A chat conversation with the Artefact on: it is the one thing the
  conversation and its sub-runs share.
- For sub-runs that read app windows, a task holding those windows, and
  operations that declare `Fork: app.OperationForkReadShared`; a sub-run may
  call nothing else. The queries of the apps in this tree declare it, and
  `apptest.QueriesDeclareFork` fails a tree in which a registered app's
  agent-facing query declares no class.
- For a check by another model, or a question to one, two configured lanes
  ([ADR-0410](../adr/0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md),
  proposed). With one lane both run on the model that did the work, and a
  verifier's record says so.

## Steps

1. **Turn sub-runs on.** In the plain chat, tick *Sub-runs* in Settings
   before the first message; it is fixed for the conversation. In a chatlet,
   add the key — each value is the start and the most:

   ```yaml
   artefact: true
   subruns: {max: 2, rounds: 8, artefact: write}
   ```

   `subruns` also takes `total` (how many the conversation may start in
   all), `kinds` (a list narrowing the kinds below), `tokens`, `lane`
   (`near` or `far`), `windows` (`off` or `open`, step 6) and `tools` (a
   list narrowing the sub-run's tools).
   `apps/chatlet/book/review-notes.md` is a complete example. For a new
   plain chat window, `BOXER_CHAT_SUBRUNS=true` starts the setting on.

2. **Say in the prompt how the artefact is shared.** A sub-run sees only its
   brief and the artefact. Name the sections a sub-run writes to, and have
   the model write each brief so it stands alone.

3. **Let the model call `subrun`.** It passes a `brief`, a `kind`,
   `artefact: write` when the sub-run should write, and optionally `rounds`.
   A sub-run that answers within the call wait answers at once; a longer one
   is pending, and its answer arrives in a note that starts a turn.

   | `kind` | The sub-run gets | It may |
   | --- | --- | --- |
   | `work` (the default) | the brief, the artefact, the task's windows through read-shared queries | read, and write the artefact when asked and allowed |
   | `verify` | the brief framed by the harness as a claim to check, the artefact, the same queries | change nothing of the work it checks (step 6 gives it a window of its own); its answer begins with a verdict |
   | `consult` | the brief | answer once, with no tools |

4. **Say which model does what, when the host has two lanes.** Set the lane
   rule for the window kind (`BOXER_CHAT_LANE_RULE`,
   `BOXER_CHATLET_LANE_RULE`), or pin in a chatlet with `lane` and
   `subruns.lane`. A pin to a lane the host has not configured is refused,
   so a chatlet meant for any host leaves the choice to the rule.

5. **Tell the host how many calls a lane takes at once**, when it is fewer
   than the sub-runs you allow: `BOXER_LLM_STREAMS` for near,
   `BOXER_LLM_FAR_STREAMS` for far. A model served on the host's own
   hardware often takes one. Calls beyond the number wait in the model
   service's queue, and the wait counts against the lane's timeout
   (`BOXER_LLM_TIMEOUT`, `BOXER_LLM_FAR_TIMEOUT`); the chat starts no more
   sub-runs on a lane than it has streams.

   Where the lane's server keeps one conversation's state per slot, also
   tell the host how many it keeps: `BOXER_LLM_STATES` for near,
   `BOXER_LLM_FAR_STATES` for far
   ([ADR-0420](../adr/0420-lane-states-and-session-names.md), proposed).
   The chat then starts no sub-run that would take the lane past that
   number of conversations in use, every window's counted, so that a
   sub-run does not cost a conversation its state. Unset, the host takes
   the number the server names on its model list (`states` on the model's
   entry) and counts nothing where it names none. On a server several
   hosts share, set each host's share: the server's own number is the
   whole. [Conversation state on a local model server](./model-server-conversation-state.md)
   has the whole arrangement.

6. **Let a sub-run work in a window of its own, when it has to change or
   run something.** A sub-run reads the conversation's windows and changes
   none of them. Started with `windows: open`, a `work` or `verify` sub-run
   may open windows of the apps the conversation's task may open and make
   there the commands the app declares `Fork: app.OperationForkPerInstance`.
   In a chatlet this needs:

   ```yaml
   apps: true
   launch: true
   subruns: {windows: open}
   ```

   and a task whose grant lets it open the app: the conversation asks with
   `request_access` and `open`, for as many windows as it and its sub-runs
   will open together, since each launch counts against that one number.
   The window passes to the conversation's task when the sub-run ends, and
   the conversation reads it before it writes to it. A sub-run makes no
   consequential command and nothing the person would have to accept.

## Patterns

Each row is a way to divide work, the settings that spell it, and the
chatlet in `apps/chatlet/book/` that carries a prompt for it. The chatlets
pin no lane.

| Pattern | `subruns` | Lane rule that fits | Chatlet |
| --- | --- | --- | --- |
| A coordinator hands parts to workers and collects what they write | `{max: 2, artefact: write}` | any | `review-notes.md` |
| Sub-runs read through windows and return short findings | `{kinds: [work], max: 2, artefact: read}` | any | `survey-windows.md` |
| One model writes a plan, another carries out its steps | `{kinds: [work], max: 1, artefact: write, windows: open}` | `far-plans`: the turn on far, the steps on near | `plan-and-carry-out.md` |
| A result is checked by a context that did not produce it | `{kinds: [verify], max: 1}` | `far-turns`, `far-plans` or `near-asks-far` with nothing pinned: the verifier runs on the lane the turn is not on | `draft-and-check.md` |
| The near model works and asks the far model when stuck | `{kinds: [consult], max: 1}` | `near-asks-far` | `second-opinion.md` |

What the settings do not do: a verdict is the verifier's text, and nothing
refuses an answer that was not checked. `draft-and-check.md` declares a stop
(ADR-0370) that notes such an answer in the Stops view; the statement is in
the chat's help page on stops. A consult happens when the model decides to
ask. A worker runs a query only in a window it opened, and a window it
opens may start with what was last worked on in that app, not empty.

## Verification

- The answer's first line is the harness's and begins `sub-run record:`:
  how the sub-run ended, what it spent, the lane and model it ran on, the
  window operations it read, and the artefact revisions it wrote, taken
  from the dispatcher's and the artefact's records. Every line after it is
  the sub-run's. For a `verify` it says whether the model was another than
  the turn's.
- The chat's Analytics view draws the flow: a row for the conversation and
  one per sub-run, with a bar per model call and per round of tool calls,
  and a line per sub-run with how it ended. Open in play publishes the
  same spans as `keelson('chat_flow')`.
- `keelson('agent_runs')` has a run per sub-run whose `parent_run` names the
  conversation's run; `keelson('agent_grants')` names a sub-run's task's
  parent; `keelson('llm_calls')` shows its calls under purpose
  `chat/subrun`, `chat/verify` or `chat/consult`.
- For a sub-run started with `windows: open` the line also lists the
  commands it made, those the call saw only queued or running, and the
  windows it opened with whether the conversation's task lists them;
  `keelson('agent_actions')` has the launch and each command under the
  sub-run's task.
- A sub-run's `describe_app` names, per app, the operations it may call in
  a window it opened and in the conversation's windows.
- The conversation's `completed` entry for a sub-run is named `subrun`,
  `subrun/verify` or `subrun/consult` and has the key of the `subrun` call
  that started it, whether the sub-run answered within the call's wait or
  later.
- `keelson('llm_rations')` lists a lane's streams as the rule
  `lane-streams:<lane>`.
- `keelson('llm_states')` lists the names each lane's server was sent,
  whether each is still counted as in use (`wanted`), and how many prompt
  tokens the server read again under it: `reread_tokens` where the
  request continued the previous one, so the server had lost the state,
  and `changed_tokens` where the chat had changed the request, as a
  compaction does. A model step of the conversation says the same on its
  line.

## Troubleshooting

- **Symptom:** "this brief is the one sub-run … was given".
  **Cause:** the same brief over an artefact that has not changed, while the
  earlier sub-run runs or after it answered.
  **Fix:** change the brief or the artefact, or use the earlier answer.
- **Symptom:** a sub-run's call to an operation is refused as "not a query"
  or not "read-shared".
  **Fix:** declare the operation's fork class, or let the conversation make
  the call itself.
- **Symptom:** "the … lane carries 1 call at once and 1 sub-run of this
  conversation is running on it".
  **Cause:** the lane's streams are filled by the conversation's own
  sub-runs.
  **Fix:** wait for the answer, or raise the lane's streams if its endpoint
  takes more.
- **Symptom:** "the … lane's server keeps 2 conversations at once and
  another chat window's conversation is in use on it beside this one".
  **Cause:** the lane's states (`BOXER_LLM_STATES`) are taken by
  conversations in use, another window's among them; a conversation
  counts for five minutes after its last answer.
  **Fix:** let the conversation do the part itself, send the sub-run to
  the other lane (`subruns.lane`), or raise the number if the server keeps
  more.
- **Symptom:** a call fails on its timeout though the model is up.
  **Cause:** on a lane with few streams the call waited behind others, and
  the wait is part of its time.
  **Fix:** raise the lane's timeout, or lower `subruns.max`.
- **Symptom:** "in a window it opened a sub-run makes only commands
  declared per-instance".
  **Cause:** the app's command declares another fork class or none.
  **Fix:** declare `Fork: app.OperationForkPerInstance` on a command that
  writes only its own window's state, or let the conversation make the
  call once the window has passed to it.
- **Symptom:** "the conversation's task and its sub-runs opened every
  window of … the grant allows".
  **Fix:** the conversation asks `request_access` for more windows of the
  app.
- **Symptom:** "read first: no revision of … is known" on the
  conversation's write to a window a sub-run left it.
  **Fix:** read the window, then write.
- **Symptom:** a sub-run's call in its own window is refused with "the
  grant does not list …".
  **Cause:** a sub-run's window reaches the destinations its app declares
  for a launch, where the conversation's grant holds them when the window
  opens, and nothing else of the grant; a sub-run cannot ask for more.
  **Fix:** the conversation asks for the destination before it starts the
  sub-run, when it is one the app declares for a launch; otherwise the
  conversation makes the call itself.
- **Symptom:** "this conversation has started N sub-runs, the most it may".
  **Fix:** the model does the rest itself; the limit is the profile's
  `SubrunsTotalMax` or the chatlet's `subruns.total`.
- **Symptom:** "the far lane's wall does not admit the call's label".
  **Cause:** the conversation holds confined content and the sub-runs' lane
  is remote.
  **Fix:** pin the sub-runs to a local lane with `subruns.lane`.
