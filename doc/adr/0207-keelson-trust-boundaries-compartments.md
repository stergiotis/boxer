---
type: adr
status: proposed
date: 2026-08-27
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0207: Trust boundaries for keelson apps — a compartment per boundary, a KVM guest per compartment, a trusted compositor on the seat

## Context

[ADR-0026](./0026-app-runtime-and-capability-subjects.md) built the keelson app
runtime on a *hygiene, not security* threat model. First-party Go apps compile
into one host process, capabilities are subject filters checked on an in-process
message bus, and a lint-time transitive-import check (`capslock`) flags
undeclared OS access. Its Alternatives section rejected process isolation (O4)
with an explicit trigger: revisit if a future requirement introduces untrusted
or mutually isolated apps.

This proposal explores that requirement. Each app belongs to a trust boundary,
analogous to a web browser's site boundary, and apps in different boundaries are
isolated from one another by hardware virtualization on a workstation.

### What the browser analogy contributes

A web browser isolates *sites*, not individual pages. Pages from the same site
share one renderer process, while a boundary runs between sites. A trusted
browser process owns the window, draws chrome that pages cannot paint over,
brokers host resources, and delivers input only to the focused renderer.

Linux browsers enforce that boundary with a sandboxed process on a shared kernel
(user namespaces and seccomp-bpf). They accept kernel privilege escalation as
out of scope and rely on process separation against transient-execution leaks.
Two of the browser's design rules transfer directly here: grouping apps per
trust boundary, and placing window chrome, brokers, and input routing in a
trusted host. The third rule changes: enforcing the boundary requires separating
kernels as well as processes.

### Isolation tiers on a Linux workstation

Workstation isolation mechanisms fall into three tiers based on what stays
shared across the boundary:

