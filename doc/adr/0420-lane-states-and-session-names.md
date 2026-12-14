---
type: adr
status: proposed
date: 2026-12-13
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0420: A lane holds calls and states — a name says whose state a call continues, and the server decides

## Context

A model server does two things for a conversation that are easy to take
for one. It **computes**: a call occupies a place in the server's batch
while it is read and answered, and a server that batches answers more in
total the more of those places are taken. It **keeps state**: what it
has already read of a conversation, so that the next call reads only
what is new. Hosted providers keep that state by content, as a cache of
request prefixes with a lifetime. A server run on the host's own
hardware often keeps it by slot: a fixed number of slots, each a place
in the batch and one conversation's state at once.

The two pull apart. Places in the batch are interchangeable, and filling
every one of them is the best use of the hardware. States are not: a
call is cheap only where its conversation's state is. A server that puts
a call into whichever slot is idle evicts the state that was there, and
the evicted conversation reads its history again at its next call.

The host has one of the two numbers.
[ADR-0410](./0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md)
(proposed) §SD12 gives a lane its **streams**, the calls it carries at
once. Nothing says how many conversations a lane can keep warm, and
nothing tells the server which of the states it holds are still wanted.
[ADR-0254](./0254-model-inference-as-a-keelson-capability.md)'s updates
of 2026-12-11 and 2026-12-13 send the conversation's name to a local
server, with a suffix for a side call; a sub-run's conversation id
already extends its parent's
([ADR-0412](./0412-sub-runs-a-fresh-context-run-the-harness-starts-for-the-model-inside-the-conversations-window.md),
proposed).

One recorded chat session of 2026-12-13 is the evidence at hand: eight
scripted conversations against a local inference server with two slots,
a context of 65,536 tokens and a mixture-of-experts model. It is a single run on one
machine, not a trial under `doc/trials`, and its figures are not to be
quoted as measurements of the system.

- Requests that decoded beside another ran at nearly the rate of
  requests that decoded alone, so two occupied slots answered close to
  twice as much. Few requests decoded alone, and the overlaps were
  reconstructed from the server's request log.
- The costliest avoidable work was reading again after an eviction, not
  waiting for a place: a title call that took the live conversation's
  slot, and two sub-runs that between them took both slots and left
  their own parent without one.
- A sub-run's first request was about a seventh the size of its
  parent's history at that point. Giving up the parent's state to gain a
  place for the sub-run costs more reading than the place saves.

Two deployments exist. In one, a host talks to a server of its own. In
the other, many hosts share one server, and none of them sees what the
others have put on it. Observed on 2026-12-13: where the shared server
runs on a machine of its own, each host keeps its records in a facts
store on its own machine, and the server's logs stay on the server's.
Nothing but a call's answer travels from the server to the host that
made the call.

## Decision

A lane has two resources, its streams and its **states**. The host
names the state every call belongs to, says when a state is finished,
and limits what it starts of its own accord to its share. Which state a
server keeps and which it gives up is the server's decision, and the
server's answer carries its account of the call.

| Part | What it does | Decided in |
| --- | --- | --- |
| The states number | how many states this host may keep warm on a lane | SD1 |
| The name | says on every call whose state the call continues | SD2 |
| `final`, `released` | say that a state is finished | SD3 |
| The table | the names this host sent, which of them are wanted | SD4 |
| The start rule | the chat starts no sub-run past the lane's states | SD4 |
| The account | what the server did for the call, and what the host counted as read again | SD5 |
| The signal `reread` | the moderator's record of a window that keeps losing its state | SD5 |
| The wire | the headers and members all of this travels in | SD6, SD7 |

How the parts meet on one call:

1. An app sends a completion. The service's wall and rations decide as
   before; nothing here refuses or holds a call.
2. The service enters the call's name in the lane's table and sends the
   name in a header, with `final` where the app said so and with the
   names released on the lane since its previous call.
3. The server places the call as it sees fit and answers. Its answer
   may say what became of the state and what the place cost.
