---
type: explanation
audience: package maintainer
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Compiled 2026-12-09 as background to
> the 2026-12-10 update of
> [ADR-0149](../adr/0149-implot-core-port-painter-lane.md), which records what
> was built. Nothing here is a decision; the ADR is authoritative.
>
> **Provenance.** The page rests on published papers, product reference
> pages and project READMEs, read on the compile date by delegated passes
> and, for three of the papers, from locally extracted text. Two of the
> passes were pointed at a source file each: `repel_boxes.cpp` of ggrepel
> (GPL-2) and `placement.js` of Mapbox GL JS. What §2.3 says of ggrepel is a
> description of behaviour taken from that reading; nothing below comes from
> the Mapbox file. The placer in `implot` is of another family than either
> (§4) and takes no code from any surveyed project. A figure quoted from a
> paper is that paper's own, under its own conditions, and was not
> reproduced here. The comparisons in §5 were exploratory runs, not a trial
> under [doc/trials](../trials/README.md), so they are stated without
> figures.

# Naming the points of a crowded plot — what exists, and what an immediate-mode plot can use

## 1 Question and scope

A scatter plot that names its points runs out of room beside them long
before it runs out of room in the plot. Wolfram's `Callout` is the look
asked for: a label moved to free space and joined to its point by a leader
line. The question is which published method places such labels well
enough, and fits a plot that is rebuilt on every frame and panned and
zoomed by hand.

Out of scope: labels along lines and inside areas, map labelling with its
cartographic rules beyond what transfers, and 3D scenes.

## 2 What exists

### 2.1 Wolfram `Callout`

The reference pages describe the result and its options, not a method.
`Callout[data, expr, pos, apos]` takes a label, a position and an anchor;
`Appearance` names leader shapes (straight, curved, a slanted label, a
frame, a balloon); `LeaderSize` gives a leader's length, angle and gap to
the anchor, and a second, short segment at the label — the *neck*;
`CalloutStyle` includes a knockout style, a halo that separates a leader
from what it crosses; `LabelVisibility` is a priority, and the page says
callouts are pruned to avoid collisions. What transfers is the vocabulary:
leader with a neck, knockout, priority, pruning.

### 2.2 Greedy placement over an occupancy bitmap

Kittivorawong, Moritz, Wongsuphasawat and Heer (IEEE VIS 2020, extended as
arXiv 2405.10953) rasterise the chart's marks into a bitmap of one bit per
pixel, then place labels in one greedy pass: each label tries eight
positions around its point, takes the first whose rectangle is free in the
bitmap, and is left out when none is. Rectangle tests run a machine word at
a time. Marks of any shape are obstacles at no extra cost, which particle
and box-intersection methods do not give. The paper has no leaders, and
names re-rendering per frame of an animation as future work.

Mote (arXiv 1209.5766) is the earlier fast greedy: a trellis over the plane
to find conflicts, labels taken in priority order, and a cost that counts
the conflicts a candidate causes among labels not yet placed. Luboschik,
Schumann and Cords (TVCG 2008) sample marks as particles, which also admits
arbitrary marks, and place *distant* labels with straight leaders when the
adjacent positions fail; their leaders often cross. Rapid Labels (Pavlovec
and Čmolík, TVCG 2022) moves candidate evaluation to the GPU with
summed-area tables and adds a criterion the others lack: *ambiguity*, a
label close enough to a foreign point to be read as its name.

### 2.3 Force-directed and annealed placement

ggrepel treats labels as boxes that repel each other and the points, with a
spring back to the own point and a damped velocity, iterated to a time or
iteration limit; labels that overlap too many others are frozen; crossing
leaders are nudged apart. The D3 labeler plugin anneals an energy of
overlaps, leader length and leader crossings. textalloc, by contrast, is a
greedy over candidate boxes near the point.

The iterated methods share three properties that matter here: the result
depends on where the iteration stopped, a small change of the input can
move every label, and the cost per layout is hundreds to thousands of
steps.

### 2.4 Learned placement

Reinforced Labels (arXiv 2303.01388) trains agents per label; its authors
place it where labelling can be computed in advance. A 2026 preprint (arXiv
2609.19848) decodes a learned score with an integer program per frame and
reports the decode alone at tens of milliseconds, against a fraction of a
millisecond for its greedy baseline. Neither fits a frame budget shared
with the rest of a window.

### 2.5 Leaders, and labels in a view that moves

The external-labelling survey of Bekos, Niedermann and Nöllenburg (arXiv
1902.01454) collects what a leader should be: short, few crossings, few
bends, a preferred direction. It cites studies in which straight leaders
were followed most accurately and leaders with one bend were preferred by
readers. For moving views it names two tools: minimising movement between
frames, and *hysteresis* — a label keeps its place until a clearly better
one exists.

Been, Daiches and Yap (TVCG 2006) state what a labelled view owes its
reader while it moves: a label does not vanish when zooming in or appear
when zooming out, does not pop during a pan, changes position continuously,
and the placement is a function of the view rather than of how it was
reached. The last one is the one that greedy-with-memory gives up (§4).

A preference study of label positions (arXiv 2407.11996) found above the
point preferred, then below, then right, ahead of the diagonals — against
the top-right-first order cartography has carried since Imhof.

## 3 What immediate mode adds

- **The transform exists late.** `implot` learns its axis ranges when the
  plot ends, so placement runs inside the plot's emission, in pixels, after
  every series is known. That also means every mark of the frame is at hand
  as an obstacle.
- **A layout per frame.** There is no scene to cache against by default,
  and a pan or a zoom is a new layout on every frame. The cost has to be a
  small part of a frame, and steady-state allocation should be nil.
