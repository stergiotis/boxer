---
type: adr
status: proposed
date: 2026-12-27
---

> **Status: proposed — pre-human-review.** Not yet accepted; do not treat as a decision in force.

# ADR-0443: Agile hash constructions with cSHAKE256 for long-lived evidence

## Context

`CODINGSTANDARDS.md` and codelint rule `CS009` direct every cryptographic hash
call in `boxer` to `lukechampine.com/blake3`. That single-tier rule served
throughput and simplicity, but places long-lived tamper-evidence chains, vault
commitments, and process MACs on the same round-reduced primitive used for bulk
deduplication.

Several pressures prompt revisiting that choice:

- **A narrower round margin by design.** BLAKE3 achieves its
  speed in part by reducing the ChaCha-derived compression function from
  BLAKE2s's 10 rounds to 7 rounds. The published result that reaches all 7
  rounds is a boomerang attack on the keyed permutation at about $2^{180}$
  (IACR ePrint 2023/299): neither a collision attack nor a practical one, and
  no collision attack on full BLAKE3 is known to us. Automated collision search
  has meanwhile advanced on SHA-2: practical 37- and 38-step collisions and a
  theoretical 39-step one on 80-step SHA-512 (Yuan & Yu, IACR ePrint
  2026/3595, December 2026), and theoretical ones on 38 steps (about
  $2^{104}$, IACR ePrint 2026/1120) and 39 steps (about $2^{109}$,
  arXiv:2611.38903) of 64-step SHA-256. Those results do not transfer to
  BLAKE3, a different design; they show how fast margins can shrink. The move
  is a precaution, not a response to a weakness: long-lived audit records and
  commitments are expected to hold for years and should not sit on a
  small round margin when a conservative standard-library
  alternative is available.
- **Hardcoded primitive and shared domain in `evidence.Scheme`.**
  [ADR-0201](./0201-leeway-canonical-record-form.md) §SD7 parameterised
  `canonform` on `canonform.DigesterI` so the hash construction could move
  without touching canonical wire bytes, and
  [ADR-0327](./0327-evidence-as-a-record-store-profile-chain-vault-marks-seals-and-anchors-any-store-opts-into.md)
  §SD2 recorded `Scheme.Name` on every chain row, seal, and anchor so verifiers
  could dispatch by lineage. In practice, `evidence.NewScheme` hardcoded
  `canonform.NewBlake3Digester()`, `Scheme.Commit` hardcoded `blake3.DeriveKey`
  and `blake3.New`, `ChainDigest` / `RowDigest` / `SealDigest` shared the same
  `NewRecord()` key without per-operation or per-scheme domain separation, and
  `Scheme.Opens` compared commitments with `==` rather than constant-time
  comparison.
- **Missing seal-scheme lineage on read.** Although `EvidenceSeal` already
  stores `Scheme` on every seal row, the generated `EvidenceSeal.Seal`
  conversion dropped it, `evidence.Seal` carried no `Scheme` field, and
  `auditrec.Recorder.VerifySeals` hashed every row under the recorder's current
  scheme and filtered anchors to that single scheme name. A sealed store could
  not move to a new hash scheme without breaking verification of historical
  runs.
- **Unkeyed low-entropy principal hashing and minor transport/AEAD gaps.**
  `trailviewer` hashed `(domain, username, hostname)` with unkeyed
  `crypto/sha256` while claiming readers could not identify the reviewer;
  `loopback.Gate.checkPeerTLS` accepted an explicit TLS `MinVersion` below TLS
  1.2; `kafka` CLI enabled `InsecureSkipVerify` without warning; and
  `sealed.Writer` did not guard against exceeding the NIST SP 800-38D $2^{32}$
  AES-GCM invocation bound under one key.

## Design space (QOC)

**Question.** Which hash construction should `boxer` adopt as the default for
long-lived tamper-evidence digests, commitments, and MACs?

**Options.**