4. The service compares the answer with the name's previous call, counts
   what was read again and why, and puts the count and the server's
   account on the call's row, in the reply and on the call's event.
5. The chat shows a large re-read on the model step, and the moderator
   counts repeated ones. When a sub-run ends or a conversation retires,
   the chat releases the name, and step 2 of the lane's next call tells
   the server.

### SD1 — A lane has states beside its streams ✓

A **state** is what a server keeps for one name between calls. A lane
has a number of states, set per lane as its streams are
(`BOXER_LLM_STATES`, `BOXER_LLM_FAR_STATES`). It is what the deployment
expects this host may keep warm on the lane: a server's slots and
whatever it can restore cheaply where the host has the server to itself,
a share of that where it does not (SD6).

Where the deployment sets none, the service takes the number the lane's
server names on its model list (SD7), asked once when the service
starts. The deployment's number comes first: on a shared server it is
the host's share, and the server's own number is the whole. A lane with
neither has an unknown number, which limits nothing.

`describe` reports the number with the lane's streams and says where it
came from. It reports none for a lane that sends no name: a server that
is told no names keeps no state by name. Like the streams, the number
is the deployment's and is not part of a profile's fingerprint.

A lane whose provider keeps state by content has no such number. It has
a lifetime, after which the state is gone however few there are. That
case is left to a later record (Deferred).

### SD2 — A name is a path ✓

The name a call carries is a path, read from the left:

```
[<instance>/]<conversation>[/<side call>]
[<instance>/]<conversation>/subrun/<key>
```

A name that extends another by `/…` is its child.

- A call that continues a conversation's messages carries the
  conversation's own name. The summariser's call is one, since its
  request extends the turn's
  ([ADR-0316](./0316-compaction-as-a-journal-entry-plan-act-apply.md),
  update of 2026-12-13).
- A call that belongs to a conversation without continuing its messages
  carries a child's name (`llm.Request.SideCall`). The title call is
  one; sub-runs had the form already.
- `<instance>` is a label the deployment sets for the host
  (`BOXER_LLM_SESSION_PREFIX`), empty by default. It is for a server
  several hosts share: it keeps their names apart and lets the server
  see which states belong together. It is one segment, and a slash, a
  comma, a space or a control character in it is refused when the
  service is built. It names a host, not a person. The call row, the
  trail and the ration accounts keep the conversation's id without it.

The name goes only to a lane the wall counts as local or trusted
(`BOXER_LLM_TRUSTED_HOSTS`). A server on another machine that is not
listed there receives unnamed calls, and nothing of SD3 and SD4 reaches
it. Listing it also declares it fit for confined content, a second
statement the deployment may not want to make for the first one's sake
(Deferred).

### SD3 — The host says when a state is finished ✓

A server can only guess from a state's age whether it is still wanted.
The host knows more, at two moments:

- **`final`** — a call whose name will not be used again says so
  (`llm.Request.Final`). The title call is one. The host sets it only
  for a call it makes exactly once under a name; a wrong `final` costs
  a re-read, not an answer.
- **`released`** — the window that called under a name tells the
  service it has finished with it (`llm.Client.Release`), and the
  service puts the name on the lane's next call, whichever window makes
  it. The word cannot ride on a call of the name's own: a sub-run's end
  is known only after its last answer, and a closed window makes no
  further call. The chat releases a sub-run when it has ended, and a
  conversation with everything below it when the conversation retires:
  its window closes, the person starts another, or a stop ends it.

The edges:

- Only the window that called under a name can release it.
- A name released while a call under it still runs goes out once that
  call has ended: a server cannot mark a state finished that a request
  is using.
- Names that went out on a call that failed without an answer are
  carried again.
- A name released when no call follows, as when the host stops, is
  never announced. The server's own rule for old states covers it.

Both are hints, sent in headers beside the name (SD7). A server that
ignores them behaves as before.

### SD4 — The model service keeps the table; the share limits what the host starts, never the person ✓

