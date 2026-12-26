---
type: adr
status: accepted
date: 2026-12-09
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0416: A window's menu bar is the host's — the app's menus join it, and capture and pause are items of its Window menu

## Context

The window host drew a button row above every window's body containing "SVG"
(save the window as drawn), "Pause"
([ADR-0354](./0354-pausing-a-window-the-host-stops-drawing-it-and-asks-the-app-to-stop-its-work.md)
§SD4), and the agent badge beside them. An app with menus drew its own menu bar
below that row, placing its menus a row below the title bar under two buttons
most readers rarely use.
[ADR-0404](./0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md)
deferred where that row belongs, and keelson-ux U6 calls those buttons builder
instruments; environment switches could only hide them.

Rare commands belong in a window's menu bar (keelson-ux C1), and both buttons
are rare commands. egui's window provides no title-bar slot for host buttons.

## Decision

### SD1 — The host draws one menu bar per window ✓

The button row is removed. The host draws a menu bar at the top of every
window's body inside the window's id scope. The bar ends with a **Window** menu
holding **Save as SVG…** and **Pause** (or **Resume** while paused). The label
matches the desktop bar's Window menu, scoped to that individual window.

While an agent task operates in the window, its controls
([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)
§SD5) follow those items in the same menu, one section per task (mode, pending
proposals, undoable changes, detach, and stop). Because a closed menu hides
status that §SD5 requires to remain visible, the menu's label displays what the
badge previously showed: the mode or agent count, plus paused, proposal, and
confirmation indicators. When a task hands a window back to the person, that
note appears inside the menu while keeping the button label unchanged.

### SD2 — The app's menus join it ✓

An app with menus implements `app.MenuBarAppI`, whose `RenderMenus(ctx)` draws
only its menu buttons. The host calls `RenderMenus` first inside the bar, right
before `Frame`, under the same id scope, profiler labels, operations bracket,
and panic guard. A paused window skips `RenderMenus` just as it skips `Frame`.

Hosts that draw no menu bar of their own around `Frame` (the single-app
windowed host, screenshot host, browser tab, tours, and `apptest`) call
`app.RenderMenuBar`, which places the app's menus in a standalone bar.

The notebook and chat windows were the first two adopters; other host apps and
runtime windows with menus join the bar through the same interface. A chat
embedded as a pane draws its menus itself because it has no host bar to join.

### SD3 — The switches hide items ✓

`KEELSON_WINDOW_SVG_BUTTON` and `KEELSON_WINDOW_PAUSE_BUTTON` keep their names
and hide the two menu items. A window with neither item enabled, no menus of
its own, and no active or recently detached agent task draws no menu bar.

## Alternatives

- **Place the buttons in the title bar.** egui's window has no slot for them,
  which would require a custom title bar for every window. Rejected.
- **Put a Window menu in the host's row above the app's menu bar.** Leaves two
  menu bars in one window and keeps the vertical gap. Rejected.
- **Have apps opt in by calling a host bar from `Frame`.** The host learns that
  one frame too late to suppress its own bar, so the first frame draws two bars.
  Rejected.
- **Make the agent badge a separate menu button beside Window.** Adds a second
  host menu at the end of the bar that appears and disappears with tasks.
  Rejected.
- **Place agent items in Window without status in the menu label.** A pending
  proposal could wait in a window with no visible indicator on screen.
  Rejected.

## Consequences

### Positive

- Every window's menus appear directly beneath its title bar, and the host's
  rare commands live in a standard menu location.
- A window without menus of its own gets a bar thinner than the former button
  row.

### Negative

- Headless scenes reach Pause through the window's Window menu, selecting the
  second "Window" button after the desktop bar's.
- An app drawing its own bar without implementing `MenuBarAppI` displays two
  bars until it moves its menus.

### Neutral

- The Window menu label widens while an agent task is attached, so scenes match
  it by its contents.

## Verification plan — Tier 1

- `windowhost` tests: app menus draw before `Frame`, and a `Frame` panic still
  unwinds cleanly through the bar.
- `windowhost` and `agent` tests: one menu button displays task status and
  items, and no bar draws when nothing populates it.
- [`apps/agentconsole/scenes`](../../apps/agentconsole/scenes) drive agent
  mode, undo, and proposals from the Window menu.
- [`public/keelson/runtime/windowhost/scenes/pause.scene.md`](../../public/keelson/runtime/windowhost/scenes/pause.scene.md)
  pauses through the Window menu and resumes from the paused state; notebook
  scenes pass with menus in the host bar.
- Every app's `TestConforms` exercises menus via `app.RenderMenuBar`.

## Status

Accepted 2026-12-26. Sub-decisions `SD1`–`SD3` are
implemented in
[`public/keelson/runtime/windowhost`](../../public/keelson/runtime/windowhost),
`app.MenuBarAppI`, `app.RenderMenuBar`, and across host apps and runtime
windows with menus.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0354](./0354-pausing-a-window-the-host-stops-drawing-it-and-asks-the-app-to-stop-its-work.md): pausing a window; SD1 moves its §SD4 Pause control from the button row into the Window menu.
- [ADR-0404](./0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md): resolves its deferred question on where the host's capture row belongs.
- [keelson-ux skill](../skills/keelson-ux/SKILL.md): rules U6 and C1.
