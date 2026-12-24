---
type: explanation
audience: operator
status: draft
title: Reading the configuration
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Reading the configuration

For someone who runs the program and wants to know why it behaves as it does:
which settings somebody made, where each came from, and which variable changes
something else. It assumes you know what an environment variable is, not which
ones this program has.

The program is configured by variables, which it reads when it starts. This
window lists every one it declares, with the value in use. It changes nothing: a
variable is set where the program is started, and takes effect at the next start.

## Finding a variable

The list is at the left, in sections.

- **Set** has the variables that something sets. The window opens on these, since
  they are what makes this program differ from one started with nothing.
- **All** adds the ones that have their default. Their names are weaker, and the
  sections start closed; click one to open it.
- **Search** takes regular expressions separated by spaces. Each has to match the
  name, the description or the flag of a variable; upper and lower case are the
  same. The numbers on **Set** and **All** follow the search.

The value beside a name is the one in use. *not set* means that the variable has
neither a value nor a default. Point at a row to read what is cut.

The **List** menu opens or closes every section at once.

## Reading a variable

Select a variable to open its page:

- what it does, and what kind of value it takes;
- **In use** — the value the program works with;
- **Comes from** — what supplied it. When there are several, the first of these
  counts: the program itself while it runs, the command line, the environment, the
  file a secret is read from, the default;
- **Default** and, for a variable that accepts only some words, all of them;
- **How to set it** — a line for the environment, the command-line flag where
  there is one, and the variable that names a file, for a secret.

## Settings without effect

A line with a warning stands above the list while something is set to no effect.
Click it to read all of them:

- a value of the wrong kind, such as a word where a number belongs. The program
  uses the default without saying so;
- a name nothing reads, which is usually a spelling mistake;
- a name that is no longer read, with the one that replaced it.

Only names that begin with `BOXER_` or `IMZERO2_` are checked for the last two.

## Secrets

The value of a secret shows as eight asterisks whatever its length, and the
password inside an address is replaced. **Show what is hidden** on the variable's
page shows it, there and only until you select another variable. The list never
shows it.

An agent never receives a secret, whatever this window shows.

## What an agent can do here

It can search the variables and read them, and it can set the search, switch
between **Set** and **All**, select a variable and open a section, which you see
happen. It can neither set a variable nor see a secret. [Operations](operations.md)
has the details.

This window has not been tried with someone who runs the program but did not
build it.
