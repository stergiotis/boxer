---
name: imzero2-drive
description: "Use when operating or verifying a running imzero2 app from a shell — read its accessibility tree, click, type, wait and capture through `imzero2 drive` against a headless host. Covers the tree line format, the step vocabulary, anchoring rules and the pitfalls that make a step miss."
type: how-to
audience: agent or engineer driving a headless imzero2 host from a shell
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Driving an imzero2 app with `imzero2 drive`

`imzero2 drive` connects to a headless host's carrier, reads the accessibility
tree and sends input ([ADR-0154](../../adr/0154-headless-carrier-tree-and-driver.md)).
It is a command, not a session: each invocation connects, runs its steps, prints
what it was asked to print and exits. Put several steps in one invocation
rather than one step in several.

It does not reach the desktop host — that seam is
[egui-mcp](../../howto/egui-mcp.md). Getting a headless host running, with its
ports and its dump directory, is
[launch-apps-non-interactively](../../howto/launch-apps-non-interactively.md);
this page starts once the carrier answers. Below, `drive` stands for
`<host binary> --logLevel=warn imzero2 drive --url ws://127.0.0.1:<port>/`.

## The loop

Look, act and look again in one connection:

```sh
drive --dumpTree --treeText rows                 # what is there
drive --step '{"do":"click","name":"Run","role":"button"}' \
      --step '{"do":"wait","name":"Run","role":"button"}' \
      --dumpTree --treeText rows                 # act, then what it left
```

`--step` repeats and runs in order, after the steps of `--trace <file>` if both
are given. `--dumpTree` prints after the last step has settled. The tree goes to
stdout and the log to stderr, so `2>/dev/null` leaves only the answer.
`--dryRun` resolves every anchor and sends nothing — the cheap check that a
trace still matches the app.

## Reading the tree

```
# tree pass=1714 nodes=3
window "SQL Playground" #6652989512278090663 @566,366
  button "Run" #1892535899870274819 @54,114 [disabled]
  label ="5 rows · 12ms" #10343111975910720320 @237,694
```

Role, then the name in quotes, then the value after `=`, then `#id`, then `@`
the bounds centre in logical points, then flags (`disabled`, `hidden`,
`focused`, `selected`, `live`). `live` is a live region: text a screen reader
speaks when it changes, which is how an app announces a result (`c.Announce`,
ADR-0363 (proposed) §M2) — `wait` on its `value` to wait for what a person
would hear. Everything is spelled the way a step takes it: the
quoted text is a JSON string, the id is what `"id"` reads. Indentation is
nesting among the printed nodes.

Filters, all optional: `--treeText` (name or value contains, case ignored),
`--treeRole`, `--treeUnder <id>` (that node and below), `--treeLimit`,
`--treeHidden`. Unnamed containers and `text_run` duplicates of a label are left
out; an empty text input is not, and neither is a list's row
(`list_box_option`), whose text is in its children — reach rows by role and
`nth`. Its hint text reaches the tree only as a
placeholder, so it has a name only when the app sets `AccessibleName`. The header says `nodes=200 of 640` when the limit cut the list — narrow
the filter rather than reading a partial scene as the whole one.

A script that parses the dump wants `--treeFormat jsonl` instead: one JSON
object per node (`id`, `role`, `name`, `value`, `cx`, `cy`, `x`, `y`, `w`, `h`,
`flags`, `depth`), nothing clipped or rounded, no header, and no limit unless
one is given. The lines format is for reading and may change shape; the JSONL
fields are the ones to build on.

## Steps

One JSON object per step. The anchor fields are `id`, `name`, `contains` (name
substring), `value`, `valueContains`, `role`, `nth`.

