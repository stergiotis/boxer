---
type: reference
audience: contributor
status: draft
scene:
  launch: agentconsole
  size: 1900x900
  requires: [clickhouse]
  env:
    BOXER_AGENT_TEST_GRANTS: "true"
    BOXER_AGENTCONSOLE_DESTINATIONS: "keelson:apps"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# agentconsole — play's Diagnostics pane, read by an agent

ADR-0270's update of 2026-10-04 on the headless host. The console opens
play under a test grant and reads `get_diagnostics` three times: over a
statement boxer's grammar does not parse, which never reaches ClickHouse —
nothing shows it is a plain read — so the report is boxer's own parse error
and the refusal; over a statement that parses and ran, which
reports its class and split; and after a run the server failed, which
reports the run's full error.

```jsonl trace
{"do":"note","text":"ADR-0270: get_diagnostics, the Diagnostics pane for an agent"}
{"do":"click","value":"Operations demo","role":"combo_box","whenEnabled":true,"settleMs":400,"comment":"the choice of app; a window's first frame reports its controls disabled"}
{"do":"click","name":"SQL playground","role":"button","settleMs":300}
{"do":"key","text":"Escape","settleMs":300,"comment":"an accessibility click leaves the popup open"}
{"do":"click","name":"Open a window","role":"button","settleMs":2500}
{"do":"click","name":"Request grant","role":"button"}
{"do":"wait","valueContains":"grant task-","role":"label"}
{"do":"click","name":"Call","role":"button","comment":"k1: get_state, the read a write starts from"}
{"do":"wait","valueContains":"k1 · get_state · completed","role":"label"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"set_sql"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{\"sql\":\"SELECT count( FROM keelson('apps')\"}"}
{"do":"click","name":"Call","role":"button","comment":"k2: a statement that does not parse"}
{"do":"wait","valueContains":"k2 · set_sql · rendered","role":"label","settleMs":2500,"comment":"the editor settles and ClickHouse is asked"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"get_diagnostics"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{}"}
{"do":"click","name":"Call","role":"button","comment":"k3"}
{"do":"wait","valueContains":"k3 · get_diagnostics · completed","role":"label"}
{"do":"wait","valueContains":"\"status\": \"unverified\"","role":"label","nth":0,"comment":"the probe was refused, so ClickHouse gave no verdict"}
{"do":"wait","valueContains":"no viable alternative","role":"label","nth":0,"comment":"boxer's parse error, with its position"}
{"do":"capture","text":"agentconsole-diagnostics-unparsed"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"set_sql"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{\"sql\":\"SELECT id FROM keelson('apps') ORDER BY id LIMIT 3\"}"}
{"do":"click","name":"Call","role":"button","comment":"k4"}
{"do":"wait","valueContains":"k4 · set_sql · rendered","role":"label"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"run"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{}"}
{"do":"click","name":"Call","role":"button","comment":"k5"}
{"do":"wait","valueContains":"k5 · run · completed","role":"label","settleMs":2000}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"get_diagnostics"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{}"}
{"do":"click","name":"Call","role":"button","comment":"k6"}
{"do":"wait","valueContains":"k6 · get_diagnostics · completed","role":"label"}
{"do":"wait","valueContains":"\"status\": \"parses\"","role":"label","nth":0}
{"do":"wait","valueContains":"\"class\": \"read\"","role":"label","nth":0}
{"do":"wait","valueContains":"split into","role":"label","nth":0,"comment":"the query graph of the run"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"set_sql"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{\"sql\":\"SELECT no_such_column FROM keelson('apps')\"}"}
{"do":"click","name":"Call","role":"button","comment":"k7: a statement that parses and fails on the server"}
{"do":"wait","valueContains":"k7 · set_sql · rendered","role":"label"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"run"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{}"}
{"do":"click","name":"Call","role":"button","comment":"k8"}
{"do":"wait","valueContains":"k8 · run · completed","role":"label","settleMs":2000}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"get_diagnostics"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{}"}
{"do":"click","name":"Call","role":"button","comment":"k9"}
{"do":"wait","valueContains":"k9 · get_diagnostics · completed","role":"label"}
{"do":"wait","valueContains":"\"last_run_error\": true","role":"label","nth":0,"comment":"the run failed, and its full error is read"}
{"do":"wait","valueContains":"no_such_column","role":"label","nth":0}
{"do":"capture","text":"agentconsole-diagnostics-run-error"}
```
