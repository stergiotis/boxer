---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1400x900
  requires: [clickhouse]
  env:
    BOXER_AGENT_TEST_GRANTS: "true"
    BOXER_AGENT_COORDINATORS: "chat"
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-coordinator-applet.script.jsonl"
    BOXER_CHAT_APPS: "true"
    BOXER_CHAT_DRAFT: "Find the Go packages applet and inspect apps/sqlapplet."
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat: the coordinator discovers and operates an SQL applet

ADR-0274 M4 on the headless host. The chat coordinator drives the built-in
*Go packages* SQL applet (`github.com/stergiotis/boxer/apps/sqlapplet/go-packages`)
using the scripted model in
[chat-coordinator-applet.script.jsonl](./chat-coordinator-applet.script.jsonl)
under a test grant:

- Discover the applet by keyword via `describe_app` (`search: "go packages"`).
- Request access to open the applet and query its introspection tables
  (`keelson:go_packages`, `keelson:go_package_props`, `keelson:go_imports`),
  then open the applet window.
- Call `get_definition` to inspect the applet's metadata, security class, fixed
  SQL, parameters, and live signals without running it.
- Drive both input paths: `set_param` on the pinned `filter` parameter and
  `set_signal` on the unpinned `selection_key` live signal.
- Call `run` and `sample_rows` to read the filtered result without rewriting
  the applet's SQL.

```jsonl trace
{"do":"note","text":"ADR-0274 M4: the chat coordinator discovers and drives an SQL applet"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button","comment":"turn 1, the seeded draft"}
{"do":"wait","valueContains":"Opened Go packages","role":"label","settleMs":1500}
{"do":"wait","valueContains":"⚙ opened github.com/stergiotis/boxer/apps/sqlapplet/go-packages as window 2","role":"label"}
{"do":"wait","valueContains":"⚙ Inspecting the applet definition · get definition in window 2 · done","role":"label"}
{"do":"wait","valueContains":"⚙ set param in window 2 · done","role":"label"}
{"do":"wait","valueContains":"⚙ set signal in window 2 · done","role":"label"}
{"do":"wait","valueContains":"⚙ run in window 2 · done","role":"label"}
{"do":"wait","valueContains":"⚙ sample rows in window 2 · done","role":"label"}
{"do":"wait","name":"Window ·  agent · act","role":"button","comment":"the task acts in the applet window and is not paused"}
{"do":"capture","text":"chat-coordinator-applet"}
```