The model service keeps, for each lane that sends a name, the names it
has sent: who called under each, when, the size of its last prompt and
what was read of it again (SD5). It keeps the table because every
window's calls pass through it, while a window knows only its own
conversation. `keelson('llm_states')` lists it. A final call gets no
row, and a released name leaves it. The table holds what this host
asked a server to keep, not what the server holds.

A name is **wanted** while a call under it is in flight and for five
minutes after its last answer
([`llm.StateWantedFor`](../../public/keelson/runtime/llm/states.go)).
The service cannot see a person reading an answer, so the time stands
in for it.

Where the lane's number of states is known:

- **The chat does not start a sub-run that would take the lane's wanted
  names past its states**, as it does not start one past the lane's
  streams (ADR-0410 §SD12). The conversation counts its own state and
  its running sub-runs. The service counts every other wanted name on
  the lane and answers the asker with the number (`runtime.llm.states`),
  not with the names: one window does not learn another's
  conversations. A conversation alone on a lane with *n* states runs at
  most *n* − 1 sub-runs beside it there. Two conversations in use on a
  lane with two states start no sub-run there.
- **The refusal says which case it is**: this conversation's sub-runs
  hold the states (start it when one has answered), other conversations
  do (do this part yourself), or the conversation alone takes them,
  where it says where the number came from.
- **A person's turn is never held back for a state.** A third window on
  a lane with two states sends its turn, and the server gives up a
  state for it. The service refuses and holds nothing by the table.
- **The count is not a reservation**: two windows that ask at the same
  moment each see the free state.

More wanted names than states is a fact of the table, and what it costs
shows on each call (SD5).

What the host asks of a server that must give up a state, and follows
in what it starts: a finished state first, the state of the caller's
parent last, and among the other wanted states the one that is cheapest
to read again. A small state is worth giving up for a place in the
batch; a large wanted one is not.

### SD5 — Every call says what was read again, and why ✓

Two accounts of a call sit on its row. One is the server's and is there
where a server gives it. The other is the service's own and needs only
the cached-token count servers report already.

**The server's account.** A member of the answer beside its usage,
which a client that does not know it ignores (SD7):

- what became of the call's state: held, restored, or read in full, and
  where the reused tokens came from;
- why the call got the place it got, and how many tokens of another
  state were given up for it;
- how long the call waited for a place, and how long the server spent
  reading and answering.

**The service's count.** How many tokens of the name's previous prompt
the server read again: the previous prompt, or the call's own where
that is the shorter, less the tokens served from state. The service
also says whose doing it was. It keeps, per name, a hash of each
message of the last answered request and the digest of its tools; a
request **continues** the last one when it has the same tools and
begins with the same messages.

| Count | The request | Whose doing | Examples |
| --- | --- | --- | --- |
| `reread_tokens` | continues the previous one | the server's | a state given up for another call; one the server could not go back to |
| `changed_tokens` | does not continue it | the harness's | a compaction; a changed tool list; an earlier message rewritten |

Both are absent, not zero, where nothing can be told: a name's first
call, and a server that reports no cached tokens.

**Where they go.** The server's account and the two counts are on the
call's row, in the ring (`keelson('llm_calls')`) and on the trail. The
counts are also in the call's reply (`llm.Response`), on the call's
event for moderators (`runtime.llm.event.call`, with the server's
`served` and `evicted_tokens`), and summed on the name's row of the
table.

**Who reads them.**

- The chat's model step says on its line, from 2,000 tokens up, how
  many tokens were read again and which of the two it was. Where the
  server gave an account it also says that a state was brought back,
  and a wait for a place of two seconds or more.
- The chat's Model server view sums the conversation's calls, its
  sub-runs', its title's and its summaries': how much was read again by
  cause, each lane with its name header, its states and who wants one
  now, and the calls that cost, each with the server's words. It draws
  the replies the window received and asks the service only for the
  lanes' counts (`States`); the chat is not granted the two tables,
  which hold every window's calls, and hands the conversation's rows to
  play instead.
