---
type: explanation
audience: end-user
status: draft
title: A pattern and what it matches
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# A pattern and what it matches

For someone writing ClickHouse SQL who needs a regular expression and wants to
see what ClickHouse will return before the expression goes into a query. Knows
SQL and some regular expressions; does not need to know where ClickHouse's
functions differ from each other. The window has not been tested with such a
person.

## Writing a pattern

1. Write the pattern in the first field, or take one from **Examples**.
2. Put some text under it. What the pattern matches is marked in the text.
3. **Matches** lists each match, with a column for each capture group. Click a
   row to see where the match and its groups are, in bytes from 0.
4. **Syntax** lists what a pattern can hold. A click inserts a token at the
   cursor of the field you typed in last. The **Insert** menu has the same tokens.

A pattern that is not valid yet says what is wrong next to the flags.

ClickHouse decides what a valid pattern is. This window reads the pattern first,
so that the marks follow your typing, and ClickHouse a moment later:

- If ClickHouse refuses what this window accepted, such as `\p{Letter}`, the
  marks go and the reason stands next to the flags.
- If ClickHouse accepts what this window cannot read, such as a group with an
  accented name, the window says so. The matches cannot be marked then, but the
  functions of the Advanced mode have ClickHouse's results.

## The rules are ClickHouse's

The pattern is read the way ClickHouse's `match`, `extract` and `replaceRegexp`
functions read it. A dot matches a newline unless you turn that off, which is
ClickHouse's default and not that of most other tools.

The marks appear as you type and are computed in this window. ClickHouse counts
the matches as well, and the bottom row says whether it finds the same. Where it
does not, or where ClickHouse did not answer, the row says that instead.

## The two modes

**Regex** is for writing one pattern. **Advanced** adds what each ClickHouse
function returns for it, a replacement, several patterns searched together, and
the way to the playground; see *The Advanced mode*. Changing the mode keeps
everything you entered.
