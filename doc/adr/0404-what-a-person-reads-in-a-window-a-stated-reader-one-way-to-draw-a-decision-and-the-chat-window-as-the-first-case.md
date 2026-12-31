---
type: adr
status: accepted
date: 2026-11-22
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-17
---

# ADR-0404: What a person reads in a window — a stated reader, one way to draw a decision, and the chat window as the first case

## Context

A reading of scene captures on 2026-11-22, each judged cold against one
rubric, separated the app windows along a line no rule names. The windows
that read well are organised around a job with a first step and use the
words of the person doing it. The windows that read badly are organised
around their mechanism and use the builder's words. No app states who it
is for, so the builder is the reader by default. The captures were
scripted, not recordings of people at work, and nothing below has been
tested with a person of the role it names.

Three findings from that reading are properties of the toolkit and the
host, not of one app:

- **A decision asked of the person is drawn by hand wherever it occurs.**
  The chat window draws a proposed change, an export and a screenshot
  consent each with its own code; the host draws its queue cards and the
  agent's request with theirs. They disagree on what matters most. The
  host wraps its sentences and fills the affirmative button. The chat sets
  the sentences that state the consequence in its smallest, weakest type,
  does not wrap them, and fills nothing. In one capture the sentence
  saying what an export contains and what confirming endorses is cut at
  the pane's edge.
- **A segmented choice cannot be told from a row of commands.**
  `selector.StyleSegmented` draws each option as a separate framed button.
- **No layout invariant sees text cut by an edge.** `clipped` finds text
  the host elided with "…", and `outside` checks interactive nodes only
  ([ADR-0363](./0363-porting-from-an-end-user-egui-application.md),
  proposed, M1).

The chat window is the case these are tried on. It serves three readers
at once: the person conversing, the person supervising a model that works
in their windows, and the builder of the harness. At its default size the
bar above the transcript runs to five rows, and the messages take
between a tenth and a sixth of the window (estimated from captures, not
measured).
[ADR-0379](./0379-the-chat-window-one-place-for-a-decision-ids-unique-per-conversation-and-what-the-person-reads.md)
§SD5 kept the full bar as the default and the dock's split unchanged, by
the person's choice on 2026-11-17; the same person reopened both on
2026-11-22.

## Decision

### SD1 — An app states its reader and its job ✓

The first paragraph of an app's help overview is its brief: the role it is
for, the job, what triggers it, what the reader knows and does not.
`Manifest.Summary` is the brief's short form. The [keelson-ux
skill](../skills/keelson-ux/SKILL.md) holds the rules that follow from a
brief. The chat is the first app written to it. Nothing checks the brief
mechanically (Deferred).

### SD2 — One reader by default; the others are one step away, not a mode ✓

A window is drawn for its primary reader. What a second reader needs sits
behind one step: a fold, a tethered inspector, a menu, the playground. A
setting that swaps the whole window between a plain and a full rendering
is two windows to maintain and test, and leaves the choice of reader to
the person least able to make it, the one who has just arrived.

### SD3 — A decision is drawn by one widget, in the window and on the card ✓

