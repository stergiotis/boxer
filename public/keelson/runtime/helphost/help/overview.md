---
type: explanation
audience: end-user
status: draft
title: Reading the help
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Reading the help

For anyone at this desktop who wants to know what a window is for or how to do
something in it. It assumes nothing about the apps, and it does not say which app
to use: the launcher does.

Every app can bring a help book, which is part of the program. This window shows
them all.

## Opening the page you need

- **From a window**: press F1. The help center opens on the book of that window,
  or shows it there when it is open already.
- **From the contents**: the books are at the left, by topic. Click one to read
  its overview and list its pages; under the page you are reading are its
  sections. The arrow in front of a book opens and closes it alone.
- **By searching**: type into the box above the contents.

With the contents in focus, the up and down keys move through them and show each
page they reach, and the right and left keys open and close a book.

## Searching

A search looks through every book and puts the sections it finds in place of the
contents, the best match first: a word in a title counts for more than one in a
heading, and that for more than one in the text. Under each is the app it is
about and the line that matches.

Write patterns separated by spaces. A section is found when all of them match its
text, its heading or the title of its page; upper and lower case are the same. A
pattern can be a regular expression, such as `time.?zone`. Some words bring
others with the same meaning, and a line above the results names them.

**Clear** brings the contents back, with the page you are reading marked.

## Reading a page

The line above a page says whose help it is and what kind of page: *background*
explains, *how to* gives the steps for one task, *reference* lists the details,
and a *lesson* takes you through an example. Links lead to other pages and
windows. A block of code has a button that copies it.

**View > Show the markdown source** shows the text a page is written in, for the
person who maintains it.

## What is not here

Documentation for people who write programs with this toolkit is in its source
code. A page marked as a draft has not been checked by a person.

## What an agent can do here

It can open a page, search, and open and close books, which you see happen.
[Operations](operations.md) has the details. This window has not been tried with
someone who is new to the desktop.