- The built-in moderator
  ([ADR-0302](./0302-a-built-in-moderator-loop-signals-and-an-escalation-ladder.md))
  raises a signal `reread` on a window whose calls read 8,000 tokens or
  more again three times within ten minutes. It counts `reread_tokens`
  alone: what a changed request read again is the harness's own cost
  and says nothing of the lane. Like `queue` it is recorded and never
  escalates: a state the server gave up is contention, not a loop to
  slow.

**What the answer does not carry.** A call that was never answered has
no account; the server's own log has that line. The per-call statistics
of a mixture-of-experts router are too large for an answer; they stay in
the server's log, for the machine the server is on (ADR-0421, proposed).

### SD6 — One host or many: the same protocol, and no other exchange ✓

Nothing passes between a host and a server but the calls and their
answers: the OpenAI wire with the extensions of SD7, the model list
included. There is no status endpoint a host polls and no log of the
server a host on another machine reads. Decided on 2026-12-13: a second
channel would need its own trust, its own address and its own failure
handling for what the answer of a call already carries.

The server decides and the host informs. A host with a server to itself
is the case in which its share is all the server has. What a shared
server adds is on the server's side: a queue and an eviction rule that
are fair between instances, which SD2's first segment gives it the
means for. The host does not learn the server's occupancy and does not
try to: a count kept by one of several hosts would be wrong by what the
others hold. The table of SD4 is of the host's own names.

Three arrangements were checked against this on 2026-12-13: a server
beside one host on a person's machine, several hosts on one machine with
one server, and a server on a machine of its own. The first two reach
the server on loopback and are named without further settings. The
third needs the server listed as trusted (SD2). Where a deployment fixes
a server's slot count by the role of its machine, the lane's streams
are set from the same number by hand: nothing derives one from the
other.

### SD7 — The extension is specified here, and names no server ✓

What a host sends and reads beyond the OpenAI wire is specified by this
record, for any server to implement. It is not one server's interface
that boxer follows. Every part is optional for a server: one that knows
none of it is served as before.

**What the host sends**, to a lane that is named (SD2):

| Header | Value | Meaning |
| --- | --- | --- |
| the name header | a name (SD2) | whose state the call continues |
| the name header + `-Final` | `1` | the name will not be used again |
| the name header + `-Released` | names separated by commas, at most 32 | states the host has finished with on the lane; they need not be below the call's own name |

The name header is `X-Boxer-Session` by default
([`llm.DefaultSessionHeader`](../../public/keelson/runtime/llm/lanes.go))
and a setting per lane (`BOXER_LLM_SESSION_HEADER`,
`BOXER_LLM_FAR_SESSION_HEADER`): servers and the routers in front of
them commonly take the header they key a session on as a setting of
their own. The value `none` sends no name; a deployment that lists a
remote provider as trusted sets it, since the wall counts that provider
as local. A name that is not a header name, or one the client sets
itself, is refused when the lane is built.

A name holds neither a comma nor a space: a released name that does is
left out of the list, and a conversation's name that does is not sent.
The hints carry the host's first segment as the name does, and neither
is sent without the name.

**What the host reads**, each part optional:

| Where | Member | Meaning |
| --- | --- | --- |
| the model's entry on `GET <endpoint>/models` | `states` | how many named states the server keeps at once: a whole number of 1 or more, anything else read as not said |
| the answer's `usage` | `prompt_tokens_details.cached_tokens` | prompt tokens served from state (the OpenAI member, read before this record) |
| the answer | `timings`: `prompt_n`, `prompt_ms`, `predicted_n`, `predicted_ms`, `cache_n` | tokens read and answered and the time each took, as the llama.cpp server's documentation gives them (read on 2026-12-13) |
| the answer | `state`: `served`, `source`, `place`, `evicted_tokens`, `queue_ms` | specified here for what neither of the above carries |

- `served` is one of `held`, `restored` and `read`. It says what kind of
  state the reused tokens came from, not whose: a call can be served
  the beginning it shares with another name, a system prompt and tools,
  from that name's state. What a name's own previous prompt lost is the
  service's count (SD5).
- `source` (where reused tokens came from) and `place` (why the call
  got the place it got) are the server's own words and are kept as
  given.
