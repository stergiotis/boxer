---
type: explanation
audience: end-user
status: draft
title: The app center
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# The app center

For whoever runs this desktop and finds it slow or busy, and needs to see
which open window is the cause and pause or close it, or who wants to know
what one app did, what it may do and what it keeps. Knows the apps by name;
does not need to know how they are built. The window has not been tested
with such a person.

It has three tabs. **Running** lists what is open and at work now. **Apps**
has a page for every app, open or not. **Used together** shows which apps go
into the same piece of work.

## Finding the window that slows everything down

All windows are drawn one after another, so one that takes long to draw makes
every window wait.

1. Open **Running**. The slowest window is at the top; a *slow frame* that is
   coloured is past the point where the desktop warns.
2. Click the row. The pane beside the list says how the window is doing, what
   it has under way and what can be done.
3. **Pause window** stops drawing it and keeps everything it holds; the same
   button resumes it. **Close window…** closes it, after asking.

A window can also keep the machine busy without being slow to draw. **Measure
CPU** watches the whole process for five seconds and fills the *CPU* column
with each window's share of one processor core. **Open CPU profile in play**
then shows where the time went, for the selected window or for all.

## Starting and stopping a service

A **service** is an app without a window. The **Services** tab under the
windows says for each whether it runs and why: it was started with the host,
someone asked for it, or an open window needs it. Click one to start, pause,
resume or stop it. Stopping asks first and names the windows that go on
without it. A service nothing needs any more is stopped by the host after a
short while.

**Tasks without a window** are the runtime's own, and what a closed window is
still finishing.

## Doing it to many at once

The filter over the lists takes patterns separated by spaces; a row is shown
when each of them is found in its app, its title or its tasks. Upper and lower
case are the same, `paused` finds the paused windows, and a pattern that is
not a valid regular expression matches literally. The **Running** menu then
pauses, resumes, closes, starts or stops everything the filter shows. This
window is never paused that way, and closes last.

## Reading an app's page

**Apps** lists the apps by name, each with its type: an ordinary *app*, a
*service* without a window, a *demo*, or one made from a committed document,
such as an *applet* or a *dashboardlet*. Point at a type to read what it means;
click a column's header to sort by it. The filter looks in the id, the name,
the summary and the type. The page begins with what the app is for and, in a line, whether it
is open, how a person and agents used it, whether it logged errors and how
much it keeps. Its tabs answer one question each:

- **Use**: who used it in the last 30 days, a person or agents, who opened its
  windows, which of its operations each of them ran, and which other apps they
  used in the same session.
- **Activity**: what it did. Its sessions, its log, what it asked the runtime
  for, and the events of this process.
- **Permissions**: what it may do. What the app declares, and what its open
  windows hold; a permission granted later is coloured.
- **Data**: what it keeps between sessions, the datasets it publishes and the
  background jobs it handed over.
- **Cost**: how long drawing it takes, its calls to a language model, and its
  tasks under way.
- **Code**: how much of its code has run, and which decisions its source names.

A list that is empty says why: there is nothing, this host does not record
it, or the runtime refused to show it. **Open in play** opens the whole table
a list is taken from.

## Seeing which apps go together

**Used together** sets the apps against each other. The number where the row of
one meets the column of another counts the sessions that used both, and its
shade follows the count. A column carries the number of its app's
row; point at a cell to read both names. On the diagonal is how many sessions
used the app at all. **A person** counts runs of the desktop, from its start to
its exit; **Agents** counts conversations. Double-click a row for the app's
page. The 20 most used apps have room; **Open in play** has every pair.

## How far to trust it

- A desktop that is left running for days is one session, so everything a person
  used on it counts as used together.
- Who opened a window is known since it is recorded. A button or a link in an
  app's window counts for that app and not for whoever pressed it, and choosing
  an app that is open already raises its window and opens none.
- A person's time in an app is the time between inputs at most half a minute
  apart. Reading without touching anything, and typing while the pointer
  rests, are not in it.
- A person's commands are those the app routes through its operations catalog.
  Apps differ in how many of their controls do, so compare the two sides within
  one app rather than two apps with each other.
- A window's use is written as it closes. One that is still open, or whose
  process was killed, is counted as not known.
- Windows a scene or a benchmark drove are counted apart as test runs. Runs from
  before the host marked its scenes count as windows not known.
- The task counts are a lower bound: work a window starts without the task
  API is not seen.
- No memory figure is given per window, since the program's memory is shared
  and cannot be split by window.
- Sessions, log and requests go back 30 days, and only as far as this
  installation kept them. The longer lists show the newest rows.
- What is asked of a language model and what it answers is not shown here.
- The windows are read every three seconds while **Running** is shown, and
  not while this window is paused.
