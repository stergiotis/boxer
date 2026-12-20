---
type: adr
status: accepted
date: 2026-07-26
reviewed-by: "p@stergiotis"
reviewed-date: 2026-07-26
---

# ADR-0145: Sealed app data — one vocabulary, and a wall that is checked

## Context

[ADR-0134](./0134-adhoc-datasets.md) gave a running app a way to hand
tabular data to a SQL applet without creating durable state: the data is
chunk-encrypted on disk, its key lives only in memory, and a query names it
through an unguessable handle. The at-rest half of that guarantee is real
and unconditional — after a crash the files are ciphertext whose key no
longer exists.

The *placement* half is not enforced anywhere. Three unrelated things carry
it today:

- the introspection HTTP server refuses a non-loopback bind at Start
  ([ADR-0082](./0082-imzero2-remote-session-auth-tls.md) §SD1 gate),
  which bounds where the decrypted stream can be read from;
- the broker is in-process, so the key never leaves it;
- an engine adapter refuses a request carrying an extension it does not
  recognise ([ADR-0144](./0144-query-engine-adapters.md)) — which happens
  to include encrypted inputs, but not because it understood them.

And the reason a `keelson('adhoc_…')` buffer pinned at an external
ClickHouse does not reach that server's data path is that a real ClickHouse
does not know what `keelson()` is. That is an accident, and ADR-0134's own
revision names the direction that retires it: "a stepping stone to a native
`keelson()` table function — which would also resolve server-side".

Two findings from reading the shipped wiring rather than the ADRs.

**The concept is spelled four times.** `EncryptedInputRef` (chlocalbroker),
`EncryptedEntry` / `EncryptedDatasetI` (introspect), `DatasetDecryptor`
(introspecthttp), and an `Extra.EncryptedInputs` map reached through an
`any`-typed escape hatch (the ADR-0144 chlocal adapter). Key custody is a
fifth spelling in a fifth place (`KeyStore` / `KeyStoreI`). Nothing is
wrong with any of them individually; together they mean a reader has to
discover that these are one thing.

**One of the two decrypt paths is unreachable.** ADR-0134's 2026-07-20
revision recorded two — the broker's named-pipe route as originally
specified, and the `/table` handler that decrypts in-process and streams
plaintext over loopback — and said the pipe machinery would be "retirable
later" if the url() route proved dominant. In this repository it is not
merely dominant:

- the production `/query` runner (`introspecthost`) submits
  `{SQL, Params}` and nothing else, because `/query` has already rewritten
  `keelson('h')` into `url('…/table/h')`;
- the only code that ever populates `EncryptedInputs` is
  `introspectengine`, and nothing outside tests imports `introspectengine`.

So the pipe route, the `mkfifo` writer, the `EncryptedInputRef` type and
the `any` escape hatch that carries it all exist to serve a path no shipped
configuration takes.

The requirements catalog
([query-system-requirements](../explanation/query-system-requirements.md))
already names what is missing: **R2** hard locality walls a router must be
unable to override, **R3** locality proven by demonstration rather than
inferred from an address, **R6** sensitivity as an axis independent of
execution mode, and the two extension points still marked *delta* — **E6**
the reachability probe, which exists and which nothing consumes, and **E9**
the label vocabulary.

## Design space (QOC)

**Question.** How should app-level encryption be expressed where queries
are placed and executed?

**Options.**

- **O1 — An input type.** Sealed datasets become a named field on the
  engine request; an engine that cannot bind them refuses. The encrypted
  bytes travel with the run.
- **O2 — A sensitivity label.** The run carries what it *touches*;
  placement and delivery both judge it. The data keeps travelling by the
  existing handle-over-loopback route.
- **O3 — Deployment fact plus better diagnostics.** Keep the bind gate as
  the only enforcement; make the failure legible instead of
  "Unknown function keelson".
- **O4 — End-to-end to the engine.** Hand the engine the key and let it
  read ciphertext directly.

**Criteria.**

- **C1 — Survives `keelson()` becoming a native table function**, the
  recorded direction.
