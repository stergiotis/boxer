---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1400x1000
  env:
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-compaction.script.jsonl"
    BOXER_LLM_CONTEXT_TOKENS: "16384"
    BOXER_CHAT_ADVANCED: "true"
    BOXER_CHAT_DRAFT: "Collect baseline metrics."
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — context length and compaction plot in Analytics

ADR-0316 on the headless host, against the scripted model in
[chat-compaction.script.jsonl](./chat-compaction.script.jsonl) under a
16,384-token context. Six turns push the conversation past the 70% compaction
trigger twice (on turn 4 and turn 6), producing two summary compactions and a
sawtooth trajectory. Opening **View → Analytics** draws the **Context** plot
with the Limit, Trigger, Target, Fixed, Estimated and Prompt tokens series,
marks both summaries with vertical drops and diamond markers, and lets the
reader toggle **Uncompacted** to compare against the uncompacted counterfactual.

```jsonl trace
{"do":"note","text":"ADR-0316: context length sawtooth and compaction markers in Analytics"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button","comment":"turn 1, seeded draft"}
{"do":"wait","valueContains":"Baseline context check","role":"label","settleMs":800}
{"do":"type","name":"Message","role":"multiline_text_input","text":"Collect second batch."}
{"do":"click","contains":"Send","role":"button","comment":"turn 2"}
{"do":"wait","valueContains":"Second batch metrics collected.","role":"label","settleMs":800}
{"do":"type","name":"Message","role":"multiline_text_input","text":"Collect third batch."}
{"do":"click","contains":"Send","role":"button","comment":"turn 3"}
{"do":"wait","valueContains":"Third batch metrics collected.","role":"label","settleMs":800}
{"do":"type","name":"Message","role":"multiline_text_input","text":"Collect fourth batch."}
{"do":"click","contains":"Send","role":"button","comment":"turn 4 triggers summary compaction #1"}
{"do":"wait","contains":"Send","role":"button","settleMs":1000}
{"do":"type","name":"Message","role":"multiline_text_input","text":"Collect fifth batch."}
{"do":"click","contains":"Send","role":"button","comment":"turn 5 grows again"}
{"do":"wait","contains":"Send","role":"button","settleMs":1000}
{"do":"type","name":"Message","role":"multiline_text_input","text":"Collect sixth batch."}
{"do":"click","contains":"Send","role":"button","comment":"turn 6 triggers summary compaction #2"}
{"do":"wait","contains":"Send","role":"button","settleMs":1000}
{"do":"click","name":"View","role":"button","comment":"the window's View menu"}
{"do":"click","pointer":true,"name":"Analytics","role":"check_box"}
{"do":"wait","valueContains":"6 model calls · peak","role":"label","settleMs":1000}
{"do":"wait","valueContains":"2 compactions (2 summary)","role":"label"}
{"do":"scroll_into_view","valueContains":"Hover a point or marker","role":"label","settleMs":400}
{"do":"scroll_into_view","name":"Call 4","settleMs":600,"comment":"center the Context section so heading, controls, plot and event log all show"}
{"do":"capture","text":"chat-compaction","sidecars":["tree"]}
{"do":"click","name":"Uncompacted","role":"check_box","settleMs":800,"comment":"overlay the uncompacted counterfactual"}
{"do":"capture","text":"chat-compaction-uncompacted"}
{"do":"click","name":"Over time","role":"button","settleMs":800,"comment":"switch X axis to local clock time"}
{"do":"capture","text":"chat-compaction-time"}
```