- `prompt_ms` is the time until the prompt was read, not a reading
  rate: a server may count in it a wait behind another call's reading,
  which `queue_ms`, the wait for a place, does not include (seen in the
  second drive of the verification plan).
- When an answer is streamed, `timings` and `state` are read from
  whichever chunk carries them, the last one counting; a server that
  writes them for this record puts them in the chunk that carries
  `usage`.
- A `served` outside the set, a negative count and a time that is not
  one are read as not reported.

## Alternatives

- **The host pins a call to a slot.** Some servers take a slot number
  with a request. Rejected: the host would have to know the server's
  layout and keep its own table of which conversation sits where, and
  two hosts on one server would each keep a different table.
- **Slots for every session the deployment may have.** Rejected as the
  rule, though a deployment is free to do it: the number of open
  conversations is not bounded by anything the host controls, each
  slot's context is memory set aside at start, and the states that
  matter are the few in use.
- **The host owns the budget and refuses calls past it.** Rejected: it
  holds a person's turn back for a resource the host cannot see when
  the server is shared, and the server's eviction is the cheaper outcome
  than a refused turn.
- **The count in each chat window.** Built first and replaced. A window
  knows its own conversation and its sub-runs; a recorded session
  (Verification plan) had two windows and two sub-runs on two slots,
  which no window could count. A second app that calls the model would
  have built the count again.
- **A state in the caller's own tree given up before another
  conversation's.** Asked of a server in an earlier text of SD4.
  Rejected: with the host's first segment in front (SD2) a server
  cannot tell where a conversation's tree begins, and the rule would
  give up a large state of the caller's own before a small one of
  another's.
- **The service refuses or holds a sub-run's first call on a full
  lane.** Rejected: a refusal after the start has already cost the brief
  and the sub-run's task and counts towards the moderator's `errors`
  signal, a held call waits inside the sub-run's own time limit, and the
  service cannot tell a call the host started of its own accord from a
  person's turn under a child's name.
- **A status endpoint, or the server's log read by its hosts.** Either
  tells a host more than an answer does: the server's occupancy, the
  calls of others. Rejected by SD6: the host has no use for what it
  cannot act on, and what it can act on is about its own calls.
- **One server's header and member names.** The name header was first
  sent under a name that carried one server's name. A server named in the
  wire ties the runtime's public interface to a program its users may not
  have, and a second server would need a second name.
- **The name in the request body** (`prompt_cache_key`, `user`). Kept
  out for the reason ADR-0254's update gives: a header leaves the
  prompt's size, the canaries and an approval's digest unchanged.
- **No hints; let the server age states out.** This is the behaviour
  without SD3. Kept as what a server falls back to, and as the one rule
  left for a name released when the host stops.

## Consequences

### Positive

- A sub-run no longer costs its own parent its state where the lane's
  states are set.
- A server told which states are finished can keep the wanted ones
  without guessing.
- One description covers a server of the host's own and a shared one.
- An app other than the chat that names its conversations is counted and
  can release without building either.

### Negative

- Two more settings per lane and one for the host, each of which a
  deployment can set wrongly: too few states start fewer sub-runs than
  the server could keep, too many protect nothing.
- The hints are worth what the server makes of them, and the host cannot
  check that.
- Wanted is read from time. A conversation the person returns to after
  six minutes was not counted, and one they left four minutes ago still
  is.
- The table is the service's memory. A host that restarts forgets the
  names it sent: none of them is released, and the count starts at the
  calls that follow.
- On a shared server nothing checks a host's number against the others'.
  Two hosts that each take the server's own number, or are each set to
  it, together start more than the server keeps.
- A name's first segment tells a shared server's operator which host a
  conversation belongs to.
- A server on another machine is named only if the deployment declares
  it trusted for confined content as well.
- A server on an open port takes any name from anyone: a caller that
  uses another's name continues, and so evicts or overwrites, that state.
  The names separate hosts that cooperate and protect nothing.

### Neutral

- No request body, prompt section or tool changes: a profile's
  fingerprint and the preservation recordings are unaffected.