| `do` | Reads | Does |
| --- | --- | --- |
| `click` | anchor, or `x`,`y`; `button`, `count`, `modifiers`, `pointer`, `whenEnabled` | AccessKit click on the node, failing at once on a disabled node; with `"whenEnabled":true` it waits, as `wait` does, until the node is enabled and then clicks it; a pointer press when `pointer`, `button` or `count` is set, or when there is no anchor, whatever the node's flags |
| `type` | anchor, `text` | focuses the node, then sends the text; fails at once on a disabled node |
| `set_value` | anchor, `text` | sets a slider or drag value |
| `focus` | anchor | fails at once on a disabled node |
| `scroll_into_view` | anchor | |
| `key` | `text` (`Enter`, `Escape`, `ArrowDown`, `A`…), `modifiers`, `focusTrace` | key down and up to whatever is focused; with `"focusTrace":true` it samples the tree while it settles and fails if focus fell from a widget to the window root, moved more than once, or the focused item came back under a new node id |
| `hover` | anchor, or `x`,`y` | moves the pointer — to the node's centre when anchored |
| `drag` | `x`,`y`,`toX`,`toY`; anchored: `x`,`y` is the delta | press, moves, release |
| `scroll` | `x`,`y` as the wheel delta | scrolls under the pointer — `hover` first |
| `wait` | anchor | polls until the node is present and enabled |
| `read` | anchor, `pattern`, `on` | polls until the node's value (or name, with `"on":"name"`) matches the regular expression, then binds every named group `(?P<zoom>[\d.]+)` for the rest of the run |
| `expect` | `of`, `minus`; `eq`, `approx`+`tol`, `min`, `max`, `is`, `matches` | compares a bound name — less another, with `minus` — with a constant; fails with what was read and what was expected |
| `tree` | `text`, `role`, `id` (as *under*) | prints matching nodes mid-run |
| `capture` | `text` as the file name; `sidecars` | PNG into the host's `IMZERO2_HEADLESS_DUMP_DIR`; with `"sidecars":["svg","tree"]` also `<name>.svg` (the same pass's shapes; text as one `<text>` per run with an `x` per character, so `data-text` and the element's string agree) and `<name>.tree.jsonl` (every node, taken right after). `"svg+fonts"` in place of `"svg"` embeds the used fonts in the SVG, for looking at it on a machine without them; it is several times the size |
| `resize`, `cadence`, `sleep`, `note` | see `carrierclient.Step` | |

Coordinate steps (`click`, `hover`, `drag`) also take `xFrom` / `yFrom`: the
names of bound numbers added to `x`,`y` (and `toX`,`toY`). That is how a trace
aims into a painter-only canvas whose origin the app prints — `read` the
origin, then give offsets into the canvas:

```
{"do":"read","valueContains":"canvas at","role":"label","pattern":"canvas at (?P<ox>[\\d.]+),(?P<oy>[\\d.]+)"}
{"do":"click","x":360,"y":230,"xFrom":"ox","yFrom":"oy"}
{"do":"read","valueContains":"zoom","role":"label","pattern":"zoom (?P<z>[\\d.]+)"}
{"do":"expect","of":"z","approx":13,"tol":0.011}
```

Addition is all the arithmetic there is. A check that needs more — a
projection, a period — is a Go test over the same executor (see *Scenes*).

`settleMs` on any step overrides `--settle` (default 250): a pause after the
step, or before it for `capture` and `tree`. `modifiers` is a bitmask: 1 alt,
2 ctrl, 4 shift, 8 mac_cmd, 16 command.
`timeoutMs` bounds what one step waits for (a `wait` or `read` that polls, the
reply to a `capture`) in place of `--timeout`: give it to the one step that
waits for a slow query, not to the run.

## Anchoring

- **An anchor must match exactly one node.** Several matches is an error that
  lists the candidates; add `role`, use the `id`, or say which with `nth`,
  which counts from 0 in the order `tree` and `--dumpTree` print the matches.
  `tree` and `--dumpTree` are the exception — their fields are a filter.
- **Static text has no name.** egui puts a label's text in the value, so anchor
  it with `value` / `valueContains` plus `"role":"label"`. Buttons and check
  boxes carry a name; a text input carries one when the app sets
  `AccessibleName` on it. A button that shows only an icon is named by its
  `AccessibleName` where the app sets one, else by the icon's private-use
  codepoint. A badge with an icon has the word alone as its value; any other
  label that opens with an icon has the codepoint in front of the text unless
  the app sets `AccessibleName`, so use `valueContains` there.
- **Ids are stable.** A node id is a function of the widget's path, the same
  across runs and window sizes. Prefer it once you have it, and whenever two
  windows hold the same button (`Close window` is one per window).
- **Text cut with `…` in the tree is cut in the listing only.** Anchor on a
  prefix with `contains` / `valueContains`, not on the clipped string.
- **A node that shows but does not react** is usually text sitting over the
  real sense region (tree rows are the known case). Add `"pointer":true` to
  press where it was drawn.
- **Painter-only widgets have no nodes** — a plot, a map, a timeline's
  interior. Take a `capture`, read positions off it (pixels are logical points
  at scale 1), and use `x`,`y`. These coordinates go stale silently when the
  layout moves; an anchor fails loudly. Use coordinates only where no node
  exists.

## What makes a step miss

- **Looking too early.** Input is not acknowledged. An action's effect reaches
  the tree a pass or two after it is applied, which the settle pause covers for
  anything immediate. For anything slower — a query, a fetch — `wait` on a node
  that marks completion (play disables `Run` while a query is in flight) rather
  than raising `settleMs` until it happens to work.
