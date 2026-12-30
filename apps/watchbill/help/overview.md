---
type: explanation
audience: end-user
status: draft
title: The Watchbill window
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# The Watchbill window

For whoever keeps an installation running and needs to find out why a
background job did not run or did not finish, and to run it again or stop it.
Knows which apps hand over work and what the work is about; does not need to
know how the queue is stored. The window has not been tested with such a
person.

A **job** is a piece of work an app hands over to run in the background. It
outlives the window that asked for it: it is kept in the store, a **worker**
takes it, and a failed attempt is made again under the job's own rules.

## Finding out why a job did not run

1. **Show only what went wrong**, in the **List** menu, keeps the jobs that are
   failed, discarded or abandoned. The state chips over the list do the same one
   state at a time, and pointing at a chip says what the state means.
2. Click a job. The pane beside the list says in a sentence where it stands
   and what happens next, and shows its last error in full.
3. The **Trail** below lists what happened to it, one line per change of
   state. A click on a line opens what it says, an error in full.
4. **Retry job** puts a finished job back in the queue with its attempts
   counted from zero. **Cancel job** takes a queued job out of the queue, or
   asks the worker of a running one to stop; a cancelled job can be retried.

A queued job that never starts is often one that no live worker takes. The
sentence says so, and the **Workers** tab lists which kinds each worker runs.

A button that does not apply is greyed, and the reason stands beside it. Only
one retry or cancel is asked at a time.

## What is on screen

The **filters** are one chip per state, in the store's order, and the
**Kind** field. The chips narrow what is read from the store: every state
when none is on. The Kind field narrows what was read: patterns separated by
spaces, upper and lower case the same, all of which must match the kind. A
pattern that is not a valid regular expression matches literally, and a line
under the filters says so. **Clear filters** drops both.

The **list** shows each job's state, kind, subject and when and, as far as it
is wide enough, attempts made of attempts allowed, last error, queue, id and
worker run; the job pane has all of them. *When* is the time a finished job
finished or a waiting one is due, in a narrow list to the hour or the day;
pointing at it gives the exact time in UTC. A header click sorts, a third click returns to the listed order,
newest request first. Dragged column widths and the width of the list are
kept.

The **job** pane has, under the sentence and the two buttons, the last error,
when the job is due or finished, how many attempts it is allowed and how long
it waits between them, its time limit, its queue and the app that asked for
it. **Ids and priority** unfolds the rest of what the store holds. The state
chip opens the graph of the states, with the paths between them.

The tabs under it are the **Trail** of the selected job; the **Workers** that
are alive, with the kinds and queues each takes and how many jobs of a kind
it runs at once; and the **Live tasks** of this process with their progress,
where a job this process runs appears while the window is open. What another
process's worker is doing cannot be seen from here.

The **status row** at the foot counts the jobs shown of the jobs read and says
how old the reading is, then how many workers are alive. After that comes the
most severe problem while there is one, or the outcome of the last retry or
cancel. A list, trail or worker read that fails stays a problem until the next
read of it succeeds; a cancel or retry that did not reach the store stays
until dismissed. A click on the problem opens the full list, with the original
error under each.

## How the rows arrive

The window reads every two seconds while **Auto-refresh** is on, and at once
after **Refresh**, a filter change, a retry or cancel, or a
`runtime.watchbill.changed` announcement from a worker. One read lists the
newest 500 jobs under the state filter, and the status row says when that
bound was reached; then it reads the selected job's trail and the workers. A
failed list keeps the rows you had. A timeout means no worker answered: the
process's watchbill service needs a live ClickHouse. A paused window reads
nothing until it resumes.

The list comes from the worker over the bus. The trail and the workers are two
introspection tables, `keelson('watchbill_event')` and
`keelson('watchbill_worker')`, each read under a grant the manifest declares.
All jobs are in `keelson('watchbill')` for SQL, and in the `watchbill` applet
book.

## Opening it on a job

Another app opens the window with a launch config naming a job id, a kind
and a state: the job is selected, the kind text set and the state's chip
turned on, before the first read.

## For agents

The window's operations are on the **Operations** page; the states a job
moves through and what the trail records are on **Job states and the
trail**.
