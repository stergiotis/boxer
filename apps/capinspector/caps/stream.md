---
type: explanation
audience: contributors
status: draft
---

> **Status: draft — pre-human-review.** Rendered by the capability
> inspector for the stream cap.

# stream — connections to named endpoints

[ADR-0447](../../../doc/adr/0447-connections-to-named-endpoints-as-a-capability.md)
makes a connection that stays open in both directions a declared capability.
The remote viewer uses it to reach the hosts it shows.

An endpoint is a name for an address. The deployment lists the endpoints of a
protocol, and a package registers where that list is read. An app declares one
endpoint, or every endpoint of a protocol:

```go
Caps: streamegress.ProtocolCaps("screen", "remoteview: watch and operate a chosen host"),

c, err := streamegress.Open(ctx, bus, "screen", "lab", streamegress.Request{Purpose: "watch"})
```

## Subjects and services

- **Subjects.** `runtime.net.stream.open.<protocol>.<endpoint>`,
  request/reply. The reply is a one-use token, or a refusal with its reason.
  `Open` redeems the token in this process for a `net.Conn`; the bytes do not
  travel on the bus.
- **Backends.** One service, under the id `runtime.stream`. An endpoint is
  `tcp://` on this machine or `ssh://host/address`, for which the service runs
  the installed `ssh`, one process per connection and without a listening port.

## What guards it

- **The grant names the protocol and the endpoint.** The bus refuses what the
  app did not declare, and an app cannot add an endpoint.
- **Without SSH, this machine only.** A `tcp://` address elsewhere is refused.
- **SSH asks nobody.** An unknown host key ends the connection, and so does a
  key that needs a passphrase nobody can type.
- **An agent's work** opens no connection.

What a person types into the other side is not checked: the service carries
bytes and does not read them.

## Where the connections are read

- `keelson('stream_endpoints')` — every endpoint any app could name: address,
  whether it is on this machine, and why it cannot be used if it cannot.
- `keelson('streams')` — every connection asked for: app, endpoint, purpose,
  when it opened and ended, bytes each way, and why it was refused or ended.