- **O1 — `crypto/sha3` (`cSHAKE256` / `SHA3-256`, NIST FIPS 202 & SP 800-185).**
  24-round `Keccak-f[1600]` sponge in Go's standard library, with native
  customization strings (`sha3.NewCSHAKE256`).
- **O2 — `lukechampine.com/blake3` (prior single-tier default).** 7-round
  ChaCha-family ARX tree hash with native `derive_key` / keyed mode and
  ClickHouse `BLAKE3()` parity.
- **O3 — `crypto/sha512` (`SHA-512/256` + `HMAC-SHA-512/256`, NIST FIPS 180-4).**
  80-round SHA-512 truncated to 256 bits (immune to length extension), in Go's
  standard library, with ClickHouse `SHA512_256()` parity.
- **O4 — `BLAKE2b-256` (`golang.org/x/crypto/blake2b`).** Full 12-round ARX
  compression function with native keying, third-party dependency, no
  ClickHouse built-in.

**Criteria.**

- **C1 — Round margin and structural diversity.** Large margin against
  automated ARX/ADD collision search; structural immunity to length extension.
- **C2 — Native domain separation and keyed-PRF ergonomics.** Distinct
  per-operation contexts (`chain`, `row`, `seal`, `content`, `commit`, `mac`)
  without ad-hoc prefix schemes or nested HMAC/HKDF wrappers.
- **C3 — Standard-library and supply-chain footprint.** Zero external
  cryptographic dependencies; aligned with Go's FIPS 140-3 stdlib module.
- **C4 — ClickHouse SQL parity and bulk throughput.** Recomputable inside
  ClickHouse SQL queries and suitable for multi-GB/s non-adversarial hashing.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 (`cSHAKE256`) | O2 (`BLAKE3`) | O3 (`SHA-512/256`) | O4 (`BLAKE2b-256`) |
|----|------------------|---------------|--------------------|--------------------|
| C1 | ++               | −             | +                  | +                  |
| C2 | ++               | ++            | −                  | +                  |
| C3 | ++               | −             | ++                 | −                  |
| C4 | −                | ++            | +                  | −                  |

No single primitive dominates both C1–C3 and C4: ClickHouse's `keccak256` uses
pre-FIPS Ethereum padding rather than FIPS 202 `SHA3-256`, and software Keccak
is slower per byte than SIMD BLAKE3. Splitting the policy into two tiers lets
each tier fit its threat model.

## Decision

We adopt a two-tier cryptographic hash standard, add a `cSHAKE256` digester to
`canonform`, make `evidence.Scheme` algorithm-agile with per-operation domain
separation and seal-lineage verification, migrate `boxer`'s long-lived evidence
and MAC boundaries off BLAKE3 in one step, and close the four companion
hardening gaps. No journal, trail or seal written under BLAKE3 has to be kept,
so no BLAKE3 verifier stays behind; the lineage is there for the next move.

### SD1 — Two-tier hash policy and codelint `CS009`

`CODINGSTANDARDS.md` distinguishes two cryptographic hash tiers beside
non-cryptographic `github.com/zeebo/xxh3`:

1. **Long-lived security, tamper-evidence, commitments, and MACs:** use
   `crypto/sha3` (`sha3.NewCSHAKE256` for domain-separated digests, keyed MACs,
   and commitments; `sha3.New256` / `sha3.New512` for plain unkeyed digests).
   Where server-side ClickHouse SQL parity is required on a security-relevant
   digest, use `crypto/sha512` (`SHA-512/256`, matching ClickHouse
   `SHA512_256()`).
2. **High-throughput non-adversarial deduplication and correlation
   fingerprints** (such as frame deduplication, local query caches, `lading`
   content addressing paired with ClickHouse `BLAKE3()`, and non-adversarial
   correlation digests): `lukechampine.com/blake3` remains permitted.