`widgets/decision` draws a question the person is asked to settle with a
button: what is asked, the thing it is asked about, what follows from each
answer, any note that the question has gone stale or cannot be granted, and
the options. The sentences that state what follows are body text and always
wrap. What the person has to read or fill in before answering (a form, the
question's own text, a call's arguments) comes before the options; detail that
supports the answer (a diff, a preview, the asker's stated reason) comes after
them, so the options do not move below a long body. An app's in-window form
and the host's card for the same question
([ADR-0324](./0324-the-persons-decisions-wait-in-a-host-queue-not-in-modals.md),
ADR-0379 §SD1) are the same drawing.

The host's cards, the agent's requests (including `suggest`-mode proposals
routed through the attention queue), the chat and the notebook draw theirs
with it. Some apps still draw a confirmation of their own by hand, the
app-state manager's *Forget* among them; each moves when its window is next
worked on.

The widget draws. Who may ask, what an answer authorises and where it is
recorded stay with the host and the grant
([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)).

### SD4 — The affirmative leads, and looks the same in every question ✓

- The affirmative is the primary, where the person started the act and
  is asked whether to go through with it, and where a model, an agent or
  the harness asks the person for something it may not do on its own.
- **One answer, one look.** The button is chosen from the option alone.
  A note beside the options, whatever its tone, does not change it: a
  caution is said in the note's words and tone, and an answer that
  cannot be given is disabled with its reason.
- An affirmative that destroys is `Danger` in every case.

The option that declines is never drawn weaker than a plain button. The
widget assigns the kinds from each option's role; a caller does not
choose them.

### SD5 — A segmented choice reads as one control ✓

`selector.StyleSegmented` draws its options under one outline, a
hairline apart, the selected option filled and ringed in the accent; an
option under the pointer takes a neutral fill and no ring, and no option
changes size when it is hovered or selected. The
outline's rounding is the active theme's rounding for a button plus the
inset. At rest it is not mistakable for a row of command buttons.

### SD6 — A layout invariant for cut text ✓

A scene capture gains a fifth invariant, `cut`: a text node that reaches
past the right edge of the window it is in. It starts advisory, as
`overlap` is, and becomes blocking once the maintained scenes carry no
finding. The tree does not hold a pane's edge inside a window, so text
cut by an inner pane is still not seen.

### SD7 — The chat window ✓

The primary reader is someone who asks a model to work on their data and
in their windows, and stays in charge of what it may do. They know their
data. They have not read the harness.

- **One bar row**, which wraps where the window is narrow: the title, the
  state chip, the ceiling on what the model may do in words, the marks
  that the conversation read untrusted or holds confined content, which
  are the conversation's and outlast a task, New conversation and, while
  a task runs, stopping it. The words open the settings. What is used
  rarely is in the window's menu bar (SD8), not in a button of the bar's
  own. The title is the row's one strong text and stopping the task its
  one framed button; New conversation is drawn as a toolbar command,
  without a frame, at the end of the row. At most one notice follows.
- **Facts behind the chip.** The conversation's id, the endpoint, the
  context used, what the first message fixed, its label, and the task's
  id with what it was granted are in the state chip's inspector. The
  label is stated as the tier with who it lets read the conversation,
  the read that raised it, whether untrusted content was read, and the
  providers the content was sent to (ADR-0311): the two marks say that
  something happened, the inspector says what.
  The chip names the state in the reader's word; the operations keep the
  machine's.
- **The side pane appears when it has something to show**: the
  artefact's first content, a decision that lives there, or a view the
  person opened from the menu or from the words. It opens once for each
  such occasion and stays closed when the person closes it. Before that
  the transcript has the window. Analytics and Stops are the builder's
  and are reached from the menu.
- **The dock stays.** The transcript, the composer and the side views
  are tabs of one dock, so a view can be dragged beside another and the
  window keeps its layout. A side view is declared only while it is
  open, and closes from its tab or from the View menu; SD8 has what the
  dock needs for the column to come back where it was declared. The
  transcript and the composer, each alone in its leaf, draw no strip.
- **One rendering.** The guided view that a chatlet already uses is the
  plain chat's only view, in a window and embedded in a pane. The Simple
  view setting and the bar's Details fold are retired; the inspector
  takes the fold's place.
- **One way to switch views.** The artefact's own views (**Read**,
  **Source**, **Revisions**, and **Attachments**, which combines Images
  and Texts) are tabs of a dock as the window's are, not a second control
  inside the pane; **Lint** is a collapsible drawer toggled from the
  artefact header above the dock.
- **Decisions** are drawn by SD3 and weighted by SD4. A proposed change
  says what accepting and rejecting each do. A question about the
  artefact heads the artefact's own tab and brings that tab forward
  once, so the tab strip is not pushed out of the pane by it.
- **The artefact keeps its name.** The view, the setting and every
  sentence about it say *Artefact*, the word the tools, the journal and
  the help already use. Relabelling it *Document* for the person was
  rejected: it gave one thing two names, and a document is also what
  mdedit opens and what a chatlet is made from.
- **Steps in the reader's words.** A step in the transcript reads as what
  was done; the tool's name and the call's telemetry are in a hover or
  under the step's details.

What the model may do, what is asked before it acts and what is recorded
do not change; neither does the operations catalog. This replaces the
last paragraph of ADR-0379 §SD5, and the Simple view setting of
[ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md)'s
fourth milestone.