- A server that knows none of this is served as before.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `llm.Request` | `SideCall`, `Final` | the client's wire form; the service's headers |
| `llm.Client`, the `runtime.llm.*` family | `States` (`runtime.llm.states`, request and reply) and `Release` (`runtime.llm.release`, a publish); both within the client capability an app already declares | the chat's sub-run start rule and its retire |
| `llm.SessionHeader` | replaced by `llm.DefaultSessionHeader`, the default of a lane setting, with the value `X-Boxer-Session` | a server that reads the earlier name; a caller of the constant |
| `llm.Config`, `llm.LaneConfig` | `States` and the name header per lane; the session prefix | tests building a config: none required |
| ADR-0009 registry | `BOXER_LLM_STATES`, `BOXER_LLM_FAR_STATES`, `BOXER_LLM_SESSION_PREFIX`, `BOXER_LLM_SESSION_HEADER`, `BOXER_LLM_FAR_SESSION_HEADER` | `doc/env-vars.md` regenerated |
| `openaichat` response types | `timings` and `state` read where present | the service's mapping to the call row |
| `llm.Description`, `runtime.llm.describe` wire | each lane's states and where the number came from; the header it names calls with, empty for a lane that sends no name | the chat's sub-run start rule; the chat's Model server view |
| the model-list probe | reads `states` beside the context size, in the one request; a lane with its context size set is now asked too when it sets no states | `llm.ProbeStates` |
| `llm.Response`, the reply's wire | `RereadTokens`, `ChangedTokens`, each optional | the chat's model step |
| the call row, `keelson('llm_calls')` | the server's account of the call (state, place, tokens given up, wait, reading and answering time) and the service's two counts of what was read again, each optional | the durable `llmCall` kind's memberships; the OpenAI client's response type |
| `keelson('llm_states')` | new: a row per name a lane was sent, with whether it is wanted and what was read again, by cause | `llm.RegisterIntrospect` |
| `runtime.llm.event.call`, `llm.CallEvent` | `reread_tokens`, `changed_tokens`, `served`, `evicted_tokens` | ADR-0300's event; the moderator's reading of it |
| the built-in moderator | signal `reread`, a column of `keelson('moderator_signals')` | ADR-0302's signal table |
| chat | asks the service before a sub-run starts; releases a sub-run at its end and a conversation when it retires | the sub-run tests |
| chat, the View menu | new view Model server | the help book's page; scene `chat-model-server` |
| `llm.ScriptReply` | `usage`: a scripted reply's token counts and the server's account of it | scenes that show a state kept and one lost |

## Migration — Tier 1

One default changes what is on the wire: the name header's name. A
server that reads the earlier name receives unnamed calls from a host
built after the change until the deployment sets the lane's header
setting to that name, or the server reads the new one. Every other
setting defaults to the behaviour before it: no states number, no prefix,
no hint a server must understand. The call row's new columns are empty for
rows written before them and for servers that report nothing.

## Verification plan — Tier 1

Tests, against scripted clients and a scripted model list:

- **M1 — the share.** ✓ The service counts the names of two windows and
  a sub-run, tells an asker the number beside its own and no name, and
  gives a final call no row. A lane with *n* states starts at most
  *n* − 1 sub-runs beside a conversation, and a wanted name of another
  window refuses a sub-run. The last is tested with the service's
  answer scripted, since the chat's test rig journals one window. That
  nothing holds a turn has no test.
- **M2 — the hints.** ✓ A title call is final; a window releases only
  what it called under; the lane's next call, from another window too,
  carries the names once; a name released while its call runs goes out
  after it; a conversation that retires is released.
- **M3 — the account.** ✓ A scripted answer's account lands on the call
  row, plain and streamed, and an answer without one leaves the fields
  absent. The trail's row is tested as the row the recorder is handed,
  not as read back from a store. The service's count is tested for a
  held state, a lost one, a changed request, changed tools and a server
  that reports nothing; in the reply, on the event, on the row, on the
  chat's step line, and as the moderator's signal.
- **M4 — the names.** ✓ The name and hint headers go out under the
  lane's setting and under the default: each lane's own setting,
  `none`, a trusted remote host, and the refusal of a name that cannot
  be sent.