`crypto/md5`, `crypto/sha1`, and `crypto/sha256` remain on `CS009`'s banned
import list so protocol-mandated uses (CSP, RFC 6455 WebSocket, STAC/Go module
checksums, Git blobs, reproducible-build digests) remain explicitly annotated
with `//boxer:lint disable=CS009 reason="…"`. `CS009`'s diagnostic text is
updated to point callers to `crypto/sha3` (or `lukechampine.com/blake3` for
non-adversarial deduplication).

### SD2 — `canonform.CShake256Digester` beside `canonform.Blake3Digester`

`public/semistructured/leeway/canonform` gains `CShake256Digester`
(`NewCShake256Digester`), implementing `canonform.DigesterI`:

- `Size()` is `CShake256DigestSize` (32 bytes).
- `Name()` is `"cshake256/v1"`.
- `NewLeaf()` and `NewRecord()` return a 32-byte `hash.Hash` backed by
  `sha3.NewCSHAKE256(nil, []byte(ContextLeafV1))` and
  `sha3.NewCSHAKE256(nil, []byte(ContextRecordV1))`. `Sum` snapshots the sponge
  via `AppendBinary` / `UnmarshalBinary` before squeezing so repeated `Sum`
  calls and `Write`-after-`Sum` preserve `hash.Hash` semantics without mutating
  the absorbing state.

`Blake3Digester` (`"keyed-blake3-256/v1"`) and the default `Options.Digester`
of `canonform.NewEncoder` stay unchanged so existing canonical-form goldens do
not shift silently.

### SD3 — Agile `evidence.Scheme` with per-operation `cSHAKE256` separation

`public/storage/recordstore/evidence` separates primitive construction from
scheme naming:

- `NewCShake256Scheme(name)` constructs a `Scheme` named
  `"cshake256/v1/" + name`. Each operation uses a distinct NIST SP 800-185
  `cSHAKE256` customization string (`N = nil`) binding both the operation and
  `name`:
  - `ChainDigest(prev, item)`: `S = "github.com/stergiotis/boxer evidence chain cshake256/v1 " + name` over `prev || 0x00 || item`.
  - `ContentDigest(content)`: `S = "github.com/stergiotis/boxer evidence content cshake256/v1 " + name` over `content`.
  - `RowDigest(item)`: `S = "github.com/stergiotis/boxer evidence row cshake256/v1 " + name` over `item`.
  - `SealDigest(prevDigest, rows)`: `S = "github.com/stergiotis/boxer evidence seal cshake256/v1 " + name` over `prevDigest || 0x00 || SealItem(rows)`.
  - `Commit(opening, item)`: `S = "github.com/stergiotis/boxer evidence commit/cshake256/v1 " + name` over `uint64be(len(opening)) || opening || item`.
- `NewScheme(name)` delegates to `NewCShake256Scheme(name)` so new stores default
  to the conservative construction.
- There is no BLAKE3 scheme: a `Scheme` has one construction, and its name says
  which.
- `CommitConstruction` names `"commit/cshake256/v1"`; `Scheme.Opens` checks the
  computed commitment against the stored commitment using
  `subtle.ConstantTimeCompare`.
- `Lineage` gains `Schemes()` and `ResolveScheme(name)` so callers outside the
  package (run-seed checks, body commitment checks, seal verification, and
  anchor filtering) dispatch through the same registered lineage.

### SD4 — Seal-scheme lineage

- `evidence.Seal` gains `Scheme string`, and `recordstore/gen` emits
  `Scheme: inst.Scheme` in `EvidenceSeal.Seal`.
- `evidence.SealBreakE` gains `SealBreakScheme` (`"scheme"`).
- `evidence.VerifySealItems` and `evidence.VerifySealItemsLineage` verify a
  seal stream against raw canonical row items (`map[uint64][]byte`), resolving
  each seal's `Scheme` through the lineage (empty `Scheme` resolves to the
  lineage's current scheme; unknown `Scheme` reports `SealBreakScheme`) and
  checking both `SealDigest` and each named row's `RowDigest` under that seal's
  own scheme. A seal stream spanning a scheme cut verifies as one unbroken
  chain.