- **C2 — Number of decrypt implementations** that must stay correct.
- **C3 — Is the wall checkable**, or is it a property of how the box was
  deployed?
- **C4 — Cost now**, against what actually ships.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 |
|----|----|----|----|----|
| C1 | −  | ++ | −− | +  |
| C2 | −− | ++ | +  | −  |
| C3 | +  | ++ | −− | +  |
| C4 | −  | −  | ++ | −− |

O4 is killed by a grounding fact rather than by preference: ClickHouse
offers no read path for externally encrypted files (ADR-0134's context
records the `encrypted` disk type and the Parquet modular-encryption gap),
so decryption must happen on our side of the `file()`/`url()` boundary —
and the option would put key material on a wire that today carries only a
handle.

O1 is what "promote the escape hatch to a named field" amounts to. It
dresses up the path nothing takes, and keeps two decrypt implementations
alive to do it.

## Decision

We will treat sealed app data as a **placement property, not an input
format**: one vocabulary for the data, a sensitivity label for the run, two
places that refuse, and the removal of the unreachable path.

- **SD1 — One vocabulary, in `adhocdata`.** That package already owns the
  AEAD stream, the publish/grant/retract service, the structure mapping and
  the wire, so the concept goes where the concept already lives:

  - `Ref{Handle, Structure, Revision}` — what names a sealed dataset.
  - `CustodyI{Register, Lookup, Forget}` — key custody, which
    `chlocalbroker.KeyStore` implements rather than defines.
  - `DecryptorI` — the seam `/table` takes to stream a dataset's
    plaintext.

  `introspect.EncryptedEntry` reports a `Ref`; `introspecthttp` takes a
  `DecryptorI`; `chlocalbroker` supplies custody. Four spellings become
  one, and no package below `adhocdata` has to know what encryption is.

- **SD2 — Retire the pipe route.** `ExecRequest.EncryptedInputs`,
  `EncryptedInputRef`, `materializeEncryptedInputs` and its `mkfifo`
  writer, the chlocal adapter's `Extra` type, and — with its last user
  gone — `queryengine.Request.Extra` are removed. ADR-0134 pre-authorised
  exactly this. What remains is one decrypt implementation: resolve the key
  by handle, stream the AEAD reader out of `/table`.

  The cost is stated rather than hidden: `introspectengine` loses
  encrypted-dataset support. It is a public library seam with no consumer
  in this repository, so the loss is potential rather than actual, and a
  direct in-process consumer that wants it is asking for the second decrypt
  path back.

