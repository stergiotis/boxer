---
type: reference
audience: end-user
status: draft
title: Model server
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Model server

For whoever runs the server this window's model answers from, who needs to
see whether the server kept the conversation's state or read its history
again, and whose doing that was. Knows the server and how many
conversations it keeps at once; does not know which of the chat's calls went
out under which name. **Model server**, opened from the **View** menu, shows
it for the conversation in the window. The view has not been tested with a
person of that role.

A server that keeps a conversation's state reads only what is new in each
call. One that has lost the state reads the whole history again, which on a
slow machine is the longest wait a turn has (ADR-0420). The view counts
that from the answers this window received: the conversation's own calls,
its sub-runs', the title's and each summary's.

## How to read it

The first line is the answer: the calls, their prompt tokens, and how many
of those tokens were read again. It says so when nothing can be told: before
a conversation's second call, for a lane that sends its server no name,
and for a server that reports no cached tokens.

**Read again** splits those tokens by cause. The two causes count the calls
that read 2,000 tokens or more again.

- **State lost.** The call continued the one before it and the server read
  that much of it again all the same: it had given the conversation's state
  up for another call, or could not continue it. This is the server's side
  and the lane's: fewer conversations at once, sub-runs on the other lane,
  or a server that keeps more states avoid it.
- **Request changed.** What the server had read was changed: a compaction,
  a changed list of tools, a turn that failed and was taken back, or a
  message you edited far back. A compaction does this once, by design.
- **Under 2.0k a call**, shown when there were any, is the rest whichever
  the cause: a prompt's end after an edited message, a state the server
  brought back from a checkpoint, or a server that always reads a prompt's
  last tokens.

A further line appears where the server says something of its own work:
the calls it gave a state up for, with that state's size; the calls it
brought a state back for, from where it had kept it; and how long calls
waited for a place. A title call is often the one a state is given up for:
it is a third name on a server that keeps two.

**Lanes** has one block per configured lane: its model and host; whether
calls carry the conversation's name, and in which header; how many calls it
carries at once; how many states its server keeps and whether the deployment
set the number or the server reported it; and who wants a state now — this
conversation, its running sub-runs, other conversations of this host. A
conversation counts while a call of it runs and for five minutes after its
last answer. A badge beside the lane's name says whether they fit. A name is sent only to a server that is local
or listed as trusted ([sub-runs and lanes](subruns.md)); for a lane without
names nothing is counted.

**Calls that cost** lists the newest calls that read 2,000 tokens or more
again, had a state given up for it, or waited two seconds or more
for a place: when, whose call it was, its prompt, what it read again and
why, and under it the server's own words where it gave any. *prompt in
after* is the time until the server had the prompt in; it may include a wait
behind another call, so it is not a reading speed.

**Open the calls in play** opens the conversation's rows of the host's call
record, every call with the same counts. The view itself reads only this
window's answers; the record in play holds what the host kept of every
window.

## What it does not show

A call that was never answered has no line: the server's own log has it.
The counts start when the window opened the conversation; a conversation
resumed from the record starts at none. Another window's conversations are
counted on a lane, never named.
