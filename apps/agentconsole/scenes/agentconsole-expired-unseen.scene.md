---
type: reference
audience: contributor
status: draft
scene:
  launch: agentconsole
  size: 1440x900
  env:
    BOXER_AGENT_COORDINATORS: "agentconsole"
    BOXER_ATTENTION_OPEN_OWN: "false"
    BOXER_ATTENTION_AWAY_IDLE: "0"
    BOXER_AGENT_REQUEST_TIMEOUT: "6s"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# agentconsole — a request expires before the person looked at it

ADR-0431 §SD11 on the headless host, with the request timeout at six seconds.
Nobody opens the card. The request leaves the queue undecided, and a highlight
in the list says so, until the person dismisses it.

```jsonl trace
{"do": "note", "text": "ADR-0431 SD11: an expiry nobody saw leaves a highlight"}
{"do": "click", "name": "Open operations demo", "role": "button", "whenEnabled": true, "settleMs": 1500}
{"do": "click", "name": "Request grant", "role": "button", "settleMs": 800}
{"do": "wait", "contains": "Your turn", "role": "button"}
{"do": "sleep", "settleMs": 6500, "comment": "past the timeout"}
{"do": "wait", "contains": "Nothing waits on you", "role": "button"}
{"do": "click", "contains": "Nothing waits on you", "role": "button", "settleMs": 500}
{"do": "wait", "valueContains": "expired before you decided", "role": "label"}
{"do": "capture", "text": "agentconsole-expired-unseen"}
{"do": "click", "contains": "Dismiss", "role": "button", "settleMs": 600}
{"do": "capture", "text": "agentconsole-expired-unseen-dismissed"}
```
