---
type: reference
audience: agent operating the window, and the person reading what it did
status: draft
title: Operations
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Operations

The catalog an agent drives under a task grant. It reads and shows; there is no
operation that sets a variable, because a variable is read when the program
starts. To change one, tell the person its name and the value to set.

The value of a sensitive variable is withheld from every answer (`Withheld`), and
so is the password inside an address, whatever the window shows to the person.
There is no operation that reveals one.

The same registry is the table `keelson('env')`, without `InUse` and `Source`.

## Resources

- `filter` — the search and whether only the set variables are listed. It reports
  editing while the person is typing in the search box.
- `selection` — the name of the variable the page shows; empty for none.
- `expanded` — the open sections of the list.

## Queries

### `list_vars`

The variables that match the arguments, by category and name, at most 200. The
person's filter is not read.

- `Query` — regular expressions separated by spaces; each has to match the name,
  the description or the flag.
- `OnlySet` — only the variables something sets: the environment, a flag, a file or
  the program.
- `Category` — one category. A name that is not one is refused with the list of
  them.
- `Limit` — 0 returns 100.

`Set` and `Value` are what the environment holds. `InUse` is the value the program
works with, `Source` where it comes from, and `Invalid` why the environment's
value is not used.

### `get_var`

One variable: what `list_vars` gives, with the description whole, the values it
accepts and the package that declares it.

### `get_view`

What the person sees: the search, whether only the set variables are listed, the
selected variable, and the listed sections with their counts and open state.

## Commands

All of them change what the window shows and nothing else.

### `set_filter`

Sets the search and `OnlySet` whole; what is left out is cleared, so `OnlySet`
left out lists every variable.

### `select_var`

Shows a variable's page and brings its row into view where the list has it. An
empty name clears the selection. A name that is not declared is refused.

### `expand_category`

Opens or closes a section. Refused for one the list does not have under the
present filter; `get_view` names the ones it has.
