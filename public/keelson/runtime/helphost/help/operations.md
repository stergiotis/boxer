---
type: reference
audience: agent operating the window, and the person reading what it did
status: draft
title: Operations
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Operations

The catalog an agent drives under a task grant. It decides what the person sees
and gives none of the text: `runtime.agent.help` serves the pages without a
grant, and the table `keelson('helpsections')` has their sections. Read there,
and use this window to show the person a page.

## Resources

- `selection` — the page that is open: the app, the page and the section.
- `expanded` — the books open in the contents.
- `view_mode` — `rendered`, or `source` for the markdown.
- `search` — the search. It reports editing while the person is typing in it.

## Query

### `get_view`

The open page and section, the open books, the search with the number of sections
it finds, the view mode and how many books there are.

## Commands

All of them change what the window shows and nothing else.

### `show_doc`

Opens a page, scrolled to a section when one is given, and opens its book in the
contents. `AppId` alone opens the book without a page; an empty `AppId` shows the
start page. Refused for an app without a book, a page the book does not have and a
section the page does not have; `runtime.agent.help` lists all three. While the
person has a search in the box, the contents stay replaced by its results.

### `set_expanded`

Opens or closes one book in the contents.

### `set_view_mode`

Shows pages rendered or as markdown source. It holds for the pages after this one
too, so set it back.

### `set_search`

Sets the search: regular expressions separated by spaces, all of which have to
match. An empty one brings the contents back.
