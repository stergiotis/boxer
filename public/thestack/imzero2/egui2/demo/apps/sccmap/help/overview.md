---
type: explanation
audience: operator
status: draft
title: Repo code exploration
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Repo code exploration

For someone who is new to a repository, or decides what in it to review or
split up, and needs to see where its code is and which parts branch the most.
Knows what a repository and a line of code are; does not need to know the
repository or the tool that counts it. The window has not been tried with such
a person yet.

## Scan a repository

Enter a folder in *Repository* and press *Scan* or Enter. A folder inside a git
repository stands for the whole repository; any other folder is counted by
itself. On first open it is the repository the program runs in, or the one
the `SCCMAP_REPO` environment variable names. The counting is done by
[scc](https://github.com/boyter/scc) and only reads.

## Read the map

Each cell is a file or a folder, as large as its share of *Size by*, and
coloured by *Colour by*. Click a folder to go into it and a name in the bar
above the map to come back. Click a file to mark it. Point at the scale under
the map to pick out the cells near a value.

- **Complexity** is scc's estimate: it counts the words and signs that branch
  or loop, such as `if`, `for` and `&&`. It does not parse the code, so it
  compares files of one language better than files of two.
- **Complexity per 100 lines** divides that by the lines of code. The plain
  sum grows with a file's length and is high for every large folder; this is
  not. The top of its scale is what one file in twenty exceeds, and at least
  20. A folder has the ratio of its sums.
- Grey cells are in languages scc counts no complexity for, such as Markdown
  and JSON.

Tests and generated files are left out until you include them. Both are told
by names, folders and remarks, so some will be missed.

## The tabs beside it

They are about the folder the map shows.

- **Files** lists its files, the largest first. Click a header to sort by it,
  for example by complexity per 100 lines. Click a row to mark the file on the
  map and see what was counted in it.
- **Languages** adds up the folder by language.
- **Spread** says how the two measures spread over the files. The line of
  figures opens a plot.

Each can be closed, and comes back from the *View* menu.