### SD8 — The toolkit's mechanism first, and extended where it falls short ✓

Routing around the toolkit — replacing the dock with custom panels or
putting rare commands into a lone menu button — produces competing pane
and menu mechanisms in one window. Instead, windows use the toolkit's
mechanisms and extend them where a capability is missing:

- A window's rare commands are in its menu bar, which the host draws and the
  app's menus join
  ([ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md),
  proposed).
- Panes are tabs of a dock (`c.DockArea`). Switching between views is
  the dock's tab strip, at every level.
- Where the mechanism lacks one capability, the capability is added to
  the mechanism. The dock gains it here: a tab that appears is placed in
  the leaf it was declared in, and that leaf's split is made again when
  it is gone.
- A control composed from primitives follows the theme it is drawn in.
  The segmented bar's outline takes the theme's rounding for a button,
  and its segments do not touch when one is hovered.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `widgets/decision` | added | its demo, the conformance sweep, the packageprops table |
| `selector.StyleSegmented` | reshaped (look only) | captures and SVG goldens of every bar that uses it |
| `scene/layoutcheck` invariants | `cut` added | the imzero2-drive skill's table, scenes' `allow` lists |
| the host's attention cards and the agent's request | redrawn through `decision` | scenes that match those buttons by role and name are unaffected; captures change |
| the chat window's bar, panes and settings | reshaped; the Simple view's persisted key no longer declared | the chat's scenes, its help book, chatlet captures |
| the dock's reconciliation of declared tabs | a tab that appears goes to its declared leaf, not the first; a tab no longer declared is removed leaf by leaf | every dock that declares a tab only some of the time (tally's results, mappingplanview's outputs); the browser host digest |
| `ButtonFluid` | `Extend` (the label stays on one line), `HoverText` (a tooltip without a wrapping scope), `ReserveFrame` (the frame's room kept while no frame is drawn) and `Fill` added | the IDL, the generated bindings, the browser host digest |
| `DockAreaFluid` | `Closable` and `CloseRequested` (the tab's own close button, reported to the app, which stops declaring the tab) and `HideTabBarWhenAlone` added | the IDL, the generated bindings, the browser host digest; a dock that hides a strip loses the tabs' context menus |
| `styletokens.RoundingButton` | added | the selector's outline; a test that reads the light theme's value from the host |
| `fsmview.Options` | `Details`, `ChipLabel`, `ChipTooltip` and `Inline` (the chip in the caller's row, on its centre line) added; an auto-anchored popup opens beside its toggle, not over it | every app that mounts a phase chip gets the popup's new position |

## Alternatives

- **A guideline for hand-drawn decisions, no widget.** Not taken: five
  renderers already disagree on wrapping, type strength and emphasis, and
  a consent sentence was cut in one of them.
- **No primary on any request.** Rejected: a dialog of equal buttons has
  no focal point, and most requests are the expected next step of
  something the person asked for.
- **No primary on a request that carries a warning.** Rejected (SD4): a
  conversation reads untrusted content as soon as it lists windows, so
  most approvals carry the warning and flipping button emphasis reads as
  inconsistent styling rather than caution.
- **The decline as primary on a request.** Not taken: it makes each
  routine approval a search without making it more considered.
- **Keeping the Simple view as an option.** Not taken: SD2.
- **Finding cut text from pixels.** Not taken: the tree already holds
  each node's bounds; reading glyphs back from a raster is a second
  source of truth for what the host drew.

## Consequences

### Positive

- A consent's consequence is read at body strength and cannot be cut by
  a missing wrap.
- The transcript, which the chat window exists for, has the window until
  something else earns room.
- The chat keeps one bar rendering.

### Negative

- Every host card changes its look for every app at once: the options
  run left to right with the affirmative first, and an asker's stated
  reason and plan now sit below them.
- The chat embedded in another app's pane keeps a row of view names of
  its own, a second way to switch views that SD8 otherwise rules out:
  the dock's tab strip scrolls where it overflows and cannot wrap, and
  five names do not fit a narrow pane's width. Its two menus sit at the
  end of that row and read as command buttons there.
- A scene that finds a closable tab by a part of its title also finds
  the tab's close button, whose name holds the title.
- In the light theme a hovered segment keeps a faint ring from the ghost
  kind, and its fill reaches the bar's outline; the button has no stroke
  to override.
- A leaf dragged shorter than the artefact's header and tab strip shows
  none of a question waiting in it.
- The builder loses the conversation's id, endpoint and token count at a
  glance; they are one click away.
- The chat's scenes that reach a tab or the Details fold by name have to
  be rewritten, and their captures retaken.
- A person who set the Simple view finds the setting gone; the default
  they get is closer to it than to the full bar.
- A check box's state is not in the accessibility tree, so the menu's
  Watch and Urgent change their label with their state to stay
  assertable in a scene, which the keelson-ux skill otherwise advises
  against.
- A scene has to press a menu's item with the pointer; an accessibility
  click leaves the menu open.

### Neutral

- The emphasis rule is enforced only for the widget's own callers; a
  decision drawn by hand elsewhere can still differ.
- A conversation that has read untrusted content is common once a model works
  in windows, so the note that says so stands beside many approvals, and the
  button does not change with it (SD4).

## Deferred

- **A checked place for the brief**, on the manifest or in the help
  corpus test, and a launcher that shows it. Trigger: a second app
  written against SD1.
- **A searchable list of a window's commands** drawn from its operations
  catalog. Trigger: an app whose menu grows past what one menu holds.
- **Real roles in the accessibility tree** for tabs, rows and chips.
  Trigger: a check that has to count commands.
- **What the desktop says while a focused chat window holds a question.**
  For items already in `attention.Queue` (grant requests, confirmations,
  `suggest`-mode proposals), `attentionchrome` now labels items belonging
  to the focused window with `(in active window)`. By ADR-0379 §SD1,
  however, chat-originated questions (`ask_user`, exit approvals,
  artefact proposals, pixel asks) are posted to the queue only on focus
  loss, so while the chat window holds focus the menu bar can still read
  "nothing waits on you" beside a chip reading "your turn". Left to a
  broader attention review alongside
  [ADR-0381](./0381-what-one-approval-covers-endpoints-host-tables-launch-counts-and-standing-permissions.md)
  (proposed).
- **One vocabulary for what a model may do.** The ladder's levels, the
  window modes and the settings' options overlap. It touches the grant
  model and is its own decision.

## Verification plan — Tier 1

The chat window is read cold before and after (first-open, mid-turn, and
decision-open captures judged on who it is for, what it does, and what to
do first), checked against the layout invariants including `cut`, and
driven through scenes reaching controls by name.

**Indicative cold reads (2026-11-22; one fresh reader per side over
non-identical scenes, not a trial):**

| Capture | Before | After (initial rebuild) | After (dock & closeable tabs) |
| --- | --- | --- | --- |
| first open, confidence of 10 | 5 | 7 | 7 |
| a proposed change waiting | 6; what Accept does was guessed | 8; both answers quoted from the window | 7 |
| the export question | 4; three sentences cut at the pane's edge | 7; no sentence cut | 6; export label sentence least understood |

On the first-open capture the transcript's share of the window grew from
roughly a quarter to roughly seven tenths (estimated from tree-sidecar
anchors), with zero layout-invariant findings at default size and at
~620×500. The segmented bar's positions on hover were verified unchanged
in both themes via tree sidecars.

**Remaining open copy questions** noted by the cold reader: "Chat with
scripted", *Endorse* beside an export that also endorses, "what it sent",
and the focused-chat menu-bar mismatch (Deferred). **Gaps:** light-theme
full matrix, density matrix, and testing with a real target-role user.

## Status

Accepted 2026-12-17. SD1–SD8 are built and verified in `apps/chat`,
`widgets/decision`, `attentionchrome`, and `scene/layoutcheck` (`SD6`'s
`cut` invariant remains advisory). The deferred capture-row item was
taken up by
[ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md)
(proposed, 2026-12-09).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## Updates

### 2026-12-24 — A dock pane has one whole frame

§SD8 makes the dock the one pane mechanism, and its panes showed their rounded border cut: `egui_dock` draws the top edge outside the clip rectangle so that the tab strip's line can stand in for it, which leaves two half arcs under a strip and no top edge where the strip is hidden. Beside a split stood three lines, two borders and the divider. The client now draws the border of each pane itself after the dock's layout, whole on four sides and open under the active tab, and the divider is a gap that shows a line under the pointer and while dragged. Rejected: a fork of the crate, since its public leaf rectangles are enough. The code is [`interpreter/dock_frame.rs`](../../rust/imzero2/src/imzero2/interpreter/dock_frame.rs).

### 2026-12-26 — Text is held to its pane, and shared widgets carry the rules

§SD6's `cut` compared a text with the window and the viewport only, so a sentence cut at the edge of a dock pane passed. It now compares with the nearest pane or window, still advisory. `clipped` no longer reports a text that the app itself shortened after a space.

Four rules that apps had each solved for themselves moved into the widgets: a phase chip has an icon from its tone; a badge with an icon is read as its word; a scope for a tooltip or a disabled state moves to the next line of a wrapping row as one; a table can leave out columns, and share the rest, by the width of its pane. Text an app shortens on purpose is still excused in the scene, not in the checker.

### 2026-12-26 — A row of a navigation list is a widget

The list of places in a side pane had no widget, so §SD8's rule had nothing to point at, and each app composed the row from a small ghost button. Composed that way the highlight was as wide as the label and reached past the row when hovered, the tooltip opened over the rows below, on the dark theme the hover had the colour of the pane, and a hovered small button grew and pushed the list down. The last was a fault of the button and is fixed there: a small button has one size in every state, and a selected one is drawn inside its rectangle. The rest is [`widgets/listrow`](../../public/thestack/imzero2/egui2/widgets/listrow), drawn by its own node in the client, since only the client knows whether a text was cut and where a tooltip has room.

The row shows a mark and reports a click; it does not hold a choice. Rejected: extending `selector`, which assigns one value of several, while several views can be open or none. A second line under the label is left out until a list needs it inside the click area. That ghost buttons hover in the pane's own colour on the dark theme is not changed here.

### 2026-12-31 — A dropdown is a widget

A choice of one among many had only the raw `c.ComboBox`, and each caller drew the options itself. They marked the current one in several ways, and the most frequent one, a selected button without its frame, paints no mark at all. [`selector.Dropdown`](../../public/thestack/imzero2/egui2/widgets/selector/dropdown.go) is the same binding as the segmented bar of §SD5 in one line: the current option has a fill, an option's id follows its value, and a greyed box or option gives its reason in the hover. The closed box can carry a name for the accessibility tree, where before it had only its value.

Three combo boxes stay as they are: two are lists of commands, and the notebook's chart form has one that takes several columns.

### 2026-12-31 — A list row has a second line and a caret

The entry of 2026-12-26 left the second line out until a list needed it inside the click area. The help center's search hits did, and drew it as a label under the row that took no click; the chat's list of texts did the same. `Below` puts it in the row, where it is cut and named with the row's other texts. The rows of a list all have one or none has, since a list with rows of two heights is harder to scan.

`Open` draws a caret on a row whose detail opens under it in the list. The playground's history had composed one from an icon, and the revisions of the chat and of the notebook opened in the same way without a sign of it. It is apart from the mark: a row that shows its thing in another pane is marked and has no caret.

## References

- [ADR-0379](./0379-the-chat-window-one-place-for-a-decision-ids-unique-per-conversation-and-what-the-person-reads.md) — the chat window's earlier pass; SD7 replaces the last paragraph of its §SD5.
- [ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md) — chatlets and the guided view; SD7 retires the Simple view setting of its fourth milestone.
- [ADR-0324](./0324-the-persons-decisions-wait-in-a-host-queue-not-in-modals.md) — the host's queue, whose cards SD3 redraws.
- [ADR-0273](./0273-imzero2-ids-button-kinds.md) — the button kinds SD4 assigns.
- [ADR-0267](./0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md) — the contract `widgets/decision` follows.
- [ADR-0363](./0363-porting-from-an-end-user-egui-application.md) (proposed) — the layout invariants SD6 adds to.
- [ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md) (proposed) — window menu bar, taking up the capture-row deferral.
- [ADR-0029](./0029-imzero2-design-system-and-policy-as-code.md) — the design system whose second tier asked the hierarchy question this ADR answers for decisions.