- `evidence.VerifySeals` also resolves each seal's `Scheme` through
  `LineageOf(scheme)` and reports `SealBreakScheme` on unknown schemes.
- `anchor.HeadsOfLineage(anchored, lineage)` filters anchored heads across all
  schemes known to a lineage, matching `headstore`'s lineage-aware anchor read.
- `auditrec.Recorder.VerifySeals` keeps raw canonical items rather than
  pre-hashing them under `inst.scheme`, delegates to
  `evidence.VerifySealItems`, checks `Scheme` equality on retried duplicate
  seal rows, and filters seal anchors via `anchor.HeadsOfLineage`.

### SD5 — Versioned cuts for `agentrun`, `agentrun/projection`, and `trail`

- **`agentrun` (`agentrunstore`):** `ChainScheme` moves from
  `agentrun-chain/v4` (BLAKE3) to `agentrun-chain/v5` (`cSHAKE256`,
  `"cshake256/v1/agentrun-chain/v5"`), the only scheme in `ChainLineage`. The
  code that reads rows goes through the lineage all the same: `checkRunSeed`
  accepts a seed under any of its schemes, and `Entry.BodiesMatch` and the
  repair of a run row that lags its entries use the scheme `Entry.KeyId`
  records. `agentrun.ContentDigest` and `ArgumentsDigest` delegate to
  `ChainScheme`, so request, tool, export and endorsement digests move with the
  cut, and with every later one, since the scheme's name is part of the
  customization string. They are stored without a scheme and compared under the
  current one: a later cut with journals to keep has to compare them across the
  lineage.
- **`agentrun/projection`:** `projection/batch.go` switches its internal
  `digester` from `canonform.NewBlake3Digester()` to
  `canonform.NewCShake256Digester()` for `Message.Digest` and `Batch.Digest`
  (law L4).
- **`trail`:** `TrailSealScheme` moves from `trail-seal/v1` (BLAKE3) to
  `trail-seal/v2` (`cSHAKE256`, `"cshake256/v1/trail-seal/v2"`).
  `trail.ContentDigest` (128-bit BLAKE3 correlation fingerprint over message
  text) stays on BLAKE3 under Tier 2 so correlation across historical
  `boxer.facts` rows is preserved.

### SD6 — Ephemeral handles and reviewer principals

- **`applink.Mint`** (`public/keelson/runtime/applink`): replaces keyed BLAKE3
  with `sha3.NewCSHAKE256(nil, []byte("github.com/stergiotis/boxer applink handle cshake256/v1"))`
  absorbing the fixed 32-byte per-process key followed by the canonical CBOR
  record and squeezing `HandleBytes` (32) bytes. Handles are ephemeral to one
  process and never persisted.
- **`trailviewer` reviewer principal** (`public/keelson/runtime/trailviewer`):
  replaces unkeyed `crypto/sha256` with `cSHAKE256` (domain
  `"boxer/trailviewer/review-principal/v2"`) and adds an optional sensitive
  environment variable `BOXER_TRAILVIEWER_PRINCIPAL_KEY` (`PrincipalKeyEnv`).
  When set, the key is length-prefixed into the `cSHAKE256` sponge so the
  pseudonymous reference cannot be confirmed by guessing `(username, hostname)`.
  When unset, the documentation states explicitly that the unkeyed hash is
  correlation-only and confirmable by dictionary lookup.
  A person's reference changes with this move, and again when a deployment
  sets, changes or removes the key: their marks before and after carry two
  references, and the viewer shows them as two reviewers. Marks are not
  rewritten. A deployment that wants the key sets it with the upgrade, so the
  reference changes once.

### SD7 — Companion transport and AEAD guards

- **`loopback.Gate.checkPeerTLS`** (`public/net/loopback`): rejects a `PeerTLS`
  configuration with an explicit `MinVersion != 0 && MinVersion < tls.VersionTLS12`
  (leaving `MinVersion == 0` accepted so Go's default TLS 1.2 floor and TLS 1.3
  hybrid post-quantum negotiation apply).
