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

# agentconsole — a request expires while its card is open

ADR-0324 §SD2 on the headless host, with the request timeout at six
seconds. The person has the card open and has not decided when the request
expires. The card stays, disabled, and says so; its cross takes it away.

```jsonl trace
{"do": "note", "text": "ADR-0324 SD2: an open card says why its item went"}
{"do": "click", "name": "Open operations demo", "role": "button", "whenEnabled": true, "settleMs": 1500}
{"do": "click", "name": "Request grant", "role": "button", "settleMs": 800}
{"do": "wait", "contains": "Your turn", "role": "button"}
{"do": "key", "text": "F8", "comment": "its card"}
{"do": "wait", "name": "Approve", "role": "button"}
{"do": "capture", "text": "agentconsole-request-expires-open"}
{"do": "sleep", "settleMs": 6500, "comment": "past the timeout"}
{"do": "wait", "valueContains": "This expired before you decided", "role": "label"}
{"do": "wait", "contains": "No longer waiting", "role": "window"}
{"do": "wait", "contains": "Nothing waits on you", "role": "button", "comment": "the queue does not count it"}
{"do": "capture", "text": "agentconsole-request-expires"}
{"do": "click", "id": 5293837280446062759, "settleMs": 600, "comment": "the card's cross"}
```
