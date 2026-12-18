---
type: how-to
audience: contributor
status: draft
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Authoring a chatlet or embedded chat pane

A **chatlet** turns a committed Markdown document into a dedicated launcher
entry over `apps/chat` with fixed prompt instructions, ceiling caps, lane
pins, starters, and stops
([ADR-0364](../adr/0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md)).
An **embedded chat** mounts the same chatlet preset as a pane inside another
app's window
([ADR-0368](../adr/0368-an-embedded-chat-a-chatlet-drawn-in-another-apps-window-under-the-hosts-governance.md)).

## 1. Write the chatlet Markdown document

Place a `.md` file in an embedded book registered via `chatlet.RegisterBook`.
The filename base becomes the public slug; YAML frontmatter sets the manifest
and policy caps; the body is the system prompt.

```markdown
---
title: "Query Reviewer"
summary: "Review ClickHouse queries and suggest improvements"
apps: true
questions: true
artefact: false
allow: read
changes: suggest
reach: local
lane: near
greeting: "Paste or open a query in play to review it."
starters:
  - "Inspect the active play window and explain its execution plan."
---

You review ClickHouse SQL queries for correctness and primary-key pruning.
```

Notes on frontmatter keys:

- Unknown keys are rejected by `chatlet`'s parser so typos never silently
  weaken a cap.
- `allow`, `changes`, `reach`, `launch`, `desktop`, and `rounds` set both the
  starting values and the maximums the user can select in **Settings**.
- `lane` pins the model lane (`near` or `far`); omit it to defer to the host's
  `BOXER_CHATLET_LANE_RULE`.
- `stops` declares preset stops (see `apps/chat/help/stops.md`); preset stops
  cannot be removed by the user in the Stops tab.
- Because the preset digest enters the run compatibility fingerprint, editing
  a chatlet's prompt or caps leaves earlier conversations readable as
  stranded runs rather than silently changing their rules mid-run.

## 2. Register the book and add a corpus gate test

Embed the directory with `//go:embed` and register it in `init()` with
`chatlet.RegisterBook(bookId, subFS)` (wrapped in `registration.Fail`). Add a
unit test calling `chatlet.ParseBook` to verify every document parses with
zero errors before shipping.

## 3. Embed a chatlet inside another app (optional)

1. Construct an embedded `chat.App` via `chat.NewEmbedded(preset, paneKey)`
   and mount it with the host app's `MountContextI`.
2. Render it inside a dedicated pane/tab of the host window and forward
   `Unmount` cleanly when the host window closes so background jobs and
   journal writers drain.
3. Each embedded pane keeps its own `Conversations` list scoped by `paneKey`,
   names the host app in access requests, and switches to a compact view bar
   when narrow.

## References

- [ADR-0364](../adr/0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md)
- [ADR-0368](../adr/0368-an-embedded-chat-a-chatlet-drawn-in-another-apps-window-under-the-hosts-governance.md)
- `apps/chatlet`, `apps/chat/chat_preset.go`, `apps/chat/chat_embed.go`