- **Software fault isolation** (WebAssembly runtimes such as Wasmtime or wazero,
  or Firefox's RLBox): bounds memory inside one shared process and kernel.
  Transient-execution mitigations are partial or expensive, and hardware side
  channels remain shared across cores.
- **Sandboxed processes on a shared kernel** (user namespaces, seccomp-bpf, and
  Landlock, as in Chromium, bubblewrap, and Flatpak portals): confines bugs in
  user space while sharing the host kernel. A kernel bug crosses the boundary,
  and hardware side channels stay open. Browsers stop at this tier because one
  VM per website exceeds desktop memory and latency budgets (Microsoft
  deprecated Hyper-V Application Guard for Edge in 2023 on the same grounds).
- **Hardware virtualization** (one KVM microVM per trust boundary, such as
  Firecracker, Cloud Hypervisor, QEMU `microvm`, or crosvm): gives each boundary
  its own kernel behind a minimal virtio device model (network, block, and
  vsock), with the VMM itself jailed under seccomp. Cold start and per-guest
  memory are higher than for processes; snapshot restore cuts startup time
  (with a restore-once constraint for guest entropy). gVisor falls between
  process sandboxing and VMs as a user-space kernel, and explicitly excludes
  hardware side channels. Between KVM guests, transient-execution hardening is a
  host deployment choice (core scheduling or disabling SMT, plus L1D flush on VM
  entry). Confidential computing (SEV-SNP, TDX, CCA) protects guests *from* the
  host and adds cost without benefit when a trusted seat compositor must read
  every guest framebuffer.

Two existing systems illustrate desktop design at the VM tier:

- **Qubes OS** runs one VM per trust domain under Xen. A trusted GUI domain
  composites shared guest framebuffers, draws unspoofable coloured frames and
  title prefixes, routes input only to the focused domain, restricts clipboard
  transfers to a one-shot global buffer, and gates cross-domain RPC behind a
  host allow/deny/ask policy (`qrexec`). Guests render on the CPU to avoid
  sharing a GPU.
- **ChromeOS (`crosvm`)** shares GPU acceleration across VMs via virtio-gpu
  (Venus) and a cross-domain Wayland proxy, which exposes the host Vulkan stack
  as shared attack territory.

Systems at this tier converge on four rules: untrusted guests produce pixels, a
trusted compositor owns frames and focus, guest-to-compositor messages are the
critical parser boundary, and files and clipboards cross only through explicit,
policy-gated RPC.

### Existing building blocks in boxer

Most of the architecture below composes components already present in the tree:

- **Process-separated renderer:** one Go host drives one Rust UI renderer over
  a lock-step per-frame opcode stream (`FFFI2`) on pipes. Headless hosts ship
  CPU-rasterized pixels ([ADR-0024](./0024-imzero2-remote-access-browser-viewer.md),
  [ADR-0205](./0205-imzero2-cpu-rasterized-pixel-host.md)) or tessellated draw
  meshes ([ADR-0128](./0128-imzero2-mesh-draw-stream-codec-lane.md)) over a
  WebSocket and accept input back. Go app code is unaware of which host loop
  drives it ([ARCHITECTURE §1.1](../ARCHITECTURE.md#11-what-a-mode-is-made-of)).
- **Bootable guest image:** [ADR-0206](./0206-gokrazy-appliance-image.md) builds
  bootable gokrazy appliance images containing the Go host and the
  `headless_soft` Rust renderer and boots them under QEMU. Its `boxer-soft-play`
  variant (§SD6) bundles `clickhouse-local` and queries an *external* ClickHouse
  server over HTTP; an in-guest ClickHouse server variant is new work.
- **Server-enforced bus authorization:** `natsbus` delegates subject
  authorization to an external NATS server ([ADR-0026 §SD4](./0026-app-runtime-and-capability-subjects.md)),
  though per-app NKey/JWT provisioning has not been built.
- **Trusted file picker (Powerbox):** [ADR-0026 §SD7](./0026-app-runtime-and-capability-subjects.md)
  mediates file access through `runtime.fs.dialog.*` and dynamic per-file
  `runtime.fs.handle.{uuid}.>` grants over the bus, with standing handle grants
  removed on 2026-08-08.
- **Compositor design and input model:** [ADR-0087](./0087-imzero2-client-compositor-compartmentalization.md)
  established the Multiple Independent Levels of Security (MILS) split for the
  browser client: backends enforce isolation, trusted chrome lives outside the
  app pixel rect, and clipboard defaults to isolation. ADR-0087 deferred the
  build behind a §SD7 gate on security bar and host choice, while
  [ADR-0086](./0086-imzero2-active-passive-viewers-and-roster.md) defines the
  one-active / N-passive input model per backend.
- **Launch and clipboard brokers:** `runtime.windowhost.open`
  ([ADR-0135](./0135-app-launch-requests.md)) is an audited request/reply launch
  subject, and `clipboardbroker` mediates clipboard access in-process.
- **Derived sensitivity labels:** [ADR-0145 §SD3](./0145-sealed-app-data.md)
  derives run labels from host policy instead of letting apps declare their own.

Five gaps remain: a formal trust-boundary object, a native compositor accepting
multiple frame sources, a non-WebSocket frame transport (vsock or socketpair),
per-boundary NATS account provisioning, and an explicit statement of what a
compromised compartment can reach.

## Design space (QOC)

**Question.** How does a keelson app acquire a trust boundary, and what enforces
it?

**Options.**

- **O1 (One process, labelled compartments):** keep ADR-0026's single host,
  group apps into named compartments, and display the name in chrome with no
  enforcement.
- **O2 (One sandboxed host process per compartment on a shared kernel):** run
  one keelson host (Go + Rust) per compartment under user namespaces,
  seccomp-bpf, and Landlock; a trusted compositor on the seat composites their
  output.
- **O3 (One KVM guest per compartment, trusted compositor on the seat; chosen):**
  boot one keelson host per compartment from an ADR-0206 appliance image inside
  a KVM microVM. Frames, input, bus traffic, and file bytes cross over virtio to
  the same trusted compositor as O2.
- **O4 (One WebAssembly guest per app inside one host):** compile each app to
  Wasm under wazero with capabilities as host imports, matching the prospective
  sandbox mentioned in [ADR-0077](./0077-keelson-browser-wasm-execution.md).
- **O5 (Remote backends only):** keep [ADR-0087](./0087-imzero2-client-compositor-compartmentalization.md)
  as written, where each boundary is a separate physical or remote machine
  composed in the browser viewer.

**Criteria.**

- **C1 (Boundary strength):** what an app with full control of its compartment
  can reach (another compartment's memory, kernel, pixels, input, data, or side
  channels).
- **C2 (Trusted computing base):** size of the trusted side and especially the
  parser code exposed to untrusted input from a compartment.
- **C3 (Reuse):** how much of the existing stack (appliance image, renderers,
  frame lanes, bus, brokers, compositor rules) the design reuses intact.
- **C4 (Per-compartment cost):** RAM, startup latency, and per-frame CPU, and
  whether those numbers can be measured before committing to a full build.
- **C5 (Deployment uniformity):** whether a local VM compartment, a remote
  machine, and a lighter local fallback speak one protocol.
- **C6 (GUI fidelity):** crisp text at the seat's display scale and low
  input-to-photon latency.
- **C7 (Honesty of the security claim):** avoiding overstated isolation claims
  (ADR-0026 C7, ADR-0087 C1).

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 (labels) | O2 (process) | O3 (KVM guest) | O4 (wasm) | O5 (remote only) |
|----|-------------|--------------|----------------|-----------|------------------|
| C1 | −−          | +            | ++             | −         | ++               |
| C2 | ~           | +            | +              | −         | +                |
| C3 | ++          | +            | ++             | −−        | +                |
| C4 | ++          | +            | −              | ~         | −−               |
| C5 | −           | ++           | ++             | −         | −                |
| C6 | ++          | +            | +              | ~         | −                |
| C7 | −−          | +            | ++             | −         | ++               |

O1 is pure isolation theatre (ADR-0087 §SD1). O4 bounds memory only, leaves
side channels unaddressed, and pays the Go-on-Wasm overhead recorded in
ADR-0077 §Negative for every app. O5 offers separate hardware but solves only
remote setups and provides no local workstation boundary. O2 and O3 share one
compositor, protocol, and broker set, differing only in whether the kernel is
shared. Because the requirement asks for kernel-level separation, O3 is the
primary target while O2 stays as a named fallback tier (§SD9).

## Decision

We will introduce **compartments** as keelson's unit of trust. Each compartment
is a keelson host behind a transport boundary. On a workstation seat, a
compartment runs inside a **KVM microVM** booted from an ADR-0206 appliance
image, while a **trusted compositor** on the seat owns the display, chrome,
focus, and cross-boundary brokers. Inside each compartment, ADR-0026's
in-process model stays unchanged. Between compartments, the hypervisor enforces
separation.

### Subsidiary design decisions

- **SD1 — The unit is the compartment; apps do not choose theirs.** Each
  compartment is defined solely by host policy: a name, frame colour, app-ID
  patterns, image variant, data backend (§SD8), NATS account (§SD5), and
  isolation tier (§SD9). Policy lives with the compositor and never in
  `Manifest`, preventing apps from declaring their own trust level (following
  the derived-label rule of ADR-0145 §SD3). Unmatched apps either launch in a
  policy-designated default compartment or are refused. Inside one compartment,
  apps share one `windowhost`, one in-process bus, one `boxer.facts` store, and
  ADR-0026's hygiene model, just as pages of one site share a browser renderer.

- **SD2 — A compartment is a keelson host behind a transport.** Each guest boots
  an ADR-0206 image carrying the Go host and the `headless_soft` Rust renderer
  (plus a ClickHouse server when §SD8 places durable data inside the guest). On
  a workstation seat, the transport is virtio (vsock, or virtio-net over a
  host-only link). Across machines, the transport is the network (ADR-0087's
  remote topology). Under the §SD9 process fallback, it is a Unix socketpair.
  The guest sees the same protocol in all three cases. Only the channels in
  §SD3–§SD7 cross the boundary; guests get no host filesystem mount, no direct
  display access, and no host network access outside compositor services.

- **SD3 — Pixels cross the boundary; FFFI2 never does.** The `FFFI2` opcode
  stream drives a full egui interpreter in the receiver, allocates arbitrary
  viewport rects, and includes host-path opcodes (such as ADR-0056 §SD14's CA
  bundle path). Accepting `FFFI2` from a guest would let untrusted code drive
  the trusted compositor UI. Instead, the guest rasterizes at the display scale
  announced by the compositor and sends **BGRA damage rectangles**. The
  compositor parses only a rectangle header and blits pixels clipped strictly to
  the compartment window. The mesh draw-stream lane (ADR-0128) is a deferred
  upgrade for crisp high-DPI text at low idle bandwidth, admitted only once its
  wire decoder is bounded and fuzzed against adversarial input. The video lane
  (ADR-0024) is excluded on a local seat because a video codec adds a large
  parser and unnecessary local encoding CPU.

- **SD4 — The compositor is the seat's keelson host, and it is trusted.** The
  seat runs a standard desktop keelson host (Go host + Rust desktop renderer).
  Each compartment appears as a **compartment window**. `windowhost` draws the
  trusted chrome (colour and compartment name outside the pixel rect, per
  ADR-0087 §SD3). The Go host owns policy, focus, and input routing (one active
  compartment receives input while others remain passive, per ADR-0086). Guest
  frame rectangles enter the Rust renderer directly over the transport as a
  texture without round-tripping through Go or `FFFI2`. The trusted computing
  base consists of the host OS, KVM and the VMM, the seat keelson host and
  renderer, the NATS server, and the host-side brokers. This mirrors Qubes OS's
  GUI domain and implements ADR-0087's controlled client host natively; the
  browser viewer stays a remote presentation client with no added isolation
  claim.

- **SD5 — The bus crosses as NATS accounts, one per compartment.**
  [ADR-0026 §SD4](./0026-app-runtime-and-capability-subjects.md) chose an
  external NATS server with per-app NKey/JWT credentials. NATS accounts provide
  hard server-side namespace isolation: subjects cross accounts only through
  explicit export and import rules compiled from host compartment policy.
  Imported subjects appear under `runtime.compartment.<name>.>`, staying within
  `app.ValidateCapPattern`'s three-root subject grammar (`runtime.<service>.…`,
  `app.<alias>.…`, `ext.<module-token>.<service>.…` in
  [`public/keelson/runtime/app/manifest.go`](../../public/keelson/runtime/app/manifest.go)).
  The NATS server runs on the trusted host and is the sole network service every
  guest can reach. `inprocbus` stays the intra-compartment bus, while `natsbus`
  connects each guest to the server with per-app JWT provisioning built in M2.
  This fills the role of Qubes OS `qrexec` policy: every cross-compartment RPC
  is a named, policy-governed service.

- **SD6 — The Powerbox stays on the trusted side.** The compositor draws the
  file picker dialog (`runtime.fs.dialog.*`, ADR-0026 §SD7), so guests cannot
  spoof it. Each chosen file produces a dynamic `runtime.fs.handle.{uuid}.>`
  grant imported into the requesting compartment's NATS account, streaming file
  bytes across the boundary with the same handle protocol used in-process.
  Guests have no host filesystem access, and each image's `/perm` partition
  belongs solely to that compartment.

- **SD7 — Clipboard is compartment-local; crossing is a user action.** Standard
  copy and paste stay confined inside a compartment. Moving clipboard data
  across compartments requires two explicit trusted-compositor actions: *copy to
  global* from the focused compartment and *paste from global* into the focused
  compartment. The global buffer is one-shot, clears immediately after paste,
  and logs each transfer to audit facts. This implements ADR-0087 §SD6's
  clipboard inversion (matching Qubes OS): `clipboardbroker` gains a trusted-host
  half while its intra-compartment half stays unchanged.

- **SD8 — Data follows MILS: a ClickHouse per compartment, in the guest.** Each
  compartment stores its `boxer.facts` and durable tables inside its own guest.
  Because `ADR-0206 §SD6`'s `boxer-soft-play` image bundles only
  `clickhouse-local` and queries an external ClickHouse server over HTTP,
  running a ClickHouse server inside a gokrazy guest (with a Go supervisor,
  server config, and formatted `/perm` data volume) is new image work.
  ADR-0026's single-store data-centricity (C6) intentionally stops at the
  compartment boundary: another compartment's data is accessible only through an
  explicitly exported bus subject (§SD5). A shared ClickHouse server with
  per-compartment databases and credentials is permitted only as a **named
  weaker tier** (shared process and kernel, where a server bug crosses
  boundaries) that policy selects explicitly and trusted chrome labels clearly.

- **SD9 — The fallback tier is the same protocol in a sandboxed process.** A
  compartment configured with `isolation: process` runs the same guest binaries
  as a host process under user namespaces, seccomp-bpf, and Landlock, speaking
  §SD3–§SD7 over a Unix socketpair. It does not defend against host kernel
  privilege escalation or shared-kernel side channels, and its window chrome
  displays the weaker tier. Keeping both tiers on one protocol preserves
  ADR-0087 §SD4's rule that isolation is a deployment choice.

- **SD10 — The VMM is an external process, chosen after a measured probe.** To
  keep the Go host CGO-free, embedded library VMMs are excluded. The VMM runs as
  an external binary resolved through the single external-binary lookup layer
  (`extbin`, [ADR-0118](./0118-extbin-external-process-chokepoint.md)).
  Candidates are microVM VMMs: Firecracker, Cloud Hypervisor, and QEMU
  `microvm`. Selection waits on M0, a measurement trial under `doc/trials/`
  recording per-compartment RSS after first frame, cold start to first frame,
  snapshot restore to first frame, and per-frame pixel-lane CPU cost. Two
  follow-on choices depend on M0's §0 figures: whether snapshot restore is
  needed for interactive launch latency, and whether an in-guest ClickHouse
  server (§SD8) is affordable by default.

- **SD11 — No GPU in a guest, by construction.** Because `headless_soft`
  rasterizes on the CPU ([ADR-0205](./0205-imzero2-cpu-rasterized-pixel-host.md)),
  guests need no GPU access and the design avoids sharing a host GPU driver
  stack across trust boundaries. The trusted compositor still uses the seat's
  GPU for its own compositing pass.

- **SD12 — Out of scope, recorded.** The following remain outside this design:
  - Hardware side-channel hardening beyond OS/hypervisor defaults (core
    scheduling and L1D flush remain documented deployment settings).
  - Audio and hardware device passthrough.
  - Confidential computing (protects guests from an untrusted host, whereas the
    seat compositor is trusted by construction).
  - Formal assurance (*accreditable MILS* in ADR-0087 §SD7): no evaluated
    trusted base, no covert-channel analysis, and no formal policy proof. This
    proposal aims for hypervisor-*enforced* separation on stock Linux, not
    formally *assured* separation.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| Frame lanes (ADR-0024 / ADR-0128 carriers) | added: pixel lane over vsock / socketpair (damage rectangles, DPR announcement, input return) | `headless_soft` carrier transport; new compartment-surface primitive in the egui2 IDL (regenerated) |
| Capability subjects (ADR-0026 §SD3, `app.ValidateCapPattern`) | added: `runtime.compartment.<name>.>` for imported cross-compartment subjects (conforming to the three-root subject grammar); `runtime.windowhost.open` forwarded across accounts | `natsbus` JWT provisioning; `capslock` cross-checker subject table |
| `boxer.facts` vocabulary | added: compartment policy records; audit kinds for clipboard moves, cross-compartment launches, and file grants | facts codegen; `keelson('…')` introspection tables |
| Environment registry ([ADR-0009](./0009-environment-variable-registry.md)) | added: compositor transport and policy location variables | [`doc/env-vars.md`](../env-vars.md) |
| `Manifest` | **unchanged** (no compartment field, §SD1) | none |

## Alternatives

- **O1 (Labels without enforcement):** rejected as isolation theatre (ADR-0087
  §SD1); a label an app can choose or ignore misleads operators.
- **O2 as the primary boundary:** demoted to the §SD9 fallback tier. Sharing the
  host kernel leaves kernel privilege escalation inside the blast radius, which
  the requirement asks to remove.
- **O4 (Wasm per app):** rejected as the trust boundary. Software fault
  isolation bounds memory only, leaves side channels open, incurs ADR-0077's
  Go-on-Wasm cost per app, and splits trust at the app level instead of the
  compartment level.
- **O5 alone (Remote backends only):** rejected as the complete answer. It
  remains the remote deployment mode of this protocol, but provides no local
  workstation boundary.
- **FFFI2 across the boundary:** rejected in §SD3 because it exposes the trusted
  renderer's full egui opcode interpreter to untrusted guests.
- **Video lane on a local seat:** rejected in §SD3 because a video decoder is
  the largest parser of the three frame lanes and wastes CPU on a local link.
- **Library VMM (`libkrun`-class) linked into Go:** rejected in §SD10 because it
  breaks the CGO-free build and places VMM code inside the trusted Go host
  process.
- **Compartment field on `Manifest`:** rejected in §SD1 so untrusted apps cannot
  declare their own trust domain.
- **Flatpak-style permission manifest:** rejected for enforcement and policy
  authorship. Its user-namespace + seccomp sandbox matches the weaker §SD9
  process tier, its app-declared permissions (`finish-args`) violate §SD1, and
  holes such as `--filesystem=home` or `--socket=x11` have no place here. Its
  portal pattern is already adopted via §SD6's Powerbox.

## Consequences

### Positive

- Separation rests on a hypervisor, allowing the isolation claim to hold without
  caveats about a shared kernel (ADR-0026 C7) or browser JavaScript
  (ADR-0087 §SD1).
- Most components already exist in the tree: the gokrazy appliance build
  (ADR-0206), CPU rasterizer (ADR-0205), external NATS bus (ADR-0026 §SD4),
  Powerbox file dialog (ADR-0026 §SD7; kept on the trusted host in §SD6),
  compositor chrome rules (ADR-0087), and active/passive input routing
  (ADR-0086). New work focuses on the vsock/socketpair transport, the compositor
  window primitive, NATS account provisioning, the in-guest ClickHouse image
  variant, and the trusted clipboard half.
- One protocol serves local microVMs, remote machines, and the local process
  fallback, making the isolation tier an explicit deployment choice shown in
  window chrome.
- Cross-compartment launches, file grants, and clipboard moves become audited
  facts recorded on the trusted host.

### Negative

- Every compartment incurs a guest kernel, Go host, Rust renderer, and
  optionally a ClickHouse server. Per-compartment RAM and startup latency are
  unmeasured until M0 runs, and may force snapshot restore or the weaker shared
  ClickHouse tier earlier than desired.
- The trusted host gains adversarial-input parsers (the pixel-lane header, and
  later the mesh lane) plus a NATS account policy compiler. Both require fuzzing
  and negative testing comparable to leeway decoders.
- Cross-compartment data-centricity is intentionally broken: `play` inside one
  compartment cannot query another compartment's `boxer.facts` unless exported
  over the bus, which feels like a regression for single-user exploration.
- Workstation deployment gains two external runtime dependencies: a VMM binary
  (§SD10) and a NATS server (ADR-0026 §SD4).

### Neutral

- Inside any single compartment, ADR-0026 remains unchanged; a standard
  single-process deployment is the one-compartment special case.
- The browser viewer ([ADR-0087](./0087-imzero2-client-compositor-compartmentalization.md))
  stays unchanged as the remote presentation client for the same compartments.

## Migration — Tier 1

- **Breaks:** none. All changes are additive; a host started without a
  compartment policy runs as one single-process compartment.
- **Path:** upon acceptance, add a dated Update to ADR-0026 scoping its hygiene
  threat model to *within a compartment*, and add a dated Update to ADR-0087
  recording that its §SD7 gate resolved with this security bar and native host.
- **Regeneration:** regenerate the egui2 IDL for the compartment-surface
  primitive, regenerate the facts vocabulary codecs for the new policy and audit
  kinds, and rebuild both sides of the `FFFI2` boundary for the seat renderer.
- **Old mode:** kept indefinitely, since the single-process host is a valid
  one-compartment deployment.

## Verification plan — Tier 1

- **Lane:** `//go:build integration` booting two compartments under the selected
  VMM (falling back to QEMU where CI runners lack `/dev/kvm`) against a headless
  compositor, plus the M0 trial under `doc/trials/` for memory and latency cost.
- **Failure conditions:**
  - A guest publishing to another account's subject receives a NATS permission
    error.
  - Copying in one compartment does not expose clipboard data in another until
    the trusted global action runs.
  - Input events reach only the active compartment.
  - A damage rectangle outside the compartment's window rect is clipped and
    never drawn.
- **Gaps:** hardware side channels between guests are not tested (M0 measures
  resource cost, not leakage), and kernel or hypervisor escapes remain an
  accepted residual outside repository test scope.

### Milestones

- **M0 — Cost trial.** Measure two ADR-0206 guests under Firecracker, Cloud
  Hypervisor, and QEMU `microvm` for the four metrics in §SD10.
- **M1 — Pixel lane and compartment window.** Implement the damage-rectangle
  lane over vsock and the compartment window in the seat host (two guests,
  trusted chrome, active/passive focus routing).
- **M2 — Accounts and brokers.** Compile compartment policy into NATS accounts,
  add per-app JWT provisioning, and bridge the Powerbox (`runtime.fs.dialog.*` /
  `runtime.fs.handle.{uuid}.>`) and `runtime.windowhost.open` across accounts.
- **M3 — Global clipboard.** Implement the trusted-host half of
  `clipboardbroker` and its audit facts.
- **M4 — Process fallback tier.** Implement `isolation: process` (§SD9) over a
  Unix socketpair.
- **M5 — Snapshot restore.** Build only if M0 shows cold-start latency requires
  it, enforcing one restore per snapshot (guest entropy) and vsock reconnect.

## Status

Proposed (awaiting review by the code owner). Opened 2026-08-27 as the revisit
named in ADR-0026 §Alternatives (O4). Zero milestones have been implemented
(design only); this proposal is a candidate for `deferred` pending an M0
microVM cost trial and a concrete multi-tenant or untrusted-app requirement.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0026](./0026-app-runtime-and-capability-subjects.md): app runtime and capability subjects (hygiene threat model scoped within a compartment; §SD4 external NATS; §SD7 Powerbox; §Alternatives O4 revisit trigger).
- [ADR-0087](./0087-imzero2-client-compositor-compartmentalization.md): browser client compositor design, MILS split, trusted chrome, clipboard inversion, and §SD7 gate.
- [ADR-0086](./0086-imzero2-active-passive-viewers-and-roster.md): active/passive input model reused per compartment.
- [ADR-0206](./0206-gokrazy-appliance-image.md): gokrazy appliance images (`boxer-soft`, `boxer-soft-video`, and `boxer-soft-play`).
- [ADR-0205](./0205-imzero2-cpu-rasterized-pixel-host.md): CPU-rasterized pixel host removing GPU needs from guests.
- [ADR-0128](./0128-imzero2-mesh-draw-stream-codec-lane.md): mesh draw-stream lane deferred as a §SD3 upgrade.
- [ADR-0024](./0024-imzero2-remote-access-browser-viewer.md): headless render carrier and frame lanes.
- [ADR-0077](./0077-keelson-browser-wasm-execution.md): Go-on-Wasm execution overhead and prospective app sandbox (O4).
- [ADR-0135](./0135-app-launch-requests.md): `runtime.windowhost.open` launch requests forwarded across accounts in §SD5.
- [ADR-0145](./0145-sealed-app-data.md): derived-not-declared sensitivity labels (§SD3), mirrored in §SD1.
- [ADR-0118](./0118-extbin-external-process-chokepoint.md): `extbin` external-binary resolution for the VMM binary (§SD10).
- [ARCHITECTURE §1](../ARCHITECTURE.md#1-the-stack-at-a-glance): four process boundaries separating the stack.

External:

- [Firecracker design](https://github.com/firecracker-microvm/firecracker/blob/main/docs/design.md), [specification](https://github.com/firecracker-microvm/firecracker/blob/main/SPECIFICATION.md), and [snapshot support](https://github.com/firecracker-microvm/firecracker/blob/main/docs/snapshotting/snapshot-support.md): device model, jailer, overhead targets, and the restore-once entropy constraint.
- [Cloud Hypervisor](https://github.com/cloud-hypervisor/cloud-hypervisor), [QEMU `microvm`](https://www.qemu.org/docs/master/system/i386/microvm.html), and [libkrun](https://github.com/libkrun/libkrun): microVM VMM candidates and the library VMM rejected in §SD10.
- [crosvm architecture](https://crosvm.dev/book/architecture/overview.html), [Wayland / cross-domain](https://crosvm.dev/book/devices/wayland.html), and [Venus](https://docs.mesa3d.org/drivers/venus.html): GUI and GPU sharing across a VM boundary and its parser cost.
- [gVisor security model](https://gvisor.dev/docs/architecture_guide/security/) and [platforms](https://gvisor.dev/docs/architecture_guide/platforms/).
- [Qubes OS architecture](https://doc.qubes-os.org/en/latest/developer/system/architecture.html), [GUI virtualization](https://doc.qubes-os.org/en/latest/developer/system/gui.html), [copy and paste](https://doc.qubes-os.org/en/latest/user/how-to-guides/how-to-copy-and-paste-text.html), [qrexec](https://doc.qubes-os.org/en/latest/developer/services/qrexec.html), and [qmemman](https://doc.qubes-os.org/en/latest/developer/services/qmemman.html): the desktop compartmentalization model followed in §SD4–§SD7.
- [Chromium site isolation](https://www.chromium.org/Home/chromium-security/site-isolation/), [side-channel threat model](https://chromium.googlesource.com/chromium/src/+/main/docs/security/side-channel-threat-model.md), [Linux sandbox](https://chromium.googlesource.com/chromium/src/+/main/sandbox/linux/README.md), and [sandbox design](https://chromium.googlesource.com/chromium/src/+/main/docs/design/sandbox.md): the browser analogy and its limits.
- [Windows deprecated features](https://learn.microsoft.com/en-us/windows/whats-new/deprecated-features): retirement of Hyper-V Application Guard for Edge.
- [Landlock](https://docs.kernel.org/userspace-api/landlock.html), [bubblewrap](https://github.com/containers/bubblewrap), and [Flatpak sandbox permissions](https://docs.flatpak.org/en/latest/sandbox-permissions.html): mechanisms behind the §SD9 fallback tier.
- [Wasmtime security](https://docs.wasmtime.dev/security.html), [Swivel](https://arxiv.org/abs/2102.12730), and [RLBox](https://rlbox.dev/): why O4 provides memory isolation only.
- [Core scheduling](https://docs.kernel.org/admin-guide/hw-vuln/core-scheduling.html) and [L1TF](https://docs.kernel.org/admin-guide/hw-vuln/l1tf.html): host deployment settings noted in §SD12.
- [AMD SEV-SNP in KVM](https://docs.kernel.org/virt/kvm/x86/amd-memory-encryption.html), [Intel TDX](https://docs.kernel.org/arch/x86/tdx.html), and [Arm CCA](https://www.arm.com/architecture/security-features/arm-confidential-compute-architecture): confidential-computing tier excluded in §SD12.