- **M5 — the states number.** ✓ A model list that names `states` gives a
  lane its number where the deployment sets none; the deployment's
  number comes first; a number that is not a whole one of 1 or more is
  read as not said.
- **M6 — the view.** ✓ The chat's Model server view sums a
  conversation's record by cause and draws each lane's lines; a
  conversation's record holds its sub-run's calls beside its own. A
  scene, `chat-model-server`, runs three turns against a scripted model
  whose third reply says the state was given up, and reads the view's
  count line, the cause, the lane's lines and the call's line with the
  server's words. A second scene, `chat-model-server-two-windows`,
  opens two windows on a lane of one state and reads the other
  window's conversation in the count before and after the second
  window's first turn. The view has not been read by a person who runs
  a model server.

Runs of 2026-12-13 and 2026-12-14, each a single run on one machine
against a local inference server with two slots and a context of 65,536
tokens. They
are observations, not trials under `doc/trials`, and their figures are
not measurements of the system:

| Run | Conditions | Observed |
| --- | --- | --- |
| Recording | two scripted conversations in parallel, one starting sub-runs; states not set; the server read no hint | All 113 requests were named: 106 a conversation's, 5 a sub-run's, 2 final title calls. The server read 437,956 of 3,794,365 prompt tokens again (11.5%) and gave up a state 13 times, 10 of them in 13 consecutive requests in which two conversations and two sub-runs wanted a state on two slots. |
| First drive | the same server; lanes set to two states, then one | One conversation started one sub-run on two states and kept its state throughout; on one state the sub-run was refused with SD4's text. Two hosts at once, each set to two states: the server gave up a state 11 times in 39 requests, and each host's table counted what the server's log gives call by call (30,071 and 16,198 tokens). |
| Second drive | a build of that server that reads both hints, gives the account and names its states; states not set on the host | Each host took 2 from the model list, and every call's row carried the account. Alone, a conversation's state was held for every call after its first; the finished title state was the one given up for its sub-run, at no tokens. Two hosts at once each took the whole number, so four states were wanted on two slots: the server gave up a wanted state 5 times in 35 calls, and the service counted 29,591 and 16,164 tokens read again. On each of those calls its count was the server's own figure of tokens read, or smaller by what the prompt had grown. |
| Third drive, 2026-12-14 | a later build of that server that also keeps a given-up state on disk; states not set on the host; the chat's Model server view read after every turn | Two windows in one host: with both conversations in use the sub-run was refused with SD4's text, and after the second window closed its name went out as released on the first's next call and the sub-run started. A conversation with the chat's context set to 32,768 tokens compacted four times in seven turns; each next call was counted as a changed request (5,581 to 9,312 tokens, 26,909 together) and none as a lost state. An edited last message and a regenerate read 843 and 0 tokens again. Three hosts at once on the two slots: 33 calls, none read 2,000 tokens or more again; the server gave up a state for most calls that came back to a slot and brought the state back with 20 to 760 tokens left to read. The view's sums matched the hosts' call rows in each run. The machine suspended twice during the runs, so no time from them is stated. |

What the runs say about the design:

- More wanted states than slots is not mended by any order of giving
  up. In the recording a count kept per window would have left three
  wanted states on two slots, which is why the table is the service's
  (SD4).
- Two hosts that each take a shared server's whole number start more
  than it keeps (Consequences). The share is the deployment's to set.
- In the second drive a title call was once given the place of its own
  conversation's state, 14,674 tokens, while the other slot was
  answering. The server brought the state back from a point it had
  kept, and 946 tokens were read again. In the third drive this was the
  usual case, a title call being a third name on two slots, and it cost
  the conversation's next call 21 to 31 tokens.
- A context that leaves little room above the chat's fixed part
  compacts nearly every turn, and each compaction is a changed request
  the server reads from the cut on. The count by cause shows it; the
  compaction's own constants are [ADR-0316](./0316-compaction-as-a-journal-entry-plan-act-apply.md)'s.
