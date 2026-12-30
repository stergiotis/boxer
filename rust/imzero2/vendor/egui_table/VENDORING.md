---
type: reference
audience: package maintainer
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Vendored 2026-12-07.

# Vendored: `egui_table`

The table widget behind imzero2's etable binding (`endETable` in the egui2
IDL), carried here for two fixes to its scroll offset: how it is found, and
which table it belongs to. Upstream:
<https://github.com/rerun-io/egui_table>.

- **Upstream version**: `0.10.0`, as published on crates.io (the copy cargo
  unpacks into its registry), upstream commit
  `50ce9113cb090b47f00628742c3e4dfcaadb02e7`; the `egui_table` line built
  against egui 0.36.
- **Licence**: MIT OR Apache-2.0. The published crate lists its licence
  files but does not contain them; `LICENSE-MIT` and `LICENSE-APACHE` here
  are taken verbatim from the upstream commit. The crate is recorded in
  [THIRD_PARTY_NOTICES.md](../../../../THIRD_PARTY_NOTICES.md).

## Why vendored rather than a crates.io dependency

egui_table 0.10 takes the scroll offset of its body as the corner of the
body's clip rect less the corner of its content. That holds while the clip
rect is the table's own viewport. A table inside a scroll area that cuts into
it, such as a table in a notebook scrolled part way out of view, gets a clip
rect shrunk by that cut too, and reads the cut as scrolling of its own: its
rows move with the page, and rows the page shows are not drawn.

egui_table 0.12 passes the `ScrollArea`'s offset to the delegate and so does
not have the fault, but it is built against egui 0.38, and egui_table moves
with the egui ring (see the comment on the dependency in `../../Cargo.toml`).

## Deltas against upstream

Each site is marked `// boxer delta:` in the source.

| What | Why |
| --- | --- |
| `TableSplitScrollDelegate::scroll_origin` (`src/table.rs`): where the scrolled region starts, right of the sticky columns and below the header rows | the reference the offsets are taken from |
| `right_bottom_ui`, `right_top_ui` and `left_bottom_ui` take their offsets from `scroll_origin` instead of from the clip rect | the fix to the offset |
| `Table::show` (`src/table.rs`) puts the table's `id_salt` on the `Ui` around its scroll area | the scroll offset is kept per table; without it, tables whose parent `Ui`s are nested alike share one offset, and one that fits its width keeps the others from scrolling sideways |
| `TableDelegate::row_has_column_lines` and the `bare_rows` that `finish` leaves out of the column lines (`src/table.rs`) | the lines are painted over the rows, so they ran through the text of a row that spans columns, such as a group's band |
| `Table::footer_height`, `FooterCellInfo`, `TableDelegate::footer_cell_ui` (`src/table.rs`, `src/lib.rs`) and `SplitScroll::footer_height` (`src/split_scroll.rs`) | pins an optional summary footer below the vertically scrolled body while keeping sticky and horizontally scrolled columns aligned |
| `Cargo.toml.orig`, `Cargo.lock` and `.cargo_vcs_info.json` not copied | not needed by a path dependency |

The column lines are held by
`imzero2::etable_scroll::tests::column_lines_leave_out_the_bare_rows`; egui_table
0.12 was not checked for a counterpart. The fixes are held by
`imzero2::etable_scroll::tests::rows_stay_put_when_the_page_cuts_the_table`
and `imzero2::etable_scroll::tests::tables_in_one_page_scroll_apart`, which
fail against the upstream lines.

## How this copy is built

It replaces the crates.io `egui_table` through `[patch.crates-io]` in
`../../Cargo.toml`, and is **excluded** from the imzero2 workspace, like the
other vendored crates: `check.sh` names its packages for `cargo fmt` and does
not reformat this source.

## When to drop it

On the egui bump that reaches egui 0.38, move to egui_table 0.12 or later,
remove this copy and its `[patch.crates-io]` entry, and run the tests above.
Whether that version salts its scroll area was not checked; the second test
says.
