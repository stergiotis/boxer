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

# agentconsole — an agent's run in play, under the grant

ADR-0270 on the headless host. The console opens play, takes a test grant
whose only destination is `keelson:apps`, replaces play's buffer, runs it and
describes the result. A second buffer reads `keelson('windows')`, which the
grant does not list: the run is refused when it is asked for, naming the
destination the grant would have to list, and nothing is sent. The
mounted query machine then reports the shown result as stale, and the
reference queries list the vocabulary's client functions and the snippets
about memberships.

Between the two, the person presses play's Run. The button goes through the
same `run` handler as the agent's call (ADR-0270 §SD6), so the change is
logged with the person as writer. The task read the result, so its next
command is refused as paused until a turn reports the person's run. The
turn does not refresh what the task read, so it reads again before writing.

```jsonl trace
{"do":"note","text":"ADR-0270: play's catalog, and the agent limits on a run"}
{"do":"click","value":"Operations demo","role":"combo_box","whenEnabled":true,"settleMs":400,"comment":"the choice of app; a window's first frame reports its controls disabled"}
{"do":"click","name":"SQL playground","role":"button","settleMs":300}
{"do":"key","text":"Escape","settleMs":300,"comment":"an accessibility click leaves the popup open"}
{"do":"click","name":"Open a window","role":"button","settleMs":2500}
{"do":"read","valueContains":"opened window","role":"label","pattern":"opened window (?P<play>\\d+)"}
{"do":"click","name":"Request grant","role":"button"}
{"do":"wait","valueContains":"grant task-","role":"label"}
{"do":"click","name":"Call","role":"button","comment":"k1: get_state, the read a write starts from"}
{"do":"wait","valueContains":"k1 · get_state · completed","role":"label"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"set_sql"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{\"sql\":\"SELECT id FROM keelson('apps') ORDER BY id LIMIT 3\"}"}
{"do":"click","name":"Call","role":"button","comment":"k2: the buffer, replaced before play draws"}
{"do":"wait","valueContains":"k2 · set_sql · rendered","role":"label"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"run"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{}"}
{"do":"click","name":"Call","role":"button","comment":"k3: the run, under the agent limits"}
{"do":"wait","valueContains":"k3 · run · completed","role":"label","settleMs":2000}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"describe_result"}
{"do":"click","name":"Call","role":"button","comment":"k4: the result"}
{"do":"read","valueContains":"\"columns\"","role":"label","pattern":"\"rows\": \"(?P<rows>\\d+)\""}
{"do":"expect","of":"rows","eq":3}
{"do":"capture","text":"agentconsole-play"}
{"do":"click","name":"Run","role":"button","settleMs":1500,"comment":"the person's Run, through the catalog's run handler"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"set_sql"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{\"sql\":\"SELECT * FROM keelson('windows')\"}"}
{"do":"click","name":"Call","role":"button","comment":"k5: refused, the person changed what the task read"}
{"do":"wait","valueContains":"k5 · set_sql · refused · paused: person changed result","role":"label"}
{"do":"click","name":"Start a turn","role":"button","comment":"the turn reports the person's run and lifts the pause"}
{"do":"wait","valueContains":"person changed result in window","role":"label"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"get_state"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{}"}
{"do":"click","name":"Call","role":"button","comment":"k6: a turn reports changes and does not refresh what the task read, so the task reads again"}
{"do":"wait","valueContains":"k6 · get_state · completed","role":"label"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"set_sql"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{\"sql\":\"SELECT * FROM keelson('windows')\"}"}
{"do":"click","name":"Call","role":"button","comment":"k7: a table the grant does not list"}
{"do":"wait","valueContains":"k7 · set_sql · rendered","role":"label"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"run"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{}"}
{"do":"click","name":"Call","role":"button","comment":"k8"}
{"do":"wait","valueContains":"k8 · run · refused","role":"label","settleMs":1500,"comment":"refused when asked for, before anything is sent"}
{"do":"wait","valueContains":"agent limit: the grant does not list keelson:windows","role":"label","nth":0,"comment":"the refusal names the destination"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"query_state"}
{"do":"click","name":"Call","role":"button","comment":"k9: the result's lifecycle, as the mounted machine reports it"}
{"do":"wait","valueContains":"k9 · query_state · completed","role":"label"}
{"do":"wait","valueContains":"\"current\": \"rows (stale)\"","role":"label","nth":0,"comment":"the buffer moved since the run"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"list_functions"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{\"where\":\"client\"}"}
{"do":"click","name":"Call","role":"button","comment":"k10: the vocabulary the host wired"}
{"do":"wait","valueContains":"k10 · list_functions · completed","role":"label"}
{"do":"wait","valueContains":"\"where\": \"client\"","role":"label","nth":0}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"list_snippets"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{\"search\":\"memberships\"}"}
{"do":"click","name":"Call","role":"button","comment":"k11: snippets found by words"}
{"do":"wait","valueContains":"k11 · list_snippets · completed","role":"label"}
{"do":"wait","valueContains":"\"library\": \"snippets\"","role":"label","nth":0}
{"do":"capture","text":"agentconsole-play-limit"}
```
