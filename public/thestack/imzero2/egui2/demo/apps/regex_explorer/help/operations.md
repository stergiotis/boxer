---
type: reference
audience: end-user
status: draft
title: What an agent can do here
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# What an agent can do here

An agent that was given this window can change its inputs and read its results.
It asks ClickHouse nothing itself: the window does, as it does for a person.

| Operation | What it does |
| --- | --- |
| `get_state` | reads the inputs, the flags, the mode, the tab and whether the pattern is valid |
| `set_inputs` | sets the pattern, the text, the replacement, the pattern list or the flags |
| `set_mode` | offers the Regex or the Advanced mode |
| `show_tab` | brings a tab forward; a tab of the Advanced mode turns the mode on |
| `apply_showcase` | loads an example in place of the pattern and the text |
| `get_matches` | reads the matches and their groups, with byte offsets |
| `get_functions` | reads what each ClickHouse function returned, in either mode |
| `get_multi` | reads what became of each line of the pattern list, in either mode |
| `get_engine_check` | reads whether the window's model of ClickHouse held on its test patterns |

The resources they read and change are `pattern`, `haystack`, `replacement`,
`pattern_list`, `flags`, `mode` and `tab`.
