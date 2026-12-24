---
type: explanation
audience: operator
status: draft
title: Inspecting capabilities
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Inspecting capabilities

For someone who runs this desktop and wants to know what the apps on it may
do: which of them can read files, call a language model or keep state, for
what reason, and whether the service behind it runs in this session.

A capability is something an app cannot do by itself and has to ask the
runtime for. An app declares what it may ask for, with a reason, and the
runtime refuses everything else.

## Finding a capability

The list at the left groups the capabilities by what they are for. Each line
has the number of apps that can ask for it; *every app* stands beside the ones
that need no asking. A warning sign marks a capability that does not run in
this session, or that keeps its data in memory only.

The items of the desktop's *System* menu open this window on their
capability.

## Reading the page

The page of the selected capability starts with its name, how it stands and
what it is for. When something is wrong, the line below says what follows from
it. Four tabs hold the rest:

- **Used by** — the apps that can ask for it, with the reason each one gives.
  Point at a reason to read it as declared, with the subject it is for. Select
  an app to see that subject above the table, and press *Show in app center*
  for everything else about that app.
  Above the table stands how often the capability was asked for in this
  session, with the last minute as bars.
- **How it works** — the subjects it answers on, the packages that implement
  it, and a description for someone who writes an app with it.
- **Storage** — the table it keeps, when it has one, with its columns and
  sections. It is the schema the code declares: no server is asked, so it reads
  the same when the data is kept in memory. The `?` of the navigator explains
  the glyphs.
- **Wiring** — a diagram of every capability with the implementations that
  ship, and which of them runs. A click on a card selects that capability.

## What the counts say

The table lists what apps *may* ask for. It does not say that they did. The
requests above it are counted in this program since it started, and only the
ones an app waited on: a message sent without waiting for a reply is not
counted, so a busy capability can show few. The records themselves are the
table `keelson('app_audit')`, and the declared subjects are
`keelson('client_caps')`.

Nothing can be changed here. Which implementation runs is settled when the
program starts.