- **`kafka` CLI** (`public/streaming/persisted/kafka/cli`): emits a `zerolog`
  warning whenever `--tls-skip-verify` disables server certificate verification.
- **`sealed.Writer`** (`public/keelson/runtime/sealed`): enforces an explicit
  chunk-counter cap at $2^{32}$ chunks per key in `sealChunk`, bounding
  AES-256-GCM invocations within NIST SP 800-38D limits.

### SD8 — Patch identity stays on BLAKE3

`pushoutgraph/patch`'s `PatchHash` (keyed BLAKE3-256,
[ADR-0209](./0209-pushout-cbor-identity-and-wire.md)) is adversarial content
addressing, not Tier 2 use: a receiver detects a tampered patch by it. It is
the exception to SD1. It rests on the collision resistance of full BLAKE3 at
256-bit output, which no known attack touches, and a move would buy margin
only. A patch names its dependencies by hash and its nodes by patch hash, so a
move changes every patch identity and every stored reference at once. That costs
little while there is no data to keep and is a flag day afterwards. A collision
or second-preimage attack on full BLAKE3, or the next change of the identity
form, reopens this.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `CODINGSTANDARDS.md` § Packages to Use & codelint `CS009` | reshaped (two-tier hash policy) | `public/gov/codelint` rule `CS009` and its testdata |
| `public/semistructured/leeway/canonform` (`DigesterI`) | added `CShake256Digester`, `NewCShake256Digester`, `CShake256DigestSize` | `canonform` golden and `hash.Hash` contract tests |
| `public/storage/recordstore/evidence` (`Scheme`, `Seal`, `Lineage`, `VerifySealItems`) | reshaped `NewScheme` default to `cSHAKE256`; added `NewCShake256Scheme`, `Seal.Scheme`, `SealBreakScheme`, `VerifySealItems`, `VerifySealItemsLineage`, `Lineage.Schemes`, `Lineage.ResolveScheme` | `evidence/anchor` (`HeadsOfLineage`), `evidence/audit/auditrec` (`VerifySeals`), `recordstore/gen` (`evidence_emit.go`) |
| `public/storage/recordstore/gen` (`Evidence.Seals`) | reshaped emitted `EvidenceSeal.Seal` to preserve `Scheme` | regenerated `evidenceseal_conv.out.go` in `trail` and `auditrec/testdata/example` |
| `public/keelson/runtime/agentrun` & `agentrunstore` | reshaped `ChainScheme` to `agentrun-chain/v5` (`cSHAKE256`); `agentrun-chain/v4` is not in `ChainLineage` | `agentrun/projection` (`corpus.golden`), `apps/chat` (`compaction-recall.golden`) |
| `public/keelson/runtime/trail` | reshaped `TrailSealScheme` to `trail-seal/v2` (`cSHAKE256`) | `trail/evidenceseal_conv.out.go`, `trail/digest_golden_test.go` |
| `public/keelson/runtime/applink` | reshaped `Mint` to `cSHAKE256` | ephemeral only; no stored format change |
| `public/keelson/runtime/trailviewer` & env registry ([ADR-0009](./0009-environment-variable-registry.md)) | added `BOXER_TRAILVIEWER_PRINCIPAL_KEY`, switched `osPrincipal` to `cSHAKE256` | regenerated `doc/env-vars.md`, `doc/env-vars.json`, `public/config/env/known_names.out.go` |

## Alternatives

- **Replace BLAKE3 everywhere, including `lading` and UI frame deduplication.**
  Rejected: `lading` pairs Go digests with ClickHouse's native `BLAKE3()` SQL
  function (ClickHouse has no FIPS 202 `SHA3-256`), and non-adversarial UI
  frame deduplication / local query caching have no long-term collision threat
  that justifies software Keccak overhead.
