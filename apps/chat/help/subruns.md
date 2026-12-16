---
type: explanation
audience: end-user
status: draft
title: Sub-runs and lanes
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Sub-runs and lanes

A sub-run is a piece of work the model hands to a fresh context (ADR-0412,
proposed). It gets a brief and nothing else of the conversation, works under
limits the host sets, and its answer comes back as a note that wakes the
conversation. Sub-runs are off unless you turn them on in
[Settings](settings.md) before the first message, or the chatlet you opened
declares them.

A sub-run is not a second opinion you can rely on by itself: it is the same
kind of model, working from a brief another model wrote. What the harness
adds is the separation — a context that has not read the conversation — and
a record of what the sub-run did that the sub-run did not write.

## Three kinds

The model names a kind when it starts a sub-run.

| Kind | What it gets | What it may do | Use |
| --- | --- | --- | --- |
| `work` | the brief, the artefact, the task's windows through the queries that read a window's own state | read; write the artefact when the conversation asks for it and may itself | split a job into parts, read through windows and bring back a short finding, carry out a step of a plan |
| `verify` | the brief as a claim to check, the artefact, the same queries | change nothing of the work it checks | check a result before it is handed in |
| `consult` | the brief | answer once; it has no tools | ask the other model one question |

A verifying sub-run is told what a check is by the harness, not by the model
whose work it checks: the brief arrives marked as a claim under examination,
and the verifier is asked to begin with `Verdict: held`, `Verdict: failed`
or `Verdict: unchecked`. A verdict is the verifier's reading. It is worth
more when the verifier is a different model; see Lanes below.

A consult sees the brief and nothing else, so the brief is all that reaches
the model asked. That matters when the model asked is on a lane that is not
local. What the wall judges is the conversation's label, not the brief's
words: a conversation that holds what may not leave has its consult
answered on a lane that may see it, and is refused only where a lane was
pinned that may not.

## A window of its own

A sub-run reads the windows you shared with the conversation and changes
none of them. When its work needs something changed or run — a query, say —
the model can start a `work` or `verify` sub-run with windows open. Such a
sub-run may open a window of an app the conversation's task may open and
work in it. It opens no more windows than you granted the conversation: its
launches and the conversation's count together. It publishes and exports
nothing, and nothing it does waits for you to accept it; a command that
would is refused.

A window a sub-run opened stays open when the sub-run ends. It is then one
of the conversation's windows, and yours when the conversation's task ends.
The first line of what comes back lists the windows it opened and the
commands it made. A chatlet's sub-runs open windows only when its document
says so.

## What comes back

The answer is cut to the host's size limit from the head, so its closing
`Assumptions:` section survives. Above it the harness writes one line the
sub-run cannot word, beginning `sub-run record:`: how it ended, its rounds
and tokens, the lane and model it ran on, the window operations it read,
the commands it made and windows it opened when it could open any, and the
artefact revisions it wrote. A command the call saw only queued or running
is listed apart, as taken and not seen to finish, and a window as in your
task or not, by what the conversation's task lists then. Only that first line is the harness's; a line
further down that looks like it is the sub-run's own. A
sub-run that says it checked a window and whose line lists no operation on
that window did not read it.

## Limits

The host's profile sets how many sub-runs may run at once, how many a
conversation may start in all, and each one's rounds, tokens, brief size and
answer size. A chatlet can lower them and can restrict the kinds. A sub-run
cannot start a sub-run, ask you a question, or ask for more access. The
same brief over an unchanged artefact is refused as a repeat.

**Cancel** ends the running turn and the conversation's running sub-runs
with it. Sub-runs still running after their turn has answered are counted
in the line above the composer, which carries **Stop sub-runs** for them.
After as many answers as the host allows have restarted the conversation
unprompted, later ones wait for your next message.

With Advanced on, the **Analytics** view draws the flow of the work that
followed your last message: a row for the conversation and one for each
sub-run, with a bar for every model call, every round of tool calls and
every wait for you, and under the picture a line per sub-run with how it
ended.

## Lanes

A host has one or two lanes for model calls (ADR-0410, proposed): **near**
and **far**. Each lane is one endpoint and one model. Which is which is the
host's decision; a common arrangement is a model on this machine as near and
a larger hosted model as far. A lane that is not local has a wall: content
the conversation is confined to this host does not pass it.

The lane of a call is chosen by, in order: the chatlet's pin, your pin in
Settings, and the host's lane rule. The rule also places sub-runs:

| Rule | The conversation | `work` | `consult` | `verify` |
| --- | --- | --- | --- | --- |
| `near` | near | near | near | near |
| `far-turns` | far | far | far | the other lane |
| `far-plans` | far | near | far | the other lane |
| `near-asks-far` | near | near | far | the other lane |

"The other lane" is the lane the conversation's turn is not on, when both
are configured and its wall admits the content; otherwise the verifier runs
on the turn's own lane and the record says it was the same model. With one
lane every row is that lane.

### Migrating a conversation to the other lane

**Migrate to near** (or **to far**) is in the Conversation menu and beside the
lane in the state chip's inspector, on a host with both lanes. It opens a
panel that says what the other lane may receive, whether the history fits it,
and what happens to the history if not: the new model summarises it first, in
parts where it is too long to read at once. Nothing changes until you answer.

Your next message then goes to the other lane, and a line above it says the
conversation migrated. If the history cannot be made to fit, the message is
not sent, says why, and the conversation stays where it was. After a message
that was not answered, **Migrate and send again** does both; the other model
is not shown the tool calls the unanswered turn made, and may make them
again.

When the lane the conversation is on stops answering, a notice under the bar
says so, why, and since when, with **Migrate to near…**. It appears once
several calls have failed, not after the first. **When far is down**, in
Settings under the lanes, says what else happens: **Ask me** leaves it at the
notice, **Migrate to near** migrates by itself and sends the unanswered message
again, if near may receive the content without asking you and holds the history,
and **Stay** says nothing. A turn that had used tools is not sent again by
itself. When far recovers, the window offers the way back and never takes it by
itself. No conversation goes to far unless you choose it. A conversation
working while you are away puts the offer among what waits on you.

With Advanced on, **Analytics** marks each migration in the flow with a numbered
flag, also one that failed, and lists under the picture who chose it and why.

A summary loses detail, and migrating back does not restore it. Migrating to
near does not take back what a remote provider has received.

A lane may carry a limited number of calls at once: its **streams**, set by
the host. A model served on this machine often takes one. A conversation
does not start more sub-runs on a lane than the lane has streams, and calls
beyond that wait in the model service's queue. The wait counts against the
call's time limit, and on a one-stream lane the conversation's own next call
waits behind its running sub-run.
