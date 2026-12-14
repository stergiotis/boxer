---
type: adr
status: proposed
date: 2026-12-09
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0416: A window's menu bar is the host's — the app's menus join it, and capture and pause are items of its Window menu

## Context

The window host drew a row of buttons above every window's body: "SVG"
(save the window as drawn) and "Pause" ([ADR-0354](./0354-pausing-a-window-the-host-stops-drawing-it-and-asks-the-app-to-stop-its-work.md)
§SD4), with the agent badge beside them. An app with menus drew its own
menu bar below that row, so its menus sat a row away from the title bar,
under two buttons the reader does not use. [ADR-0404](./0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md)
deferred where that row belongs, with keelson-ux U6 calling its buttons the
builder's instruments; switches could only hide them.

Rare commands belong in a window's menu bar (keelson-ux C1), and both
buttons are rare commands. egui's window has no slot for buttons of the
host's in its title bar.

## Decision

### SD1 — The host draws one menu bar per window

The row is gone. The host draws a menu bar at the top of every window's
body, inside the window's id scope, and the bar ends with a menu named
**Window** holding **Save as SVG…** and **Pause** (or **Resume** while the
window is paused). The name repeats the desktop bar's Window menu; it is the
one each window has in a desktop's convention, and it sits in the window.

While an agent's task works in the window, its controls
([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)
§SD5) — the mode, proposals to accept, changes to undo, detach, stop — follow
those items in the same menu, one section per task. A closed menu hides what
§SD5 wants seen, so the menu's name carries the status the badge had: the
mode, or the number of agents, then paused, proposals and confirmation due.
A window a task left to the person says so in the menu and not in its name.

### SD2 — The app's menus join it

An app with menus implements `app.MenuBarAppI`: `RenderMenus(ctx)` draws its
menu buttons and nothing else. The host calls it inside the bar, first, just
before `Frame`, under the same scope, profiler labels, operations bracket and
panic guard as `Frame`; a paused window's app menus are not drawn, as its
`Frame` is not called. A host that draws no bar of its own around `Frame` (the
single-app windowed host, the screenshot host, the browser tab, tours,
`apptest`) calls `app.RenderMenuBar`, which puts the app's menus in a bar of
their own. The notebook and the chat window are the first two; the chat
embedded as a pane draws its menus itself, having no bar of the host's to
join.

### SD3 — The switches hide items

`KEELSON_WINDOW_SVG_BUTTON` and `KEELSON_WINDOW_PAUSE_BUTTON` keep their
names and now hide the two items. A window with neither item, no menus of
its own and no task working in it or having left it draws no bar.

## Alternatives

- **The buttons in the title bar.** Not offered by egui's window; it would
  need a custom title bar for every window.
- **A Window menu in the host's row, the app's bar below it.** Two menu
  bars in one window, and the gap stays.
- **An app opts in by calling a host bar from its `Frame`.** The host
  learns that a frame too late to leave its own bar out, so the first frame
  draws two.

- **The agent badge as a menu button of its own beside Window.** Two host
  menus at the end of one bar, the second coming and going with the task.
- **The agent's items with no status in the menu's name.** A proposal could
  wait in a window with nothing on screen saying so.

## Consequences

### Positive

- A window's menus are directly under its title bar, and the host's two
  commands are where a reader looks for commands.
- A window without menus of its own has a bar thinner than the row was.

### Negative

- A scene presses Pause through the Window menu, and picks the window's
  Window button as the second of that name, after the desktop's.
- An app that draws a bar of its own and does not implement `MenuBarAppI`
  shows two bars until it moves its menus.

### Neutral

- The Window menu's name is longer while a task works in the window, so a
  scene finds it by what it contains.

## Verification plan — Tier 1

- `windowhost` tests: the app's menus are drawn before its `Frame`, and a
  `Frame` panic still unwinds through the bar.
- `windowhost` and `agent` tests: one menu button carries the tasks' status
  and items, and no bar is drawn when there is nothing to put in it.
- The `apps/agentconsole/scenes` drive the mode, an undo and a proposal from
  the Window menu.
- `public/keelson/runtime/windowhost/scenes/pause.scene.md` pauses through
  the Window menu and resumes from the paused state; the notebook scenes
  pass with the menus in the host's bar.
- Every app's `TestConforms` draws its menus through `app.RenderMenuBar`.

## Status

Proposed — awaiting review by the code owner.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0354](./0354-pausing-a-window-the-host-stops-drawing-it-and-asks-the-app-to-stop-its-work.md) — pausing a window; SD1 moves its §SD4 Pause from the row to the Window menu.
- [ADR-0404](./0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md) — its deferred "where the host's capture row belongs", which this takes up.
- [keelson-ux skill](../skills/keelson-ux/SKILL.md) — U6 and C1.