- **Keep `evidence.NewScheme` on BLAKE3 and require opt-in for `cSHAKE256`.**
  Rejected: leaving the shorter constructor on a round-reduced primitive would
  cause future stores to adopt BLAKE3 by accident.
- **Keep the BLAKE3 schemes as retired, verify-only lineage entries.** Built
  first, then removed: there is no data to verify with them, and they cost a
  second construction in every digest function, tests across the cut, and
  lineage-aware comparison wherever a content digest is stored without its
  scheme.
- **Use `HMAC-SHA3-256` or `SHA-512/256` in `evidence.Scheme`.** Rejected:
  `cSHAKE256` provides standardized NIST SP 800-185 domain separation (`S`)
  natively across both unkeyed digests (`ChainDigest`, `RowDigest`,
  `SealDigest`, `ContentDigest`) and keyed commitments (`Commit`) with one
  primitive and zero ad-hoc HMAC/HKDF layering.
- **Switch `canonform.NewEncoder`'s default digester in-place.** Rejected:
  existing canonical-form goldens and external callers rely on the default
  remaining `"keyed-blake3-256/v1"` unless they opt into
  `Options{Digester: canonform.NewCShake256Digester()}`.

## Consequences

### Positive

- Long-lived evidence chains, vault commitments, seal streams, and per-process
  link handles rest on 24-round `Keccak-f[1600]` in Go's standard library with
  explicit per-operation and per-scheme domain separation.
- `evidence.Scheme` has one construction, and chains and seal streams can cross
  a later scheme change through the lineage.
- Vault commitment verification is constant-time (`subtle.ConstantTimeCompare`).
- `trailviewer` deployments can opt into non-reversible reviewer pseudonymization
  via `BOXER_TRAILVIEWER_PRINCIPAL_KEY` without breaking unkeyed local use.

### Negative

- `cSHAKE256` is slower in pure software than SIMD BLAKE3; digesting individual
  journal rows, seals, and handles is negligible relative to storage I/O and
  ClickHouse inserts, but bulk hashing of multi-gigabyte blobs stays on Tier 2
  (`blake3`).
- ClickHouse SQL cannot directly recompute `cSHAKE256` digests; verification
  of `cSHAKE256` chains and seals runs in Go (which was already true for keyed
  BLAKE3 in `evidence.Scheme`).
- A reviewer's marks before and after the upgrade carry two references (SD6).
- Journals under `agentrun-chain/v4` and trail runs under `trail-seal/v1` no
  longer verify: they break at their first row or seal, with the reason
  `scheme`.

### Neutral

- `Scheme.Name()` embeds the digester prefix (`cshake256/v1/…`), so rows,
  seals, and anchors remain self-identifying across scheme versions.
- `trail.ContentDigest` and `recordstore.SQLDigest` remain 128-bit BLAKE3
  correlation digests under Tier 2.

## Migration — Tier 1

- **Breaks.** `evidence.NewScheme(name)` names `"cshake256/v1/" + name` where it
  named `"keyed-blake3-256/v1/" + name`. Stored `agentrun-chain/v4` and
  `trail-seal/v1` rows do not verify, and chat exports and endorsements
  recorded before the move do not match.
- **Path.** Reset the journal, vault, trail and anchor tables with the upgrade.
  An external store on `evidence.NewScheme` bumps its scheme version (`vN` to
  `vN+1`) and resets likewise; one that has rows to keep has to carry the BLAKE3
  construction itself. Sealed stores generated with `recordstore/gen` regenerate
  their `evidenceseal_conv.out.go` so `EvidenceSeal.Seal` preserves `Scheme`.
- **Regeneration.** Re-run `TestGenerateTrailStore -update` in
  `public/keelson/runtime/trail`, `TestGenerateExampleStore` in
  `public/storage/recordstore/evidence/audit/auditrec/testdata/example`,
  `env gen-docs` for `BOXER_TRAILVIEWER_PRINCIPAL_KEY`, and update
  `public/keelson/runtime/agentrun/projection/testdata/corpus.golden` and
  `apps/chat/testdata/preserve/compaction-recall.golden`.
