---
type: adr
status: proposed
date: 2026-12-18
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0430: A question another app hands to the chat

## Context

An app that shows records a person needs explained — failed jobs, alerts,
a query's errors — has no way to put them in front of the chat's model
other than the person copying them by hand. Apps on
([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md))
lets the model read another window's operations, but the person has to
grant access and phrase the question, and the model reads whatever the
operation returns rather than what the person was looking at.

Other apps already take a hand-over: mdedit, the notebook and the notebook
creator each declare a launch kind
([ADR-0135](./0135-app-launch-requests.md)), and a caller opens a window of
them with a leeway-declared configuration. The chat declares none; its only
starting state comes from seed variables
([ADR-0009](./0009-environment-variable-registry.md)), which are for scenes
and demos.

What constrains the answer:

- **Records can be sensitive.** Host names, paths and error text may not be
  meant for every lane
  ([ADR-0410](./0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md)). The app that holds the
  records knows that better than the chat does.
- **Nothing leaves without the person.** A model call is the person's act
  in the plain chat; a hand-over must not make it someone else's.
- **A launch configuration is bounded** (64 KiB when this was written), so
  the caller has to cut what it hands over.

## Decision

The chat declares the launch kind `chatLaunch`
([`apps/chat/launchcfg`](../../apps/chat/launchcfg/launchcfg.go)). A
configuration carries a draft, optionally a markdown text and the name it is
shown under, and optionally a lane.

### SD1 — The draft waits in the composer

The window opens with the draft in the composer and sends nothing. The
person reads it, may change it, and presses **Send**, or closes the window.

### SD2 — The text joins the artefact's texts

A text is added to the artefact's texts
([ADR-0422](./0422-texts-beside-the-chat-artefact.md)) as a text the person
added, and the Artefact is turned on. The window appends one sentence to
the draft naming the text as the model sees it (`text-<n>.md`) and as the
caller named it, so the question and the text stay together without the
caller knowing the chat's naming.

### SD3 — The caller may pin the lane

A lane, `near` or `far`, binds every model call of the window, sub-runs
included, as a chatlet's pin does: it ranks below a chatlet's pin and above
the person's. Settings shows it as set by the app that opened the window,
and the window's conversations do not migrate
([ADR-0428](./0428-migrating-a-conversation-between-lanes.md)). Calls it
decides are recorded with route-by `pin:launch`.

### SD4 — Only the plain chat takes it

`BaseManifest` clears the launch kind, so a chatlet does not inherit it: a
chatlet's author decides what it starts with, and one kind naming several
apps would make an open by kind ambiguous.

### SD5 — A defective configuration fails the mount

A configuration that does not decode, names another lane, or carries a text
the artefact refuses fails the mount, as for mdedit: the host checked the
kind at the boundary, so such bytes are a defect, and a plain window in
their place would hide it.

## Consequences

- An app hands over a question with `windowopen.RequestOpen` and the
  open-capability; it does not import the chat.
- The vocabulary gains the `chatLaunch*` memberships (ordinals 288–291).
- The caller is responsible for what it hands over: cutting it to the bound
  and masking what no lane should see. The chat does not inspect the text.
- A pinned lane that the host does not configure leaves the window unable
  to send; Settings says so, as for a chatlet.

## Alternatives considered

- **Apps on, with the model reading the caller's operations.** No new
  contract, but the person grants access and writes the question, and the
  caller cannot restrict the lane.
- **A draft only, with the records in it.** Simpler, but a long composer is
  hard to read and edit, and the records would be the person's message
  rather than a text the model reads on demand.
- **Sending at once.** Saves a click, but makes a model call the caller's
  act, against the plain chat's rule that the person sends.
