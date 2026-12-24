---
type: explanation
audience: end-user
status: draft
title: The agent console
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# The agent console

For the developer of an app who wants to call its operations and see what an
agent would get, without a model. Knows what the app does and what its
operations are meant to do; does not need to know how a task or a grant works.
The console has not been tested with such a person.

It is a coordinator driven by hand (ADR-0269): it asks for a task grant over
another window and calls that window's operations through the host's
`runtime.agent` services. The chat app is the coordinator a model drives, and
what the console does goes through the same services under the same checks.

The host answers the console only when it is registered as a coordinator
(`BOXER_AGENT_COORDINATORS=agentconsole`), and a grant needs the person's
approval. On a host a scene launched (headless, under a `scene-*` component
mark), `BOXER_AGENT_TEST_GRANTS` issues grants without the person; any other
host refuses it.

## A first call

1. **Open operations demo** opens a small window made for trying this. For
   another app, choose it under **App** and press **Open a window**; for a
   window that is already open, type its key into **Window**.
2. **Request grant** asks for a task that may act on that window. You approve
   it yourself: the request waits under *Your turn* in the desktop's menu bar.
3. Pick an operation from the **Operations** list. Its name and a blank value
   for each argument it requires are filled in under **Next call**.
4. Fill in the arguments and press **Call**. What comes back is under
   **Result**.

A button that cannot be used is greyed, and the reason stands beside it.

## The window

The two rows at the top are the window and the grant. **May also reach** is a
comma-separated list of what the task may reach beyond the window, such as
`keelson:apps` or `clickhouse:localhost:8123`; it is read when the grant is
requested. `BOXER_AGENTCONSOLE_DESTINATIONS` fills it in for a new window.
**Stop the task** ends the task and its grant.

- **Operations** lists what the window's app offers to agents, with the effect
  of each: a `query` or an `external_read` reads; `view`, `document` and `run`
  change the view, change the document or run something; `consequential`
  writes outside the app, and you confirm every such call. A header sorts the
  list.
- **Next call** holds the operation, what it does, its arguments as JSON and
  what each argument is. An operation can also be typed.
- **Calls** is the log, newest first, at most 50 rows. A row selects the
  result shown.
- **Result** shows what the selected call returned. It follows the newest call
  until you select an older one.

The status row says whether there is a grant (`no grant`, `asking`,
`granted`), how many requests are out, and the last outcome. When a request
failed it shows the worst problem first; a click lists them all, each with the
host's own error.

The **Task** menu holds every command, and three that have no button: **Read
the operations again**, **Capture the window as SVG** and **Capture the window
as PNG** (ADR-0281). A capture is logged like a call; its result is the media
type and either the path or the size of the sealed picture.

## The grant

The request is for a task whose plan is "drive window N by hand", with that
window in *act* mode and the destinations listed. In the desktop host it is a
card in the attention queue (ADR-0324), and the status row reads `asking`
until it is answered or expires. Under a grant, the other window's **Window**
menu names the task. There you can lower its mode to *suggest*, where each
write waits as a proposal, or to *observe*, where a write asks to widen the
grant first.

A grant ends with its coordinator (ADR-0269 §SD6): **Stop the task** ends it,
and so does closing the console, once its calls have left.

## Outcomes

A call is logged as `sent` and then takes the phase the host gives it:

- `completed`: a query has its answer;
- `rendered`: a command was applied, and the window has drawn it;
- `proposed`: it waits for you, because the window is in *suggest* mode or the
  operation is consequential;
- `refused`: the reason is the app's own or the host's, and names the remedy
  where there is one;
- `conflict`: you were editing the same thing, or it changed since the task
  last read it. Call the query that reads it, then call again.

A phase that is not final is asked for again until it is.

**Start a turn** does what a coordinator does before each model turn: it lists
what others changed in the task's windows since the previous turn, and lifts
the pause such a change caused (ADR-0269 §SD3, §SD8). It is logged as `t1`,
`t2` and so on, with the changes as its result.

## Reading a result

JSON is laid out over several lines, and a result is shown up to its first
20,000 characters. Three lines can stand in front of a result or in its place:

- `untrusted, from <source>`: the app marked its output as possibly someone
  else's text. The operations demo's `get_state` does, since the note is text
  someone typed. A coordinator shows its model such content the same way,
  attributed and as data (ADR-0269 §SD7);
- `confined: data handle <handle> (<source>)`: the result derives from sealed
  data the caller may not read. The handle can be passed on, not opened;
- `read: <error>`: the result could not be read.

## No catalog of its own

The console declares no operations, and its test asserts so. A coordinator's
catalog is other windows' (keelson-app rule A1): what it holds — a key typed
into a field, a log of outcomes — is the person's working state at this
window, and nothing another agent should read or drive. What the console
did is in the host's records, where every coordinator's work is:
`keelson('agent_grants')` and `keelson('agent_actions')`, and the audit
trail on `boxer.facts`.