- **Old shape.** Nothing is kept. `canonform.NewBlake3Digester` stays as the
  canonical record form's default digester (SD2).

## Verification plan — Tier 1

- **Lane.** Default `go test -tags="$(cat ./tags)"` across `canonform`,
  `evidence/...`, `agentrun/...`, `headstore`, `trail`, `applink`,
  `trailviewer`, `loopback`, `sealed`, `kafka/cli`, `apps/chat`,
  `gov/codelint`, `gov/adrindex`, `gov/doclint`, and `public/app` (env-var
  doc/known-names pin).
- **What would fail.**
  - `canonform` unit and golden tests fail if `CShake256Digester` alters
    digests or violates `hash.Hash` non-destructive `Sum` / `Reset` semantics.
  - `evidence` lineage and seal-lineage tests fail if rows or seals of a retired
    scheme stop verifying beside current ones, if distinct operations collide on
    domain separation, or if an unknown seal scheme fails to report
    `SealBreakScheme`.
  - `trail/digest_golden_test.go` fails if the pinned `trail-seal/v2` digests
    drift.
  - `agentrun`'s scheme-cut test fails if a run seed, an entry's bodies or the
    repair of a lagging run row stops following the scheme the lineage and the
    entry name.
  - `gov codelint`, `gov doclint`, and `gov adrindex --check` fail on policy,
    link, or index drift.
- **Gap.** No store retires a scheme today, so a table that crosses a cut is
  covered by in-memory tests with a made-up retired scheme only.

## Status

Proposed 2026-12-27.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0009: Environment variable registry](./0009-environment-variable-registry.md)
- [ADR-0082: imzero2 remote session auth and TLS](./0082-imzero2-remote-session-auth-tls.md)
- [ADR-0201: Leeway canonical record form](./0201-leeway-canonical-record-form.md)
- [ADR-0240: Adhoc datasets v2 sealed store](./0240-adhoc-datasets-v2-sealed-store-owned-capability.md)
- [ADR-0314: Tamper-evident records, chain digests, and anchored heads](./0314-tamper-evident-records-chain-digests-and-anchored-heads.md)
- [ADR-0320: Journal bodies in a vault](./0320-journal-bodies-in-a-vault-committed-to-the-chain-under-a-per-entry-key.md)
- [ADR-0325: The journal's canonical form](./0325-the-journals-canonical-form-is-the-canonical-wire-over-its-rows.md)
- [ADR-0327: Evidence as a record-store profile](./0327-evidence-as-a-record-store-profile-chain-vault-marks-seals-and-anchors-any-store-opts-into.md)
- [ADR-0350: Trail viewer](./0350-a-trail-viewer-one-system-app-over-the-marts-a-case-a-window-a-verdict-and-review-marks.md)
- [ADR-0409: Boxer links](./0409-links-carry-an-operation-call-one-boxer-scheme-the-host-follows-a-target-the-link-names-and-a-handle-that-keeps-the-authors-grant.md)
- [CODINGSTANDARDS.md](../../CODINGSTANDARDS.md)
- NIST FIPS 202 (SHA-3 Standard) and NIST SP 800-185 (SHA-3 Derived Functions: cSHAKE, KMAC, TupleHash, and ParallelHash)
- Sitong Yuan and Hongbo Yu, *Practical Collision Attacks on 38-Step SHA-512*, IACR ePrint 2026/3595 (December 2026), https://eprint.iacr.org/2026/3595
- IACR ePrint 2026/1120, first 38-step collision attack on SHA-256 and SHA-512 (theoretical), https://eprint.iacr.org/2026/1120
- *Free State Words, Claws and Lists: A Collision Attack on 39-Step SHA-256 in One MiB*, arXiv:2611.38903, https://arxiv.org/abs/2611.38903
- IACR ePrint 2023/299, boomerang attacks on the keyed permutations of the BLAKE family, https://eprint.iacr.org/2023/299
