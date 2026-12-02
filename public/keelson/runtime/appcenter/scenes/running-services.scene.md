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
{"do":"wait","contains":"Refresh","role":"button","settleMs":500}
{"do":"wait","valueContains":"window(s).","role":"label","comment":"the tab has read"}
{"do":"wait","name":"\ue3d0 Start 1 shown","role":"button","comment":"the service has no run"}
{"do":"capture","text":"appcenter-services","settleMs":500}
{"do":"click","name":"\ue3d0 Start 1 shown","role":"button"}
{"do":"wait","name":"\ue39e Pause 1 shown","role":"button","comment":"the Mount returned and the row reads running"}
{"do":"click","name":"\ue39e Pause 1 shown","role":"button"}
{"do":"wait","name":"\ue3d0 Resume 1 shown","role":"button","comment":"the row reads paused"}
{"do":"capture","text":"appcenter-services-paused","settleMs":500}
{"do":"click","name":"\ue3d0 Resume 1 shown","role":"button"}
{"do":"wait","name":"\ue39e Pause 1 shown","role":"button","comment":"running again"}
{"do":"wait","name":"\ue46c Stop 1 shown","role":"button"}
{"do":"click","name":"\ue46c Stop 1 shown","role":"button"}
{"do":"read","valueContains":"servicedemo","role":"label","pattern":"^Stop (?P<named>servicedemo)\\?$","comment":"the confirmation names the service"}
{"do":"click","name":"\ue46c Stop 1 service","role":"button"}
{"do":"wait","name":"\ue3d0 Start 1 shown","role":"button","comment":"the run unloaded, so a start is offered again"}
{"do":"capture","text":"appcenter-services-stopped","settleMs":500}
```