- **Not being the active connection.** The host honours input and tree requests
  from the active connection only, and the first connection is admitted
  active. Against a host somebody is watching in a browser, the driver does
  nothing.
- **No dump directory.** A `capture` against a host started without
  `IMZERO2_HEADLESS_DUMP_DIR` is ignored and the step times out. The PNG lands
  on the host's filesystem; the driver reports the path.
- **Clicking a button the app greys while it works.** egui ignores an
  action on a disabled widget, so a `click` on a disabled node fails with
  `node is present but disabled`. A `wait` before the `click` leaves a gap
  in which the button can turn disabled again; `"whenEnabled":true` on the
  `click` waits and clicks from the same tree.
- **Clicking through a modal.** A `click` without `pointer` is an AccessKit
  action, and egui honours it on a widget behind a modal's backdrop, where
  a person's press is blocked. To check that a modal blocks, press with
  `"pointer":true`.
- **Typing into the wrong widget.** `key` goes to whatever holds focus. `type`
  focuses its anchor, waits until the host reports it focused, and on a text
  input waits until the value changed — it fails with `focus did not move` or
  `the text did not reach the node` rather than typing nowhere. `key` after a
  `click` elsewhere does not focus anything.
- **A stale headless client.** If the host log shows `unable to convert from
  representation`, the Rust client predates the last codegen; rebuild it before
  suspecting the app.

## Scenes: keeping what worked

`drive` needs a host that is already running. A *scene* is `drive` plus the
launch ([ADR-0248](../../adr/0248-imzero2-scenes-one-runner-and-assertions-in-the-trace.md)):
one markdown document, one launch.

````
---
type: reference
audience: contributor
status: draft
scene:
  format: 1                    # optional; absent is 1, a newer one is refused
  launch: play                 # the app alias
  size: 1600x1000
  env: {BOXER_PLAY_FOCUS_TABLE: "1", BOXER_PLAY_AUTORUN: "1"}
  requires: [clickhouse, "table:default.some_table"]   # unmet → skipped, not failed; "exists:<table>" needs no rows; "mount:<name>" a lading mount of that name; "durable-host" always skips (trail, watchbill worker)
  fallbackFont: Noto Naskh Arabic   # optional: replaces the CJK fallback face; not installed → skipped
  matrix: {themes: [dark, light]}   # optional: one launch per theme (and per size, with `sizes`); see Layout checks
---

# What the scene shows

Prose: it becomes the gallery entry.

```sql
SELECT 1 AS a          -- seeds the app's buffer (BOXER_PLAY_SQL unless `sqlEnv` says otherwise)
```

```jsonl trace
{"do":"wait","name":"Run"}
{"do":"capture","text":"my-scene"}
```
````

```sh
scripts/dev/scene.sh apps/play/scenes                  # a directory is a tour, in name order
scripts/dev/scene.sh --only history apps/play/scenes
scripts/dev/scene.sh --dryRun path/to/x.scene.md       # resolve anchors, capture nothing
```

A scene whose data is missing is skipped, and a tour on an empty server skips
many. `scripts/dev/scene-data.sh` makes what the scenes under `apps/` and
`public/` ask for (flights, `anchor.facts`, `boxer.facts`, the lading mounts)
on a throwaway server, and only there:

```sh
scripts/ci/clickhouse_server.sh start DIR 18123 19009
export CLICKHOUSE_ENDPOINT=http://127.0.0.1:18123/
scripts/dev/scene-data.sh
```

The runner allocates ports, picks a client that can do what the scene needs,
refuses one older than the generated interpreter, tears the host down on every
exit path, and writes `index.md` with each scene's prose, captures and trace.
Exit status is the assertion. So: steps that worked under `drive` become a
maintained scene by being pasted into a `jsonl trace` fence.

Other spec keys: `fps`, `needs: [raster]` (implied by a `capture`), `services:
[tilestub]` for a map scene, `settleMs` (held before the first step),
`stepSettleMs` (the default pause after a step), `tags: [slow]` for a scene
that waits out a timer — skipped unless the run passes `--slow`. A document cannot run
commands; preconditions and services are names the runner knows.

### Layout checks and the matrix

Every capture is checked for eight layout invariants after the scene passes
([ADR-0363](../../adr/0363-porting-from-an-end-user-egui-application.md) M1,
[ADR-0404](../../adr/0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md)
SD6, package `scene/layoutcheck`). The runner writes the `tree` sidecar for
all of them; a step that asks for it (`"sidecars":["tree"]`) says that its
capture has to hold the invariants. There a finding is printed and fails the
scene, unless its invariant is advisory. An advisory finding, and any finding
in a capture that did not ask, is counted beside the result:

