---
type: reference
audience: contributor
status: draft
scene:
  launch: agentconsole
  size: 1900x1000
  env:
    BOXER_AGENT_TEST_GRANTS: "true"
    BOXER_MDEDIT_DOC: "# Coastal survey notes\n\nThe crew logged **three** stations along the north shore.\n\n## Method\n\nLower the probe slowly.\n\nWait for the value to settle.\n"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# An agent suggests a change to the document

The question an agent's `propose_edit` puts to the writer: what is suggested,
the lines accepting would replace, the answers, and the text as it will read.
Accept puts it in through the source pane, so Ctrl+Z there takes it back. The
revision in the call is the hash of the document the scene seeds.

```jsonl trace
{"do":"click","value":"Operations demo","role":"combo_box","whenEnabled":true,"settleMs":400}
{"do":"click","contains":"mdedit","role":"button","settleMs":300}
{"do":"key","text":"Escape","settleMs":300}
{"do":"click","name":"Open a window","role":"button","settleMs":2500}
{"do":"click","name":"Request grant","role":"button"}
{"do":"wait","valueContains":"grant task-","role":"label"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"get_proposal"}
{"do":"click","name":"Call","role":"button","comment":"a write starts from a read of what it writes"}
{"do":"wait","valueContains":"k1 · get_proposal · completed","role":"label","settleMs":400}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"get_document"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{}"}
{"do":"click","name":"Call","role":"button"}
{"do":"wait","valueContains":"k2 · get_document · completed","role":"label","settleMs":600}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"propose_edit"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{\"title\": \"Make the steps a list\", \"revision\": \"df36d1f55d808e52\", \"start\": \"94\", \"stop\": \"148\", \"replacement\": \"1. Lower the probe slowly.\\n2. Wait for the value to settle.\"}"}
{"do":"click","name":"Call","role":"button"}
{"do":"wait","valueContains":"k3 · propose_edit · rendered","role":"label","settleMs":600}
{"do":"wait","value":"An agent suggests: Make the steps a list","role":"label"}
{"do":"wait","valueContains":"Accept replaces lines 7 to 9 with the text below.","role":"label"}
{"do":"capture","text":"proposal","sidecars":["svg","tree"]}
{"do":"click","contains":"Accept","role":"button","settleMs":800}
{"do":"wait","valueContains":"accepted: Make the steps a list","role":"label"}
{"do":"wait","role":"multiline_text_input","valueContains":"slowly.\n2. Wait"}
{"do":"capture","text":"proposal-accepted","sidecars":["svg","tree"]}
{"do":"key","text":"Z","modifiers":18,"settleMs":600,"comment":"the source has the focus; its undo takes the change back"}
{"do":"wait","role":"multiline_text_input","valueContains":"Lower the probe slowly.\n\nWait for"}
```
