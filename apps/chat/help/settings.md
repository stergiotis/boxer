---
type: reference
audience: end-user
status: draft
title: Settings and ceilings
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Settings and ceilings

**Settings** holds every option of a chat window and the scale of what the
model may do (ADR-0280). It opens beside the transcript from the bar's words
("Model: may edit and run in your windows") or from **View**. The scale is
one ladder with two markers: the hollow one is the ceiling, the most the
settings here let the model ask for, which the host enforces; the filled one
is what the running task was granted, by you in the host's dialog, under that
ceiling. Under the scale both are said in sentences, and their places on a
scale of 0 to 100 are in the hover. The bar says the ceiling in words; the
state chip's inspector says what the task was granted. The chat computes
neither bound's effect: it relays the settings and draws what the host
reports.

At the top, **Show the model's reasoning as it writes** draws the reasoning
under a running model step, from the moment you tick it. Off, the step only
says it is reasoning, and the text is under the step's details once the call
ends. **Show Analytics** toggles the Analytics view in the **View** menu
(seeded by `BOXER_CHAT_ADVANCED`).

## What the model may do

- **Apps** — let the model work in app windows. A checkbox before the first
  message; a line afterwards, since it is fixed at the first send.
- **Questions**, **Artefact**, **Sub-runs**, **Keep** — fixed at the first
  message: whether the model may ask structured questions, build a shared
  artefact document, start fresh-context sub-runs, or ask the host to retain
  message text on the trail.
- **At most** — Read, View, Edit, Run, Outside: the highest effect class
  the model may ask for. Read keeps every window in *observe* mode; the
  others map to view, document, run and consequential effects.
- **Changes** — Ask first or Apply directly: whether a change waits for you
  as a proposal (*suggest* mode) or applies (*act* mode).
- **Reach** — This host, Data endpoints, Network: how far a task's
  destinations may go.
- **Pace** — At a pace I can follow, or As fast as it can: whether the host
  spaces the model's changes so each can be followed and stopped.
- **Open windows**, **Arrange the desktop** — whether a grant may let the
  model open windows and arrange them.
- **Pixels** — *Metadata only* (`none`), *Ask each time* (`ask`), *Ask once
  per image* (`ask-once`), or *This chat's captures* (`captures`): which of
  the artefact's images the model may see, and with whose consent (ADR-0287),
  and whether you can send one with a message (ADR-0385); **Only to a local
  model** keeps them to a model on this machine or one the host trusts with
  sealed data.
- **Lane** and **When far is down** (when two lanes are configured) — pin
  this conversation to `near`, `far`, or let the host's rule decide
  (ADR-0410), and choose whether an unreachable `far` lane asks before
  migrating to `near`, migrates automatically where `near` admits the
  content, or stays put (ADR-0428).

The **Harness** header, folded, holds the tuning a person rarely moves:

- **A tool per operation** — each operation of the task's windows as a
  typed tool beside `call_operation`.
- **rounds per turn** — a slider within the host's range.

Under the scale a line says why the filled marker is where it is: no task
yet, Apps off, or a running task's grant.

## What the harness reads from the environment

The window's starting seeds, profile limits, retry counts, lane rules, and
host caps are all registered via ADR-0009 and generated into
[`doc/env-vars.md`](../../../doc/env-vars.md) (look under the `boxer-chat`,
`boxer-agent`, and `boxer-llm` categories, or query `keelson('env')`).
Most `BOXER_CHAT_*` seeds can be adjusted in **Settings** before the first
message; host caps such as `BOXER_CHAT_PIXELS_MAX`,
`BOXER_CHAT_PIXELS_LOCAL_REQUIRED`, `BOXER_CHAT_IMAGE_*`,
`BOXER_AGENT_COORDINATORS`, `BOXER_LLM_RETAIN`, and
`BOXER_LLM_TRUSTED_HOSTS` are enforced by the host.

## Why the host, not the window, enforces

The ceiling is sent with every request for access, and the host's
dispatcher refuses anything above it — before you are asked, and on every
later call, launch and destination — whatever the grant says (ADR-0280).
The grant is the authority (ADR-0269 §SD6): the chat presents its handle
and the dispatcher checks, stamps and records each call. So the settings in
Settings are declarations the chat hands to the host; the chat adds no
allowlist, approval prompt or budget of its own, and a line of enforcement
in the window would be one nobody else could check.

ADR-0318 keeps the chat the one app-side holder of the model grant as a
review convention, not an enforced one. Its update of 2026-11-04 narrows
what a second holder could do unnoticed: since ADR-0357 the model service
refuses a call that does not name the journal entry written before it, so
a second harness would still journal; the approvals, ceilings and labels
remain this harness's to apply.

Two things are the chat's own to apply, and Settings say so where they
show. The artefact's policy — whether the model may write it, and whether
a write waits as a proposal — follows **At most** and **Changes**, and the
chat applies it, because the host never sees an artefact call. **Pixels**
is applied by the chat as well, within the host's cap: the host sees only
the confined label on what reaches the model. The screenshot budget's
ceilings (ADR-0284 §SD4) are environment variables; a tool that would pass
one is refused with the use and the ceiling, and changes nothing.

## Conversation and model

The **Conversation** section repeats the id and what the conversation was
started with — Keep, Apps, Questions, Artefact, Sub-runs — and reminds that
New conversation takes the settings above. The **Model** section names the
model and its endpoint, says where it runs — on this machine, off it, or
off it and trusted with sealed data — and its context size and the source
the size was learned from.