| Invariant | Found when | Fails the scene |
| --- | --- | --- |
| `outside` | an interactive node (button, check box, text input, slider, combo box, link, tab, menu item…) reaches past the left or right edge of the viewport, or of the egui window it is in | yes |
| `overlap` | two enabled interactive siblings (same parent in the sidecar) intersect by more than 1 point in both axes | no, advisory |
| `hit-size` | an interactive node is narrower or shorter than 14 points, egui's `icon_width` | yes |
| `clipped` | the host drew a node's text elided with `…` while the node's own text is longer; a text the app itself cut and ended with `…` is its whole text, also where the cut fell after a space; needs the `svg` sidecar too; a painted mark's hit region (role `unknown`) is left out, its name being the whole of what the mark may have no room for | yes |
| `cut` | a text node (`label`, `heading`, `paragraph`) reaches more than 1 point past the right edge of a pane or the egui window it is in, or of the viewport when it is in no window; the detail says which | no, advisory |
| `row` | a control and its nearest neighbour to the right, or a label and a control, stand beside each other with their middles more than 2 points apart | no, advisory |
| `main` | a central panel has under a fifth of the height or width of the window, or of the pane, it is in | no, advisory |
| `menu` | an open menu reaches past an edge of the viewport | no, advisory |

A run ends with the number of captures checked and of findings per invariant,
and writes every finding, excused ones too, to `layout.jsonl` in `--out` (one
JSON object per line: scene, capture, invariant, status, window, node, other,
detail). Two runs of the same scenes, before and after a change, are compared
by counting that file.

What the tree cannot say limits them. Bounds are unclipped, so a scroll area's
content is in the tree where it would be laid out unscrolled: vertical edges
are not checked at all, and a capture taken with a list scrolled can report an
overlap between a scrolled row and a fixed control. A node's text is the text
the app gave it, so an ellipsis in the tree is the app's own and is not a
finding; elision is read from the svg. Capture with `"sidecars":["svg","tree"]`
for all of them.

`cut` has two more limits. The sidecar keeps only nodes with a name or a
value, and a scroll area has neither, so a label inside an area that scrolls
sideways is reported although the person can scroll to it; an exception with
the reason says so. And it knows windows, side panels and dock panes, not
table columns, so text cut by a column is not found.

`main` and `menu` read the unnamed nodes the host gives a role and a
rectangle: `main` for what a central panel holds, `pane` for a side panel or
the visible part of a dock tab, `menu` for an open menu. They are in the
sidecar and not in the output of `drive tree`, since a step cannot address
them. `row` goes by the picture, not by how the row was laid out, so it can
report two controls that only happen to stand side by side.

A finding the scene means to produce is recorded in the scene, never in the
checker. An exception names the invariant, an anchor in a step's vocabulary
(`id`, `name`, `contains`, `value`, `valueContains`, `role`; several matches are
fine), optionally the `capture` it applies to, and a `reason`, which is
required. An overlap is excused when either node matches.

`matrix` runs the same trace once per size and theme. Each combination is its
own launch, named `<scene>-<WxH>-<theme>`, and so are its captures; an axis the
matrix leaves out is left out of the name. `light` sets `IMZERO2_THEME=fresh`
and `dark` sets it to `dark` (ADR-0258 fixes the theme at launch). A scene with
`matrix.sizes` leaves `size` empty, and one with `matrix.themes` leaves
`IMZERO2_THEME` out of its `env`. A scene without a matrix runs once, as before.

```yaml
scene:
  launch: mdedit
  matrix:
    sizes: [1600x1000, 900x500]
    themes: [dark, light]
  layoutExceptions:
    - invariant: outside
      capture: wide-table     # as the trace names it; the matrix suffix is added
      role: button
      contains: "column "
      reason: the result table scrolls sideways; its header buttons run past the window
```

```sh
scripts/dev/scene.sh --layout=false apps/play/scenes        # run without the checks
scripts/dev/scene.sh --layoutOnly --out tmp/scenes apps/chat/scenes
                                  # launch nothing; check what an earlier run left in --out
```

A stricter floor, a vertical check or anything app-specific is a Go test over
`layoutcheck.Check` with its own `Options`.

A scene whose oracle is a computation is a Go test instead, in the
`//go:build integration` lane, over the same harness: `scenetest.Launch`, trace
fragments through `scenetest.Run`, readings back out through
`scenetest.Number`. The portolan and waveform widget packages hold the examples.
