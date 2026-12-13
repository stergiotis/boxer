---
type: how-to
audience: engineer configuring a chat deployment on a local model server, or writing such a server
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# How to keep a conversation's state on a local model server

A model server on the host's own hardware often keeps what it has read
of a conversation in a slot, and has few slots. A call that takes
another conversation's slot makes that conversation read its whole
history again at its next call. This recipe sets a host up so that the
server knows whose state a call continues and which states are
finished, and so that the host starts no sub-run that would cost a
conversation its state. It also shows where to read what happened.

The decisions are
[ADR-0420](../adr/0420-lane-states-and-session-names.md) (proposed). It
does not cover a hosted provider that caches by content, and nothing
here was measured as a trial.

## When to use this recipe

- A chat's turn takes long though the model is fast, and the server's
  log shows it reading the whole prompt again.
- Several chat windows, sub-runs or hosts use one server with fewer
  slots than there are conversations.
- You write or configure a server and want to know what a boxer host
  sends and reads.

## How the parts fit

| Part | What it does | You see it as |
| --- | --- | --- |
| The name | every call says whose state it continues | a header on the request |
| `final`, `released` | the host says a state is finished: a title call, an ended sub-run, a retired conversation | two more headers |
| The states number | how many states this host may keep warm on the lane | `BOXER_LLM_STATES`, or `states` on the server's model list |
| The table | the names this host sent and which are still in use | `keelson('llm_states')` |
| The start rule | the chat starts no sub-run past the lane's states | a refusal the model reads |
| The count | what a call read again, and whether the server or the chat caused it | `reread_tokens`, `changed_tokens`; a note on the model step |
| The account | what the server says it did for the call | columns of `keelson('llm_calls')` |
| The signal | a window that keeps losing its state | `reread` in `keelson('moderator_signals')` |

The host informs and the server decides. The host never holds a
person's turn back for a state; it only declines to start sub-runs of
its own accord. Everything travels in the calls and their answers: there
is no second channel between host and server.

## Prerequisites

- A lane whose endpoint the host counts as local, or lists in
  `BOXER_LLM_TRUSTED_HOSTS`. Only such a lane is sent names.
- For the hints and the account: a server that implements the extension
  below. A server that implements none of it is served as before, and
  the count still works where it reports cached tokens.

## Steps

1. **Check that the lane sends names.** The default header is
   `X-Boxer-Session`. Where the server keys its sessions on another
   header, name it:

   ```sh
   export BOXER_LLM_SESSION_HEADER=X-Session-Id   # near lane
   export BOXER_LLM_FAR_SESSION_HEADER=none        # far lane: send no name
   ```

2. **Say how many states the host may keep warm.** Leave it unset where
   the host has the server to itself and the server names `states` on
   its model list. Set it otherwise, and always on a shared server: the
   server's number is the whole, and each host needs its share.

   ```sh
   export BOXER_LLM_STATES=2
   ```

   Set the lane's streams (`BOXER_LLM_STREAMS`) to the server's slots as
   well ([sub-runs how-to](./subruns.md), step 5).

3. **On a server several hosts share, label each host.**

   ```sh
   export BOXER_LLM_SESSION_PREFIX=host-a
   ```

   Names then read `host-a/<conversation>`, and the server can tell the
   hosts' states apart.

4. **Nothing to do in the chat.** It marks its title call final,
   releases a sub-run when it ends and a conversation when it retires,
   and asks the service before it starts a sub-run. Another app does the
   same through [`llm.Request`](../../public/keelson/runtime/llm/client.go)
   (`SideCall`, `Final`) and `llm.Client.Release`.

## What a server implements

Each row is optional. Names are paths: `a/b` is a child of `a`.

| Direction | Where | What |
| --- | --- | --- |
| host → server | the name header | whose state the call continues |
| host → server | the name header + `-Final: 1` | the name will not be used again |
| host → server | the name header + `-Released: a,b` | names the host has finished with, at most 32 |
| server → host | the model's entry on `GET /models` | `states`: how many named states it keeps at once |
| server → host | the answer's `usage` | `prompt_tokens_details.cached_tokens` |
| server → host | the answer | `timings`: tokens read and answered, and the time each took |
| server → host | the answer | `state`: `served` (`held`, `restored`, `read`), `source`, `place`, `evicted_tokens`, `queue_ms` |

A streamed answer carries `timings` and `state` in the chunk that
carries `usage`. The exact members and how a malformed one is read are
in ADR-0420 §SD7.

What the host asks of a server that must give up a state: a finished
one first, the state of the caller's parent last, and otherwise the one
that is cheapest to read again.

## Verification

- In a chat window, **View ▸ Model server** shows the same for the
  window's conversation without a query: how much its calls read again
  and by which cause, each lane's header, states and who wants one now,
  and the calls that cost with the server's words. The two tables below
  cover every window.

- The lane's number and where it came from:

  ```sql
  SELECT lane, name, wanted, calls, prompt_tokens,
         reread_tokens, changed_tokens, lane_states
  FROM keelson('llm_states') ORDER BY name
  ```

  A conversation in use is `wanted` for five minutes after its last
  answer. A finished sub-run and a title call have no row.

- What each call read again and what the server said of it:

  ```sql
  SELECT conversation, input_tokens, cached_input_tokens,
         reread_tokens, changed_tokens,
         served, place, evicted_tokens, server_queue_ms
  FROM keelson('llm_calls') ORDER BY at
  ```

  `reread_tokens` is the server's doing: the state was given up or could
  not be continued. `changed_tokens` is the chat's: a compaction or a
  changed tool list. Both are −1 where nothing can be told, as for a
  conversation's first call.

- In the chat, a model step that read 2,000 tokens or more again says
  so on its line, with the cause.
- `keelson('moderator_signals')` has `reread` raised for a window whose
  calls read 8,000 tokens or more again three times in ten minutes. It
  is recorded and slows nothing.

## Troubleshooting

- **Symptom:** `llm_states` is empty though conversations ran.
  **Cause:** the lane sends no name: its endpoint is neither local nor
  trusted, or its header is set to `none`.
  **Fix:** see step 1 and the prerequisites.
- **Symptom:** `reread_tokens` is high on a conversation's calls.
  **Cause:** more conversations are in use on the lane than the server
  keeps states for.
  **Fix:** set the states number so that the chat starts fewer sub-runs
  there, send sub-runs or titles to the other lane, or give the server
  more slots.
- **Symptom:** two hosts on one server still take each other's states.
  **Cause:** each took the server's whole number as its own.
  **Fix:** set `BOXER_LLM_STATES` on each host to its share.
- **Symptom:** `changed_tokens` is high.
  **Cause:** the chat changed what the server had read. A compaction
  does so once by design.
  **Fix:** none for a single compaction; repeated ones point at a
  context setting that is too small for the work.
- **Symptom:** a sub-run is refused with "the … lane's server keeps …".
  **Cause and fix:** [sub-runs how-to](./subruns.md), Troubleshooting.

## See also

- [ADR-0420](../adr/0420-lane-states-and-session-names.md) (proposed) —
  the decisions and their reasons.
- [ADR-0421](../adr/0421-engine-log-ingestion.md) (proposed) — a
  server's own logs as facts on the server's machine, for what an
  answer does not carry.
- [Sub-runs how-to](./subruns.md) — lanes, streams and the sub-run
  settings.
