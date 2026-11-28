---
type: how-to
audience: engineer writing an app or a service
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# How to let an app or a service tell a conversation something happened

This recipe makes an app, windowed or headless, send a notification that a
chat conversation hears without having asked:
[ADR-0411](../adr/0411-notifications-an-app-a-task-holds-tells-the-harness-unasked-as-labelled-data-under-the-grant.md)
(proposed). It does not cover answering a question the model asked, which is
an operation ([ADR-0269](../adr/0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)),
or long work a call started, which is an `Async` command
([ADR-0358](../adr/0358-asynchronous-operations-a-pending-outcome-and-a-turn-a-completion-wakes.md)).

## When to use this recipe

Something happens in the app that a conversation working with it should
learn of — a job finished, a sync brought new rows, a threshold was passed —
and nobody is waiting on a call for it. A service has no frame, so it cannot
settle a call; a notification needs none.

## Prerequisites

- The app registers with `app.RegisterFactory`; a service declares
  `Surface: app.SurfaceHeadless` and runs under the service host
  ([ADR-0352](../adr/0352-services-headless-apps-a-service-host-runs-at-boot-under-a-predicate-composed-with-the-launch-limit.md)).
- A chat conversation that holds a task (Apps on).

## Steps

1. **Declare the notification on the manifest, with the capability.** The
   payload is a struct; the host decodes every notification against it and
   the model reads it as JSON.

   ```go
   type Milestone struct{ Ticks uint64 }

   var manifest = app.Manifest{
       // …
       Caps: agent.NotifyCaps("tell a listening conversation about milestones"),
       Notifications: []app.NotificationSpec{{Name: "milestone", Version: 1,
           Summary: "the count passed a milestone", Payload: reflect.TypeFor[Milestone](), Wakes: true}},
   }
   ```

   Set `Untrusted` when the payload carries text someone outside could have
   written, `Coalesce` when only the latest matters, and leave `Wakes` off
   when the news can wait for the person's next message.

2. **Send it from your own goroutine.** Not from `Frame`: the call waits for
   the host's answer.

   ```go
   n := agent.NewNotifier(ctx.Bus())
   res, err := n.Notify(c, agent.Notification{Name: "milestone", Payload: Milestone{Ticks: count}})
   ```

   `res.Delivered` is how many conversations heard it; with none,
   `res.Reason` says that nobody listens, the same sentence whether a
   conversation exists or not.

3. **Let the conversation ask for it.** A conversation hears the app only
   when its grant names `notify:<app id>`. The model learns the destination
   from `describe_app` and asks for it in `request_access`; the person
   approves it in the same dialog as the windows. A chatlet that wants it
   says so in its prompt, and its `reach` must be `host` or wider. A windowed
   app is heard only from a window the task holds.

[apps/servicedemo](../../apps/servicedemo/servicedemo.go) does all three in a
few lines.

## Verification

- `keelson('agent_actions')` has a row per notification, decision `notify`,
  phase `delivered`, `coalesced` or `refused`, with the reason.
- In the conversation, the arrival is a `notified` entry in
  `keelson('agent_run_entries')`; the model reads it in a note at its next
  round, and a notification declared to wake starts a turn whose line says
  an app sent a notification.

## Troubleshooting

- **Symptom:** `res.Reason` is "no task hears this app's notifications".
  **Cause:** no conversation's grant names `notify:<app id>`, or, for a
  window, the task does not hold that window.
  **Fix:** ask for the destination in `request_access`, or share the window.
- **Symptom:** a refusal names the minute or the unread queue.
  **Cause:** `BOXER_AGENT_NOTIFY_RATE` or `BOXER_AGENT_NOTIFY_QUEUE`.
  **Fix:** send less often, or declare `Coalesce` for news where only the
  latest matters.
- **Symptom:** `res.Reason` says the host could not announce the
  notification now.
  **Cause:** the dispatcher's event queue was full; nothing was delivered.
  **Fix:** send it again a little later.
- **Symptom:** the call is refused as made from the render goroutine.
  **Fix:** send from a goroutine of your own.
