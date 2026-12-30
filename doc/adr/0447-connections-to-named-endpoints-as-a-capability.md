---
type: adr
status: proposed
date: 2026-12-30
---

> **Status: proposed — pre-human-review.** Not yet accepted; do not treat as a decision in force.

# ADR-0447: Connections to named endpoints as a capability — the runtime dials, also over SSH

## Context

The remote viewer ([ADR-0445](./0445-watching-a-headless-host-from-a-window.md),
[ADR-0446](./0446-operating-a-headless-host-from-a-window.md)) opens its
connection itself. That was accepted for loopback addresses. It now carries what
a person types and copies, and the hosts worth watching are often on other
machines. The app's own dialling is not declared in its manifest, not recorded,
and limited to this machine.

HTTP has a service for this
([ADR-0262](./0262-http-egress-as-a-keelson-capability.md)): named destinations,
one subject each, transports held by the host. It answers single GET and HEAD
requests, not a connection that stays open in both directions. The audio service
([ADR-0372](./0372-audio-output-for-the-browser-hosts-a-host-provided-sink-and-a-side-lane.md))
has the missing half: the bus checks and records the request, the reply is a
one-use token, and the stream itself never travels on the bus.

The headless host has neither encryption nor a login. The TLS and token of
[ADR-0082](./0082-imzero2-remote-session-auth-tls.md) are not built; the same
record names an SSH tunnel to a loopback bind as a way to production.

## Decision

### SD1 — One subject per endpoint, and a connection for the token

A new service, `streamegress`, answers
`runtime.net.stream.open.<protocol>.<endpoint>`. The protocol says what is spoken
there; the viewer's is `screen`. An app declares the endpoints it uses, or all of
one protocol, so a grant for screens opens nothing else. The bus's publish check
enforces it.

The reply is a refusal with its reason or a one-use token. The app's side of the
package redeems the token in the same process for a `net.Conn`. Only then does
the service dial. The bytes do not travel on the bus.

As with every app in the host's process, this is a rule and not a wall: the code
could still dial. `carrierclient` therefore gets a constructor over an open
connection, and `carrierwatch` takes a function that opens one, so that the
viewer's own code no longer reaches a dialler and the capability analysis can
show that.

### SD2 — Endpoints come from the host's configuration

An endpoint is a name and a URL. Packages register a source per protocol, which
the host resolves once at start from the environment registry
([ADR-0009](./0009-environment-variable-registry.md)). For screens this is
`BOXER_SCREEN_HOSTS`, a list such as:

```text
lab=ssh://lab/127.0.0.1:8089 build=ssh://me@build.example:2222/127.0.0.1:8089
```

| Scheme | Reaches |
| --- | --- |
| `tcp://127.0.0.1:8089` | a loopback address on this machine; any other is refused |
| `ssh://host/127.0.0.1:8089` | the address after the slash, as the SSH host sees it |

The host part of `ssh://` is what a person gives to `ssh`, so a name from their
SSH configuration works, with its user, key and jump hosts. No URL holds a
secret. An endpoint that does not parse stays listed and is refused with the
reason.

One endpoint per protocol is built in, `local`: a port on this machine that the
request names. It keeps what the viewer can do today, including a tunnel that a
person made themselves.

### SD3 — SSH is the installed program, one process per connection

The service runs `ssh -W <address> <host>` and uses the process's input and
output as the connection. That is a forward without a listening port: nothing
else on the machine can connect to it, and it ends with the connection.

The program is declared in `extbin` and called with options that the person's
configuration cannot change:

| Option | Because |
| --- | --- |
| `BatchMode=yes` | nothing can answer a prompt; keys come from the agent or a file without a passphrase |
| `StrictHostKeyChecking=yes` | an unknown host is refused, and a person accepts it once in a terminal |
| `ClearAllForwardings=yes`, `ForwardAgent=no`, `ForwardX11=no`, `PermitLocalCommand=no` | the connection carries one stream and nothing beside it |
| `ControlMaster=no`, `ControlPath=none` | the connection is a process of its own and ends with it, rather than joining a session the person has open |
| `ConnectTimeout`, `ServerAliveInterval`, `ServerAliveCountMax` | a dead network is noticed within the viewer's own 15 seconds |
| `LogLevel=INFO` | the reason of a failure is printed, whatever the configuration says |

A jump host is reached by a second `ssh`, which the first starts without these
options. `ssh` therefore runs in a session without a terminal and with
`SSH_ASKPASS_REQUIRE=never`, so that neither can stop at a prompt.

When `ssh` ends, the last lines it printed become the error of the connection.
The host key and login failures get a sentence of their own that says what to do.
Host names that begin with a dash are refused, and `--` precedes the host.