- **SD3 — The sensitivity label (E9's first axis).** A statement that
  names a sealed handle is **confined**; everything else is ordinary. The
  label is *derived, never guessed*: the macro references a statement
  carries (`keelsonsql.References`) are looked up in the introspection
  registry, and an entry that reports a `Ref` makes the run confined. That
  is a registry lookup, not a heuristic over SQL text, which is what lets
  it be relied on.

  The label type lives in `queryengine` beside the rest of the dispatch
  contract; the *derivation* lives with the resolver, which is the only
  layer that knows a registry. `queryengine` keeps importing nothing but
  the frame contract and the id contract.

  The zero value is `SensitivityOrdinary`, not unknown-and-therefore-denied.
  This is a deliberate departure from the R5 default-deny discipline the
  statement-kind classifier uses, and the reason is that the two answer
  different questions: "is this a mutation?" is undecidable from unparseable
  SQL and must fail closed, whereas "does this run touch sealed data?" is
  decided by a binding this process performed. A run that names no sealed
  handle is ordinary because nothing sealed was bound into it, not because
  we failed to notice.

- **SD4 — Two refusals, deliberately.** The resolver declines to place a
  confined run on an engine that may not see plaintext (R2: a router must
  be *unable* to override a locality wall), and the engine refuses the same
  request regardless (the backstop a site-supplied resolver cannot bypass).

  The engine-side check is a discipline gate rather than a security
  boundary, and the ADR says so: an engine is told at construction whether
  it may serve confined runs. Its value is that forgetting is loud and
  local — a new issuer that never thought about sealed data gets a refusal
  naming the reason, instead of a query that works until the day the
  endpoint moves.

- **SD5 — Locality proven, not inferred (R3).**
  Which gives E6 its first consumer. Exactly one engine may serve a confined run without proof:
  this process's own introspection plane, and it is exempt by *identity*
  rather than by address — the endpoint string was minted by a server this
  process started, which is not the same act as recognising `127.0.0.1` in
  a configured URL.

  Any other engine must first have demonstrated that it can fetch from this
  process's loopback plane, using the probe primitive that has been sitting
  unconsumed: mint a single-use nonce URL, have the engine evaluate a
  statement that fetches it, then ask whether it was fetched. A proof is
  bounded in time and per engine endpoint; the caching window is policy and
  belongs to the issuer.

  **What the probe does and does not establish.** It fails safe against
  *accident*: an endpoint pinned at a server elsewhere cannot fetch our
  loopback, so the proof simply fails and the run is refused. It does not
  defend against a *deliberately constructed* reverse tunnel, which would
  let a remote engine fetch our loopback and pass. That is consistent with
  ADR-0134 §SD2's stance rather than a gap in it — the threat model of this
  cryptography is the disk, and an adversary with local privilege is
  already out of scope — but the probe must not be read as a security
  boundary. It is a misconfiguration wall.

- **SD6 — What stays unclaimed.** The threat model does not change.
  Plaintext still transits a loopback socket, which a privileged local
  observer can sniff; intra-process isolation is still not attempted, since
  any code in the runtime can reach the keys; and the catalog still shows
  handles to the operator surface. This ADR narrows *where a query may send
  sealed data*, and nothing else.

## Alternatives

- **Promote the escape hatch to a named `Sealed` field (O1).** Makes the
  request type honest about a path no configuration takes, and commits the
  repository to keeping two decrypt implementations correct forever.
- **Diagnostics only (O3).** Cheapest, and defensible while `keelson()`
  stays a client-side macro — but it is exactly the enforcement that
  evaporates when the macro becomes a server-side table function, which is
  the recorded direction.
- **Give the engine the key (O4).** No ClickHouse read path exists for
  externally encrypted files, and it would put key material on a wire that
  currently carries only a handle.
- **Default-deny the sensitivity label.** Symmetric with the statement-kind
  classifier and wrong here: an unparseable statement names no sealed
  binding, and treating "I could not tell" as "confined" would refuse
  ordinary queries for a property they do not have.
- **Enforce only at the engine.** Simpler, and it loses R2: a site resolver
  would be free to place a confined run anywhere, with the refusal arriving
  after the placement decision rather than instead of it.
- **A separate `sealed` package below everything.** Cleaner layering than
  SD1 — no app-facing package beneath the broker — and rejected as one
  package too many for the number of types involved. Recorded because the
  judgement is reversible and the negative it buys is real.

## Consequences

### Positive

- One decrypt implementation instead of two, in the most security-sensitive
  code in the feature.
- The confinement guarantee stops depending on an accident of macro
  resolution, and survives `keelson()` becoming a native table function.
- `queryengine.Request` loses its `any`-typed field, which was the weakest
  thing in that contract.
- E6 and E9 — the catalog's last two *delta* points — each get a real
  consumer, and R2/R3/R6 stop being requirements nothing implements.
- A refusal names its reason, so "this endpoint may not serve confined
  data" replaces "Unknown function keelson".

### Negative

- A confined run against a non-local engine costs a probe round trip the
  first time, plus a proof-caching policy that did not exist before.
- `introspectengine` loses encrypted-dataset support (SD2), and a
  downstream consumer of that seam — none in this repository — would have
  to move to the handle route.
- Three packages gain an import of `adhocdata` for its vocabulary, which
  makes an app-facing package a dependency of lower layers.

### Neutral

- The threat model is unchanged (SD6). This ADR does not make sealed data
  safe against a local adversary; it makes it hard to send somewhere it was
  never meant to go.
- The sensitivity label is one axis of R6's two. Execution mode — the other
  axis — still has no shared type, and still waits for a second consumer.

## Status

Accepted 2026-07-26, and **implemented** — all three milestones, in the order
the Decision sequenced them:

1. §SD1 vocabulary and §SD2 retirement. Net negative lines and no behaviour
   change, since the retired path had no consumer.
2. §SD3 label and §SD4 refusals. A confined run pinned at a non-local
   endpoint is refused with a reason instead of failing at the server.
3. §SD5 proof. The mechanism exists and is tested end to end; it widens
   nothing today, for the reason its Update records.

[ADR-0134](./0134-adhoc-datasets.md) carries the dated Update this ADR's
retirement warranted.

What is deliberately NOT done, so a reader does not go looking:

- play does not consume the observation or control roles of
  [ADR-0144](./0144-query-engine-adapters.md), and this ADR does not change
  that.
- The `ServesConfined` declaration stays caller-asserted — a discipline gate,
  not a security boundary (§SD4).
- Nothing here has been seen in the GUI. The wall's refusal path is covered
  by tests and by the live integration lane, but no one has watched a
  refusal render in play's toolbar.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## Updates

### 2026-07-26 — Milestone 1 landed; §SD1 came out smaller and differently shaped

The retirement (§SD2) and the vocabulary (§SD1) are in. No behaviour
changed, which was the prediction: the deleted path had no consumer.

**The subtraction did most of §SD1's work.** `KeyStoreI` and
`EncryptedInputRef` left with the path that used them, so the "four
spellings plus custody in a fifth place" had already collapsed to two by
the time the vocabulary commit started. What it added is `Ref` and
`DecryptorI`, not the larger consolidation the Decision imagined.

**`introspect.EncryptedDatasetI` does not report a `Ref`, and cannot.**
`adhocdata` imports `introspect` to register its datasets, so `introspect`
importing back is a cycle. This was not visible from the design. The
resolution is better than the original anyway: the two are different
statements — the registry says "this provider is sealed", a `Ref` asks to
decrypt one — and the party that holds both vocabularies, the `/table`
handler, converts. Anything that wanted them fused would be asking the base
registry package to know what encryption is.

**`CustodyI{Register, Lookup, Forget}` was not built, deliberately.**
Fusing the halves would have handed the capability service a key *lookup*,
and ADR-0134 §SD2 splits those roles on purpose: the capability is the
policy owner, the broker is the decrypt executor. The design sketched a
merge that the threat model forbids. Custody therefore stays two narrow
seams — `KeyRegistrarI` (register at publish, forget at retract) and
`DecryptorI` (the executor's half) — which is one interface per role rather
than one per concept.

**`introspectengine` refuses a sealed dataset rather than losing the
ability quietly.** §SD2 recorded that it loses encrypted support; in code
that is an error naming where to go, because snapshotting one would hand
back ciphertext.

**Test debt paid rather than deleted.** The crypto properties the retired
suite proved — wrong key, truncation, bit flip, trailing bytes, missing
close — live at the layer that owns them (`aeadstream_test.go`) and are
transport-independent, so retiring the pipe cost only pipe mechanics. The
`adhocdata` e2e suite was repointed onto `/query` rather than removed, so
publish → query → catalog → leeway shapes → naive timestamps now assert
over the path that ships.

### 2026-07-26 — Milestone 2 landed; the plane publishes a predicate

§SD3's label and §SD4's two refusals are in, and behave as the Status
predicted: a buffer naming an ad-hoc dataset while the endpoint is pinned
elsewhere is refused with a reason naming the datasets and the endpoint,
rather than failing at the server with `Unknown function keelson`.

**How the derivation reaches a registry, which the design left open.** The
runtime serves a *fresh* registry rather than `introspect.Default`, so a
co-resident dispatcher cannot look one up. Rather than hand play the
registry, the plane publishes a **predicate** beside the endpoint it already
publishes (`SetLocalSealedPredicate` / `IsLocalSealed`, mirroring
`SetLocalQueryEndpoint`). One question leaves the host, not the ability to
enumerate or read what is registered. `Registry.IsSealed` is the ground
truth behind it.

**The wall's placement was sharpened.** §SD4 said the resolver declines;
the implementation puts the check *above* every resolver, in
`dispatchResidual`. Inside `keelsonResolver` it would have been bypassed by
`staticResolver`, by any site resolver, and by whatever replaces them — and
R2 asks for a router that *cannot* override the wall, not one that chooses
not to. This is a strengthening of §SD4 rather than a deviation from it, and
worth recording because "the resolver refuses" reads as the weaker thing.

**The two gates are independent by construction.** The engine's permission
is derived from the target address (identity with the published plane
endpoint), never from the decision's own label, so a bug in one cannot
excuse the other. A test drives the case that matters: a decision a site
resolver could have produced — confined, placed off the plane — is refused
by the engine, with nothing reaching the server, and the diagnostics probe
sharing that decision is refused identically.

Not built, and still §SD5: the probe. Until it lands, the only endpoint that
may serve a confined run is this process's own plane, so a confined run
cannot reach *any* external engine — which is more restrictive than the
Decision's end state and is the safe direction to be wrong in.

### 2026-07-26 — Milestone 3 landed; the probe needed fixing to work at all

§SD5 is in. `introspect.LocalProbeI` publishes the primitive beside the
endpoint and the sealed predicate; play owns the policy — a proof cache with
a bounded window, a demonstration started from a refusal, and both gates
reading the proof rather than each other.

**The probe did not work against a real engine, and only a real engine could
have shown it.** ClickHouse's `url()` sizes a resource with a HEAD before
reading it. The nonce is fetchable once, so the HEAD consumed it and the GET
that followed 404'd — the probing statement failed, and a primitive whose
whole job is to be fetched by an engine could not be fetched by the engine
boxer runs. A HEAD now answers without marking. The guarantee is unchanged
where it matters: a proof still requires a real GET and still cannot be
replayed. E6 shipped tested and unconsumed, and this is what its first
consumer found.

**Dispatch performs no I/O, which §SD5 did not say and should have.**
`confine` reads the proof cache only; a refusal starts a demonstration for
the next attempt, deduped per endpoint on a background goroutine. Proving
inside dispatch would put a round trip inside a function that applet
stamping calls purely to classify a buffer, and would make a resolver's
answer depend on the network. The cost is that the first confined run
against a newly proven endpoint is refused and must be re-run — which costs
nothing today, for the reason below.

**What §SD5 unlocks today: nothing, deliberately.** A confined statement
names `keelson('<handle>')`, and that macro is resolved by THIS process's
`/query` endpoint. An external server does not know the function, so a
confined run fails there whether proven or not. The mechanism is here for
C1 — the wall surviving `keelson()` becoming a native, server-resolved table
function — and until that lands the wall's real work is the identity
exemption from milestone 2. This is recorded because a reader could
otherwise conclude the proof widens something it does not.

**A failed demonstration is an answer, not an error.** An engine that cannot
run the statement and one that cannot reach the URL both come back "not
proven"; only this process failing to *mint* is reported, since that is ours
rather than the engine's.

All three milestones are now landed. The requirements catalog's E6 and E9
both have consumers; R2, R3 and R6's sensitivity axis are implemented rather
than merely observed.

### 2026-09-17 — what ADR-0240 changes underneath, and what it does not

[ADR-0240](./0240-adhoc-datasets-v2-sealed-store-owned-capability.md)
supersedes ADR-0134 and leaves this ADR's decisions standing: the
sensitivity label derived from a registry lookup (§SD3), the two refusals
(§SD4), locality proven by probe (§SD5) and the unclaimed threat model
(§SD6) are unchanged, and the wall still keys on `EncryptedDatasetI`.

Two things here are overtaken. §SD1's "one vocabulary, in `adhocdata`" —
`Ref`, `PlaintextI`, `DecryptorI`, `KeyRegistrarI` — is gone: custody is
ownership of a `sealed.File` whose key is a private field, the marker
interface gains `Open()` over standard library types, and `/table` opens
the registry entry directly, so neither host wires a decryptor. And the
2026-07-26 note that a custody interface spanning register and lookup was
refused to keep the policy owner from looking keys up is moot rather than
reversed: no operation resolves a key by name at all. The client-side alias
rewrite now covers a bare relation as well as the `keelson('…')` call, so
an alias reaches the wall under neither spelling.

### 2026-11-20 — what "sealed" protects against, stated plainly; a Host check and a shorter listing

§SD6 understates the local exposure. The introspection plane is an
unauthenticated loopback HTTP listener, and a loopback port has no user
boundary: **any process on the machine, under any account**, that reaches
the port can read a live sealed dataset — `GET /table/<handle>` streams the
plaintext, and `POST /query` resolves `keelson('<handle>')` and reads
`keelson('adhoc')`, whose rows carry the handles. No privilege is needed.
What "sealed" does protect: the files at rest (ciphertext whose key exists
only in the owning process's memory), and placement — a statement naming a
sealed dataset is not sent to an engine off this host (§SD3–§SD5). It is not
confidentiality against other local users while the owning process runs.

Two changes narrow the browser-borne and the casual path, and neither
closes the local one:

- The listener refuses a request whose `Host` header is not a loopback host
  with its own port (421). A web page in a local browser can re-point a
  name it controls at 127.0.0.1, and the browser then sends that name as
  the Host; ClickHouse's `url()` and in-tree clients name the bound address
  and pass. The in-process handler a browser tab mounts has no such check.
- `GET /tables` leaves sealed names out. The `keelson('adhoc')` catalog
  keeps its `handle` column: the app center reads it, and hiding it would
  change nothing while `/query` answers anyone on the port.

Deferred: a per-process bearer token on `/table`, `/query` and `/probe`.
`/query` is published to co-resident clients as a URL that receives the
environment's ClickHouse credential (ADR-0377), so a token needs a field on
the endpoint record and every client to send it; `/table` alone would not
help while `/query` reads the same datasets. `url()` can carry
`headers('Authorization'=…)`, but the token would then sit in the statement
text a clickhouse-local child is handed, which needs checking on each
transport before it is relied on.

### 2026-12-18 — per-process bearer token on `/table/<sealed>`

`introspecthttp.Server` now mints a 256-bit per-process bearer token and
requires `Authorization: Bearer <token>` on `GET /table/<handle>` whenever
the target implements `EncryptedDatasetI` (answering `401 Unauthorized`
otherwise). `keelsonsql.URLPassWithToken` and `ExpandWithArgsToken` attach
`headers('Authorization' = 'Bearer <token>')` to the generated `url()` calls
for sealed datasets, wired through `introspectengine.Engine.SetSealedBaseURLToken`
and `introspecthost`.

This closes direct unauthenticated `GET /table/<handle>` fetches even if a
sealed handle leaks. Caveat: `/query` remains open on loopback until
`LocalQueryEndpoint` and `chclient` carry a per-process credential, and the
bearer token travels inside the rewritten `url()` statement fed over stdin
to the co-resident `clickhouse-local` worker.

## References

- [ADR-0134](./0134-adhoc-datasets.md) — ad-hoc datasets; §SD1–SD3 and the 2026-07-20 query-path revision this ADR completes.
- [ADR-0144](./0144-query-engine-adapters.md) — the engine roles; the `Extra` escape hatch removed here.
- [ADR-0141](./0141-play-endpoint-dispatch-seam.md) — the dispatch seam the resolver-side refusal lives in.
- [ADR-0094](./0094-keelson-introspection-tables.md) — the loopback plane, its `/table` and `/query` endpoints.
- [doc/explanation/query-system-requirements.md](../explanation/query-system-requirements.md) — R2, R3, R6, and the E6 / E9 extension points.
