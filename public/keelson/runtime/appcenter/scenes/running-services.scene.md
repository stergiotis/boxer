---
type: reference
audience: contributor
status: draft
scene:
  launch: "subject_alias = 'appcenter'"
  size: 1600x1000
  requires: [clickhouse]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# appcenter — services on the Running tab

The services panel of the Running tab (ADR-0414): the host's
headless apps under the windows, and the four actions on those the filter
shows. No service predicate is set, so no service runs at boot, and the
tick service is the one headless app this binary registers, so the panel
lists it alone. The scene starts it, pauses and resumes it, and stops it;
Stop asks first and names the service. Each button is a gesture of the
app center's command of the same name, so the same steps are what a task
proposes through `start_service`, `pause_service`, `resume_service` and
`stop_service`.

A button names how many of the shown services its action applies to, and
that count comes from the tab's last read of `keelson('services')`. So each
`wait` on a button's name also asserts the state the step before it left:
Pause counts a running service, Resume a paused one, and Start one with no
run.

```jsonl trace
{"do":"wait","valueContains":"window shown","role":"label","settleMs":500,"comment":"the tab has read"}
{"do":"click","name":"Tick service","role":"button"}
{"do":"wait","value":"It has not run in this process. A start, or a window that needs it, runs it.","role":"label"}
{"do":"capture","text":"appcenter-services","settleMs":500,"sidecars":["svg","tree"]}
{"do":"click","name":"Start service","role":"button"}
{"do":"wait","name":"Pause service","role":"button","comment":"the Mount returned and the service reads running"}
{"do":"read","valueContains":"start asked for","role":"label","pattern":"^Running for .*: (?P<why>start asked for)\\.$"}
{"do":"click","name":"Pause service","role":"button","whenEnabled":true}
{"do":"wait","name":"Resume service","role":"button"}
{"do":"capture","text":"appcenter-services-paused","settleMs":500}
{"do":"click","name":"Resume service","role":"button","whenEnabled":true}
{"do":"wait","name":"Pause service","role":"button","comment":"running again"}
{"do":"click","name":"Stop service…","role":"button","whenEnabled":true}
{"do":"wait","value":"Stop 1 service?","role":"label"}
{"do":"wait","value":"Tick service","role":"label","nth":0,"comment":"the question names the service"}
{"do":"capture","text":"appcenter-services-stop","settleMs":500}
{"do":"click","name":"Stop 1 service","role":"button"}
{"do":"wait","name":"Start service","role":"button","comment":"the run unloaded, so a start is offered again"}
{"do":"capture","text":"appcenter-services-stopped","settleMs":500}
```