- A refusal that said "1 other conversation is in use" was read by the
  model as an app window it could close. SD4's text now says another
  chat window's conversation, and that no window the model can close
  frees it.

Open:

- Before this record is accepted, the scripted conversations of the
  recording are recorded again with a states number set, and the two
  recordings are stated with their conditions.
- Not driven: the step's line on a screen; the durable row read back
  from a store; a far lane beside the near one.

## Deferred

- A window that shows the person a lane's oversubscription as a problem
  ([ADR-0413](./0413-app-problems-a-window-publishes-its-current-problems-as-records-the-runtime-lists-and-one-widget-draws.md),
  proposed). The table and the moderator's signal carry the fact, and
  the model step's line says when a turn's history was read again; no
  window draws the lane's state.
- Wanted from what the app says instead of from time: a turn's end, a
  window brought to the front.
- A reservation, so that two windows asking together do not both take
  the one free state.
- The service seeing a closed window itself. The window host's reader
  does not tell a closed window from one not yet shown, so the app says
  so when it retires.
- A call that names no conversation. It goes out unnamed, is in no
  table, and a server places it as it places any unnamed call.
- A lane that keeps state by content: its lifetime as a lane setting,
  and what the host does about a tool that outlasts it.
- States the host measures. A server can say its number (SD1); nothing
  infers one from what was read again.
- A host's share of a shared server, said by the server per instance
  instead of set per host.
- The lane's streams from the server, as its states are. The streams
  are a rule the service installs when it starts.
- A priority among calls for the server's queue (a person's waiting
  turn before a sub-run or a title).
- The first segment as an identity the server can check. It is a label.
- Sending the name to a server without declaring it trusted for confined
  content.
- State shared across names, such as a system prompt several
  conversations begin with.

## Updates to accepted records

Applied on 2026-12-13 with the name header's setting, as a dated entry
under the record's `## Updates`:

- **ADR-0254 — the name header is a lane setting.** "The header a
  completion names its conversation with is named by a setting of the
  lane, `X-Boxer-Session` by default, and its meaning is specified by
  ADR-0420 §SD2 and §SD7 for any server."
- **ADR-0300 — the call's event says what was read again.** The event
  of §SD7 gains `reread_tokens`, `changed_tokens`, `served` and
  `evicted_tokens`, and the client family gains `runtime.llm.states` and
  `runtime.llm.release`.
- **ADR-0302 — a signal `reread`.** A sixth signal beside §SD3's five,
  recorded and never escalating.

## Status

Proposed — awaiting review by the code owner. SD1–SD7 are built and
tested against scripted clients (2026-12-13). The hints, the server's
account and the number on the model list change nothing until a server
implements them: one local inference server was changed to do so on
2026-12-13 and driven once (Verification plan), and no other is known
to. The service's own count needs only the cached tokens a server
reports. The second recording the verification plan asks for is open.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0254](./0254-model-inference-as-a-keelson-capability.md) — the model service, its wall, and the session header.
- [ADR-0410](./0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md) (proposed) — lanes, and §SD12 their streams.
- [ADR-0412](./0412-sub-runs-a-fresh-context-run-the-harness-starts-for-the-model-inside-the-conversations-window.md) (proposed) — sub-runs and their conversation ids.
- [ADR-0316](./0316-compaction-as-a-journal-entry-plan-act-apply.md) — what a changed request costs a kept state.
- [ADR-0300](./0300-metered-model-calls-and-rules-a-moderator-writes.md) — the call's event, which carries what was read again.
- [ADR-0302](./0302-a-built-in-moderator-loop-signals-and-an-escalation-ladder.md) — the built-in moderator and its signals.
- [ADR-0413](./0413-app-problems-a-window-publishes-its-current-problems-as-records-the-runtime-lists-and-one-widget-draws.md) (proposed) — where a window would say a lane's states are oversubscribed.
- [ADR-0421](./0421-engine-log-ingestion.md) (proposed) — the server's logs as facts on the server's own machine.
- [ADR-0009](./0009-environment-variable-registry.md) — the variable registry.