- **No free iterations.** A solver that settles over several frames needs
  repaints requested for it, and shows the reader its intermediate states.
- **Text is measured by estimate.** Widths come from the same advance
  table the tick labels use, so a placer's boxes are slightly padded
  guesses.
- **Flicker is the failure a still image hides.** A history-free greedy
  re-decides every label on every frame, and rasterising at a fraction of
  a pixel's difference changes which slot is "first free".

## 4 What follows for `implot`

The bitmap greedy of §2.2 is the base: it is the only family whose cost is
bounded per label, takes every mark as an obstacle, and decides in one
pass. Four additions make it a callout placer for a moving view:

1. **A ladder past the adjacent slots.** After the slots beside the point
   come rings of leader-attached slots at growing distance, in sixteen
   directions, tried outward from the direction that leads away from the
   local crowd. Leaders are drawn into the bitmap, on a 4-connected walk so
   two leaders that cross share a cell, which makes "no crossing" the same
   test as "no overlap".
2. **Rasterising relative to the data.** Pixel positions are rounded
   relative to a point of the data, not of the screen, so a pan shifts
   every obstacle and candidate by the same whole number of pixels and
   decides nothing anew.
3. **Memory and incumbency.** A label's slot is remembered, and labels
   whose remembered slot is still free are seated before the rest — the
   survey's hysteresis. It trades Been's fourth desideratum for the first
   three in practice: what a view shows depends, for a while, on the views
   before it. A view that jumps instead of stepping is laid out afresh.
4. **Ambiguity, cheaply.** Among the free slots of a ring the one whose
   leader passes over the fewest foreign marks is taken, and a diagonal
   slot without a leader is offered only when no leader may be drawn.

## 5 What was tried and set aside

- **The repo's graph layout engine as the placer.** Labels were given to
  `graphview`'s force layout as free nodes tied to pinned anchors. It
  settles quickly, but its bodies are points: labels ended far from their
  points, left the plot area, and still overlapped as boxes. A placer on it
  would be a new force model with rectangle extents, bounds and dropping,
  and would still carry §2.3's properties. The engine remains the right
  tool for what it lays out.
- **A history-free greedy per frame.** In pan and zoom sequences a large
  share of labels changed slot between consecutive frames; with §4.2 a pan
  changed almost none, and with §4.3 a slow zoom changed a small fraction.
- **Adjacent slots only.** In clustered scenes it left out markedly more
  labels than the ladder did; scenes with more labels than the area can
  hold saturate under every method.

## 6 Open

- Conflict-aware ordering (Mote, Rapid Labels): a label placed early can
  take the only slot a later one had. The placer orders by priority and
  incumbency alone.
- Eased movement when a label does change slot, and emphasis of a label and
  its leader on hover.
- A cache keyed on the view for plots that do not move.
- Curved leaders and the balloon and frame appearances of §2.1.

## 7 Sources

- Wolfram Language reference: [Callout](https://reference.wolfram.com/language/ref/Callout.html),
  [LeaderSize](https://reference.wolfram.com/language/ref/LeaderSize.html),
  [CalloutMarker](https://reference.wolfram.com/language/ref/CalloutMarker.html),
  [leader lines in callouts](https://www.wolfram.com/language/11/visualization--labels-scales-exclusions/leader-lines-in-callouts.html).
- Kittivorawong, Moritz, Wongsuphasawat, Heer: *Fast and Flexible
  Overlap Detection for Chart Labeling with Occupancy Bitmap*,
  [arXiv 2405.10953](https://arxiv.org/abs/2405.10953),
  [project page](https://idl.uw.edu/papers/fast-labels).
- Mote: *Fast Point-Feature Label Placement for Dynamic Visualizations*,
  [arXiv 1209.5766](https://arxiv.org/abs/1209.5766).
- Luboschik, Schumann, Cords: *Particle-Based Labeling: Fast
  Point-Feature Labeling without Obscuring Other Visual Features*,
  [doi:10.1109/TVCG.2008.152](https://doi.org/10.1109/TVCG.2008.152).
- Pavlovec, Čmolík: *Rapid Labels: Point-Feature Labeling on GPU*,
  [author's copy](https://dcgi.fel.cvut.cz/wp-content/wpallimport-dist/publications/pdf/publications-2022-pavlovec-tvcg-rapid-paper.pdf).
- Been, Daiches, Yap: *Dynamic Map Labeling*,
  [doi:10.1109/TVCG.2006.136](https://doi.org/10.1109/TVCG.2006.136).
- Bekos, Niedermann, Nöllenburg: *External Labeling Techniques: A
  Taxonomy and Survey*, [arXiv 1902.01454](https://arxiv.org/abs/1902.01454).
- *Reinforced Labels*, [arXiv 2303.01388](https://arxiv.org/abs/2303.01388);
  the learned per-frame decoder, [arXiv 2609.19848](https://arxiv.org/abs/2609.19848);
  the position-preference study, [arXiv 2407.11996](https://arxiv.org/abs/2407.11996).
- ggrepel, [`repel_boxes.cpp`](https://raw.githubusercontent.com/slowkow/ggrepel/master/src/repel_boxes.cpp)
  (source, see Provenance); READMEs of
  [textalloc](https://raw.githubusercontent.com/ckjellson/textalloc/main/README.md),
  [adjustText](https://raw.githubusercontent.com/Phlya/adjustText/master/README.md)
  and [D3-Labeler](https://raw.githubusercontent.com/tinker10/D3-Labeler/master/README.md).