### SD4 — Every connection is a record

The service keeps a bounded record: the app, its instance, the endpoint, the
stated purpose, start and end, the bytes in each direction, and why it was
refused or ended. It is served as `keelson('streams')`, and the endpoints as
`keelson('stream_endpoints')`. The bus audits the request itself. A row per
connection on the durable trail is deferred.

### SD5 — An endpoint outside the cell is a sink

Endpoints other than loopback join the cell's declaration and so
`keelson('sinks')`
([ADR-0312](./0312-exits-sinks-from-the-cell-boundary-approval-tiers-and-exit-budgets.md)).
An `ssh://` endpoint always counts as outside. The service cannot see what a
person types into a remote screen, so it checks no label of it. It refuses a
request that an agent caused.

### SD6 — The viewer offers names

The address field becomes a choice of the configured hosts and *This machine*,
which takes a port. The state's line names the host. `BOXER_REMOTEVIEW_ADDRESS`
stays, and also takes an endpoint's name. The host connected to last is kept for
the next window, which does not connect by itself. Reconnecting opens a new connection
through the service and so leaves a new record.

A refusal, an unknown or changed host key, a failed login, a forward the
server forbids and a runtime that opens no connections are not tried again by
themselves: a person has to act, and servers lock out who repeats a login.
Everything else is, after a wait that doubles up to ten seconds. It starts over
only after a connection that showed pictures for as long as that.

## Surfaces

| Surface | Change | Moves with it |
| --- | --- | --- |
| `runtime.net.stream.open.<protocol>.<endpoint>` | new subject family | the subject taxonomy, capinspector's classifier and help |
| `streamegress` | new service, registry and client side | hostboot, the service id allowlist |
| `keelson()` tables | `streams`, `stream_endpoints` | introspection host |
| `cell.Declaration` | stream endpoints as sinks | `keelson('sinks')` |
| `carrierclient`, `carrierwatch` | open over a given connection | the scene driver keeps dialling itself |
| `apps/remoteview` | a choice of hosts, a capability | help, scene, environment catalogue |
| `extbin` | `ssh` declared, with an override variable | the list of external programs |

The carrier's wire and the headless host are unchanged.

## Alternatives

- **An SSH client in Go** (`golang.org/x/crypto/ssh`). No program to install and
  one connection for several streams. It reads neither the SSH configuration nor
  jump hosts, and security keys and certificates would need work of our own.
- **`ssh -L` with a local port.** A browser could use the forward too. Every user
  and program of the machine could as well, and the host behind it has no login.
- **`wss://` with a token.** It needs TLS and a login in the headless host or a
  proxy in front of it. It is the way for hosts without SSH access, and becomes a
  third scheme when there is one.
- **A bidirectional verb in `httpegress`.** Its checks are about URLs and its
  records about requests; neither fits a connection of hours.
- **Any address a person types**, as an SSH host too. Quicker for one's own
  machines, but the cell's declaration would no longer list where data can go.

## Consequences

- With SSH access and a headless host that listens on loopback, nothing has to be
  installed or opened on the other machine.
- A new host needs a changed variable and a restart.
- What SSH may do is decided by the person's SSH configuration and by the server.
  A `ProxyCommand` there runs as it does in a terminal.
- A host started by a service manager often has no SSH agent. It needs a key file
  that the SSH configuration names.
- The service knows bytes and times, not whether a viewer had control.

## Deferred

- Ports that listen on this machine, until something besides the viewer needs a
  forward.
- `wss://`, until a host has to be reached without SSH.
- Starting the headless host over the same SSH access, until watching the running
  ones is in use.
- A durable row per connection, until a question needs it that the audited request
  does not answer.

## Verification

- A trial on 2026-12-30 with OpenSSH 10.2 against a small SSH server in Go, both
  on one machine: `ssh -W` was ready after 0.1 s, a round trip of 40 bytes took
  0.17 ms at the median and 1.1 ms at the 99th percentile, and 200 MiB went
  through and back at 463 MiB/s. An unknown host key, a wrong key, a closed port
  behind the server and a missing server each ended it within 0.1 s with a
  message that names the cause.
- Go tests of the service against that server as a fixture: open, both kinds of
  end, each failure and its sentence, a refused endpoint, a request an agent
  caused, a token used twice, and that no `ssh` process is left.
- An integration test in which a window operates a host behind that fixture,
  finds it again after the connection was cut, and stops at a refused login.
- Open: a connection between two machines, with the delay measured as in
  ADR-0446.

## Status

Proposed 2026-12-30; built the same day, except for what *Verification* calls open.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
