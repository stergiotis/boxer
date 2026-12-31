---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1200x1000
  matrix: {themes: [dark, light]}
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# dropdown — a choice of one among many

The dropdowns at the foot of the gallery's selector demo. Each box is found by
its name, which it has whatever it shows. No count is picked at first, so
*Order* is greyed; the captures hold the pointer on it and on the option that
cannot be taken, to show that the hover gives the reason. The open list shows
the current option by its fill. A second click on the current option is not a
change, which the count beside the box says. The options are clicked with the
pointer: a click through the accessibility tree picks one but leaves the list
open.

```jsonl trace
{"do":"wait","role":"text_input","comment":"the gallery's filter box is the only text input while every demo is folded"}
{"do":"type","role":"text_input","text":"selector"}
{"do":"wait","contains":" selector","settleMs":400}
{"do":"click","contains":" selector","nth":0}
{"do":"wait","name":"Rows","value":"Pick a count","role":"combo_box","settleMs":600}
{"do":"scroll_into_view","name":"Order","role":"combo_box","settleMs":500}
{"do":"hover","name":"Order","role":"combo_box"}
{"do":"capture","text":"dropdown-greyed","sidecars":["tree"],"settleMs":900}
{"do":"click","name":"Rows","role":"combo_box","settleMs":500}
{"do":"hover","name":"1000 rows","role":"button"}
{"do":"capture","text":"dropdown-option-greyed","sidecars":["tree"],"settleMs":900}
{"do":"click","name":"50 rows","role":"button","pointer":true,"settleMs":500}
{"do":"wait","name":"Rows","value":"50 rows","role":"combo_box"}
{"do":"wait","value":"changed: 1","role":"label"}
{"do":"click","name":"Rows","role":"combo_box","settleMs":500}
{"do":"capture","text":"dropdown-current","sidecars":["tree"],"settleMs":500}
{"do":"click","name":"50 rows","role":"button","pointer":true,"settleMs":500}
{"do":"wait","value":"changed: 1","role":"label"}
{"do":"click","name":"density","role":"combo_box","settleMs":500}
{"do":"click","name":"Roomy","role":"button","nth":1,"pointer":true,"settleMs":500}
{"do":"wait","name":"density","value":"Roomy","role":"combo_box"}
{"do":"click","name":"Order","role":"combo_box","settleMs":500}
{"do":"click","name":"Newest first","role":"button","pointer":true,"settleMs":500}
{"do":"wait","name":"Order","value":"Newest first","role":"combo_box"}
```
