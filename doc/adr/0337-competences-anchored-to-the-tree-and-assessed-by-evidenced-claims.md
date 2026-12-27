---
type: adr
status: proposed
date: 2026-10-26
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0337: competences are anchored to the tree and assessed by evidenced claims — three roots, a committed catalog

## Context

[ADR-0168](./0168-capmap-business-capability-corpus.md) established boxer's
competence corpus: a Markdown vault parsed into competences and relations,
exposed as three in-process SQL introspection tables (`keelson('competence')`,
`keelson('competencesection')`, and `keelson('competencerelation')`), stored in
the `boxer.facts` ClickHouse table, browsed as a treemap, and checked by
relation-lint queries. On 2026-08-15, ADR-0168 also set a scope boundary: every
competence carried the `255` not-assessed sentinel for `maturity` and `pain`,
leaving capmap as a structure-and-prose catalog without scoring lenses.

Three problems prompted revisiting that boundary:

- **The original catalog disappeared from clean checkouts.** ADR-0168 §SD7
  git-ignored the entire `doc/competences/` directory to defer publishing
  decisions for two external catalogs. The `boxer` catalog itself had no
  publication restriction, so ignoring it left fresh checkouts with only
  `README.md`. Recovering it via `boxer capmap dump` (ADR-0168 §SD11) requires
  a populated database store, and no record confirms one was ever loaded.
- **The codebase outgrew the August 2026 catalog.** Roughly half of the
  decision record postdates that catalog, including the entire single-person
  agent cell ([ADR-0307](./0307-threat-model-for-an-interactive-single-person-cell.md)
  and related records).
- **Bare scalar scores resist maintenance.** Typing a plain `0..5` integer
  records no rubric, no evidence, no assessor, and no date, and the competence
  links to no package, app, decision, or trial in the repository. Without a
  falsifiable basis, scores stay empty. Boxer enforces evidence-backed claims
  elsewhere: positioning pages drop claims lacking a `rests-on` row, and trial
  figures cite only their dated §0 summary.

The background survey
([competence-modelling-design-space-survey](../adr-background-work/competence-modelling-design-space-survey.md),
2026-10-26) reviewed enterprise-architecture capability maps (TOGAF, BIZBOK,
ArchiMate's strategy layer, vendor assessment dimensions, and Wardley evolution
stages), maturity and readiness scales (CMMI, ISO/IEC 33020, and TRL), and
boxer's own self-describing corpora. Four findings guide this decision:

- **Ratings require evidence.** CMMI appraisals separate verifiable artefacts
  from unsupported affirmations; TRL ties each rung to a concrete artefact;
  ISO/IEC 33020 rates attributes and derives a level by rule.
- **Capabilities and their realisations are distinct.** Both TOGAF and
  ArchiMate place an explicit realisation edge between a stable capability and
  the artefacts implementing it, enabling SQL joins between competences and
  runtime tables.
- **Assessment dimensions stay separate with small vocabularies.** Maturity,
  evolution stage, importance, and operational pain measure different axes and
  should never be collapsed into one number.
- **The catalog structure can be derived from the tree.** Positioning pages
  define level-2 toolbelt subsystems, their cited ADRs cluster into level-3
  competences, and repository metadata (app manifests, package declarations,
  trials, and ADRs) provides checkable evidence.

## Design space (QOC)

**Question.** Where does a competence's assessment get its truth?

**Options.**

- **O1:** bare human scalars (`maturity` and `pain` in frontmatter, with no
  basis required).
- **O2:** dimensioned human claims backed by resolvable repository anchors,
  shown beside independent evidence signals derived from the tree.
- **O3:** purely derived scores computed from anchors by rule, with no
  human-authored claims.
- **O4:** an external capability-management tool exporting into the vault.

**Criteria.**

- **C1:** maintainable by one engineer with AI assistance, without an appraisal
  team (why-boxer P6).
- **C2:** falsifiable against the repository, so overstated claims visibly
  disagree with repository artefacts.
- **C3:** round-trips through the Markdown vault and reviews cleanly as a git
  diff (ADR-0168 §SD3).
- **C4:** resilient to refactoring by anchoring to durable identifiers (ADR
  numbers, Go package paths, app IDs, doc slugs) instead of line numbers.
- **C5:** modest implementation cost (parser, vocabulary additions, and table
  providers, avoiding a new subsystem).

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 |
|----|----|----|----|----|
| C1 | +  | +  | ++ | −− |
| C2 | −− | ++ | +  | −  |
| C3 | ++ | ++ | −  | −− |
| C4 | +  | +  | +  | −  |
| C5 | ++ | +  | +  | −− |

O3 fails C3: a computed score with no author is never defended as a judgement.
O2 keeps O3's derivation as an independent signal beside each authored claim.

## Decision

We will bind each competence to the repository artefacts that realise it via
typed `realised_by` anchors resolved against the tree. We will replace bare
`maturity` and `pain` scores with dimensioned `assessment` claims backed by
resolvable anchor bases, an assessor handle, and a date. We will expose two new
keelson introspection tables (`competenceclaim` and `competenceevidence`,
making five competence tables in total) so authored claims appear beside
derived tree evidence. Finally, we will define four catalog levels across three
customer roots and commit the `boxer` catalog under
[`doc/competences/boxer`](../../doc/competences/boxer), narrowing ADR-0168
§SD7's `.gitignore` rule to external catalogs.

ADR-0168's core design stays intact: the Markdown vault remains authoritative,
data splits into competence and relation grains, body prose round-trips
verbatim, relations record resolution status, boxer's term remains
`competence`, and the CLI remains the sole vault mutation entry point.

### SD1 — A `realised_by` anchor is a relation of its own kind, resolved against the tree ✓

A competence's frontmatter may list `realised_by:` entries in `kind:key` form.
Each entry parses into a `realised-by` relation (`RelationKindRealisedBy`)
checked by a kind-specific resolver:

| Kind | Key | Resolved against |
| --- | --- | --- |
| `adr` | four-digit number | `adrcorpus` over `doc/adr`; also records the ADR's status |
| `pkg` | repo-relative Go import path or parent directory of packages | Go packages in the checkout (skipping what `go list` skips) |
| `app` | app directory name under `apps/` | live app registry when populated, else a manifest in that directory |
| `table` | `boxer.<name>` or `keelson/<name>` | facts-schema table names and introspection provider roster (unchecked when no providers are loaded) |
| `howto`, `explanation`, `positioning`, `trial` | page or trial directory slug | `doc/` tree (for trials, presence of the trial's `README.md`) |
| `env` | environment variable name | generated [`doc/env-vars.md`](../env-vars.md) (ADR-0009 registry), falling back to the in-process registry |
| `applet`, `scene`, `skill` | minted slug, scene stem without `.scene`, or skill directory name | embedded applet books, `apps/*/scenes`, and `doc/skills` |

Resolution adds a fifth state to ADR-0168 §SD2's four: **`unchecked`**, used
when a resolver's target corpus is unreachable in the current process (matching
keelson providers' empty-instead-of-erroring convention). An anchor naming a
retired ADR (`withdrawn`, `superseded`, or `deferred`) still resolves as
`direct`, records `target_status`, and surfaces in lint reports so reviewers
can spot stale competence claims.

Rejected alternatives: prefixed Obsidian wikilinks (anchors are machine-checked
references, not vault notes, and must not dangle in Obsidian) and file-line
paths (violates the detail-budget rule against fragile line references).

### SD2 — Assessment is a list of claims, each with a dimension, a rating, a basis, an assessor and a date ✓

```yaml
assessment:
  - dimension: readiness
    rating: 7
    basis: [adr:0223, adr:0234, howto:watchbill-jobs]
    by: "<handle>"
    at: 2026-10-26
```

Dimensions use a small registered vocabulary following
[ADR-0158](./0158-app-classification-topics-keywords-kind.md): adding a
dimension is a registry entry, while changing an existing scale requires an
ADR. Four initial dimensions are registered:

1. **`readiness`** (rungs 1–9, adapted from software TRL to boxer artefacts):

   | Rung | Meaning |
   | --- | --- |
   | 1 | Named in a Context section or background survey |
   | 2 | Decided in an accepted ADR, milestones open |
   | 3 | Partially built, default-lane unit tests pass |
   | 4 | Built end to end behind a user or programmatic interface |
   | 5 | Exercised against the real engine (integration lane or headless scene) |
   | 6 | Documented for a consumer (how-to or explanation) |
   | 7 | Positioned, with every clause resting on a decision record |
   | 8 | Measured by a trial's §0 citable claim |
   | 9 | Operated as the toolkit's own workload with facts to show it (why-boxer P4) |

   A person claims a rung with a `basis` naming the supporting artefacts.
   `competenceclaim` also exposes `supported_rung` derived from the competence's
   anchors (SD3); disagreement between claimed and supported rungs appears as a
   review row, never a parse error.

2. **`evolution`** (`genesis`, `custom`, `product`, `commodity`): Wardley
   evolution stage describing what kind of component the competence is in the
   world (orthogonal to maturity).
3. **`importance`** (`foundational`, `differentiating`, `innovating`): strategic
   reason the toolkit maintains the competence.
4. **`pain`** (`0..5`): operational friction scale (`0` none, `1` known rough
   edge, `2` costs maintainer time monthly, `3` weekly, `4` blocks a consumer
   without a workaround, `5` blocks the toolkit's own workload).

Validation rules distinguish syntax errors from judgement findings:

- An unregistered dimension or out-of-scale rating fails the parse like
  malformed frontmatter.
- Judgement issues (empty `basis`, missing `by` or `at`, unresolved basis
  anchor, anchor to a retired ADR, or duplicate claim on the same dimension)
  are recorded in `problems` on the claim and surfaced by lint instead of
  blocking parse. Each basis anchor also produces a `basis` relation
  (`RelationKindBasis`) so anchor resolution applies uniformly.
- Omitting a dimension leaves it *unassessed*, retiring the `255` sentinel for
  new notes. Legacy bare `maturity:` and `pain:` keys remain readable for older
  vaults and are written back only when a non-sentinel value was recorded.

Rejected alternatives: a separate *target maturity* field (action plans live in
ADRs and tags) and per-competence ISO/IEC 25010 quality grades (whole-product
assessments already track those).

### SD3 — Evidence is derived from the tree in `competenceevidence` and never written as a claim

Two new introspection tables join ADR-0168's three (`competence`,
`competencesection`, and `competencerelation`), making five competence tables
in total:

- **`competenceevidence`** (`competenceevidenceProvider` over
  [`public/gov/capmapanchors/evidence.go`](../../public/gov/capmapanchors/evidence.go)):
  emits one row per competence per signal read off its resolved `realised_by`
  anchors. Eight checkout-only signals are implemented:
  - `anchored` (resolution status, supporting rung 1)
  - `decision` (ADR status, rung 2 when `accepted`)
  - `milestones` (sub-item done/total tally, rung 3 partial or rung 4 all done)
  - `tests` (file walk for default and `//go:build integration` tests, rung 3
    or rung 5)
  - `surface` (`app` / `applet` at rung 4, `scene` at rung 5)
  - `documented` (`howto` / `explanation` at rung 6)
  - `positioned` (`positioning` page at rung 7)
  - `measured` (`trial` directory at rung 8)

  Because rung 9 (operated as the toolkit's own workload) requires live runtime
  facts instead of a checkout, derived evidence caps at `MaxDerivedRung = 8`.
  Three additional store- or snapshot-backed signals (`coverage_pkgs`,
  `app_operations`, and commit recency) are deferred (see `## Deferrals`).

- **`competenceclaim`** (`competenceclaimProvider` in
  [`public/keelson/runtime/introspect/providers/capmap.go`](../../public/keelson/runtime/introspect/providers/capmap.go)):
  exposes one row per competence per assessment claim, including `problems` and,
  for `readiness` claims, `supported_rung` computed in Go via
  `capmapanchors.SupportedRung` using ISO/IEC 33020's contiguous-rung rule (the
  highest rung whose lower rungs all have supporting signals).

`competenceevidence` reports facts found in the tree. It never writes back into
the vault, never averages signals, and returns empty rows when a corpus is
unreachable. Showing claims beside signals in SQL applets (`comp-evidence` and
updated existing lenses) waits for M4.

Rejected alternative: writing derived readiness ratings back into vault files.
Unlike `similar:` prose distances, tree evidence shifts with every commit and
belongs in live introspection tables, not committed Markdown.

### SD4 — The levels are defined for this tree, and the catalog has three roots ✓

- **Level 1 (root):** one root per distinct customer type: **toolbelt** (a
  consumer of boxer packages and apps), **cell** (an operator running agents
  inside the single-person cell), and **practice** (the repository maintainer).
- **Level 2 (subsystem):** matches the
  [positioning README](../explanation/positioning/README.md) criteria (distinct
  customer, nameable external alternative, enough ADRs to populate a `rests-on`
  table). Toolbelt level-2 nodes follow the positioning set plus its deferred
  pages; cell and practice level-2 nodes derive from the cell ADRs and
  [`doc/ENGINEERING_PRACTICES.md`](../ENGINEERING_PRACTICES.md).
- **Level 3 (competence):** a capability a customer could adopt independently,
  typically backed by one to several ADRs.
- **Level 4 (building block):** a shared component reused across multiple
  level-3 competences, where multiple parents are expected.

Names state *what* the competence provides, avoiding package names, ADR
numbers, roles, or initiatives, with disjoint siblings.

Rejected alternative: a single root placing `cell` and `practice` under
`toolbelt`. They serve distinct customers, and `cell` spans five toolbelt
subsystems.

### SD5 — The boxer catalog is committed; the ignore rule narrows to the catalogs §SD7 was written for

[`doc/competences/boxer`](../../doc/competences/boxer) is versioned in git.
[`.gitignore`](../../.gitignore) continues to exclude every other subdirectory
under `doc/competences/` so the two non-public catalogs ADR-0168 §SD7 excluded
remain untracked, and [`doc/competences/README.md`](../../doc/competences/README.md)
documents the narrowed rule.

Versioning the catalog prevents accidental loss on clean checkouts. It also
enables CI to run `boxer capmap parse` against real notes and lets
[`apps/sqlapplet/sqlapplet_bookcapmap_test.go`](../../apps/sqlapplet/sqlapplet_bookcapmap_test.go)
test competence lenses against the real catalog instead of a temporary fixture
(both steps remain open in M5).

Because competence notes use the vault's own frontmatter schema instead of the
Diátaxis documentation schema, [`scripts/ci/lint/gov-gate.sh`](../../scripts/ci/lint/gov-gate.sh)
passes `--exclude 'doc/competences/'` to `doclint`. Extending `doclint` with a
`type: competence` schema was rejected to avoid splitting vault lint rules
across two linters.

### SD6 — Lifecycle is derived, not authored; sections get a recommended outline ✓

The sixteen legacy `lifecycle_*` keys remain readable for older vaults (keeping
ADR-0168's round-trip tests intact) and are not authored for the `boxer`
catalog, where lifecycle state follows from readiness claims and anchored ADR
statuses.

[`doc/competences/README.md`](../../doc/competences/README.md) recommends five
H1 prose sections (*Scope*, *Mechanisms*, *Evidence*, *Boundaries*, *Standards*)
without parser enforcement, preserving ADR-0168 §SD5's free-heading rule.

### SD7 — Encoding: memberships appended, and the assessment carried as attributes grouped by the dimension ✓

[`public/gov/capmapvocab`](../../public/gov/capmapvocab) appends five new
memberships after ADR-0168's twenty-fourth ordinal:

- `MembRelTargetStatus` for an anchor relation's resolved target status
  (`realised-by` and `basis` reuse the existing `MembRelKind` symbol
  membership).
- Four assessment memberships (`MembCompClaimRating`, `MembCompClaimBy`,
  `MembCompClaimAt`, and `MembCompClaimBasis`), each stored as a mixed
  low-cardinality reference attribute keyed by the assessment *dimension* as
  its high-cardinality parameter.

Grouping by dimension eliminates a separate claim ordinal and enforces one
stored claim per dimension; any duplicate dimension on the same competence is
flagged (`ClaimProblemDuplicateDimension`) and skipped by the facts encoder
([`public/gov/capmapfacts/capmapfacts.go`](../../public/gov/capmapfacts/capmapfacts.go)).
Empty-basis claims remain flagged in `problems` and are still stored in
`boxer.facts`.

Because each leeway dynamic-membership tuple owns its section within one DTO
([ADR-0103](./0103-leeway-marshall-dynamic-membership-tuples.md)),
`CompetenceClaims` places ratings in the symbol section, assessors in the
string-array section, and dates in the time-array section. `CompetenceClaimBases`
is a separate component on the same row sharing the symbol section (matching
`CompetenceTags`). The generated component codecs (`load`, `dump`, and the SQL
read handles in [`public/gov/capmapfacts/read.go`](../../public/gov/capmapfacts/read.go))
round-trip all new fields.

Storing each claim as a single structured tuple under
[ADR-0326](./0326-tuple-elements-carry-parameters-and-tuple-kinds-read-in-readrow.md)
is deferred to avoid introducing a separate data-format break in this change
(see `## Deferrals`).

### Milestones

- **M0 — the skeleton reviewed.** ✓ The survey's §11 skeleton merged and split
  into level 1–2 roots/subsystems and level-3 competence names.
- **M1 — parser and renderer.** ✓ `realised_by`, `assessment`, `realised-by`
  and `basis` relation kinds, resolvers with `unchecked`, legacy
  `maturity`/`pain` kept read-only, and parse-render round-trip tests.
- **M2 — vocabulary and encoding.** ✓ Appended memberships, component codecs,
  golden name-to-ID table, `load`/`dump`, and SQL read handles.
- **M3 — evidence and claim providers.** ✓ `competenceclaim` and
  `competenceevidence` providers with 8 checkout-only signals and Go-computed
  `supported_rung`, plus updated provider roster tests.
- **M4 — lenses.** Update `comp-lint` (unresolved anchors, retired ADRs,
  claim problems) and `comp-overview` (claims per dimension instead of legacy
  scores), and add `comp-evidence` showing claims beside signals.
- **M5 — catalog versioned and gated.** `.gitignore` narrowing, `doclint`
  exclusion, and `README.md` are in place; wiring `boxer capmap parse` as a CI
  gate and re-pointing `sqlapplet_bookcapmap_test.go` off its temporary fixture
  remain.
- **M6 — the catalog written.** ✓ 197 notes written under
  [`doc/competences/boxer`](../../doc/competences/boxer) (2026-10-26) across
  all three roots with resolving anchors and agent-drafted readiness claims
  tagged `needs-review`.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| Vault front-matter contract ([`doc/competences/README.md`](../../doc/competences/README.md)) | Added `realised_by`, `assessment`; `maturity`, `pain`, and `lifecycle_*` become read-only | parser, renderer, parse-render tests, vault README |
| `capmapcorpus` relation kinds and resolutions | Added `realised-by` (`RelationKindRealisedBy`), `basis` (`RelationKindBasis`), and fifth resolution `unchecked` | `competencerelation` column values, lint lens, `ParseResolution` |
| `capmapvocab` memberships | Appended five memberships after ordinal 24 (ADR-0168 §SD6) | golden name-to-ID test, `capmapfacts` codecs, SQL read handles |
| keelson table-name namespace ([ADR-0094](./0094-keelson-introspection-tables.md)) | Added `competenceclaim` and `competenceevidence` (five competence tables total) | `RegisterStatic` and provider roster test |
| keelson `competence` table columns | Added `claim_count` and `dimensions`; legacy `maturity` and `pain` stay read-only until M4 updates the lenses | applet book buffers, corpus gate |
| keelson `competencerelation` table columns | Added `target_status`; `resolution` adds `unchecked` | lint lens |
| Applet ID namespace ([ADR-0132](./0132-sqlapplet-sql-defined-applets.md)) | Planned: `comp-evidence` (M4) | cross-book slug-collision test |
| `.gitignore` and `doclint` path filter | Narrowed `.gitignore` to non-boxer catalogs; excluded `doc/competences/` from `doclint` | vault README, applet corpus-gate test fixture |
| `boxer capmap parse` | Exits non-zero on unresolved anchors and claim problems when invoked as a gate | planned CI step (M5) |

## Alternatives

- **Keep the 2026-08-15 scope line and port nothing:** rejected because the
  original vault was lost from clean checkouts and half of the codebase lacked
  competence coverage.
- **Populate bare `maturity` and `pain` scalars:** rejected in the QOC because
  unanchored scalars cannot be checked or defended against repository state.
- **Generate the catalog solely from repository metadata with no Markdown
  vault:** rejected because metadata supplies a skeleton instead of customer
  scope, boundaries, or reviewable diffs (ADR-0168 §SD3).
- **Model anchors as Obsidian wikilinks to reference notes:** rejected because
  ADR-0168 excludes reference trees from the slug namespace and ADRs or Go
  packages are not vault notes.
- **Declare competences inside per-package `packageprops`:** rejected because
  the relation is many-to-many (one package serves multiple competences, and
  one competence spans multiple packages); `packageprops` stays a target corpus
  for anchor resolution.

## Consequences

### Positive

- Competence notes become falsifiable against the tree: unresolved anchors,
  missing claim bases, retired ADR references, and claimed rungs exceeding
  supported rungs are all queryable.
- Storing `realised_by` relations enables SQL joins between competences and
  apps, packages, tables, and ADRs in `boxer.facts`.
- Versioning `doc/competences/boxer` makes changes reviewable as git diffs and
  ensures clean checkouts contain the real catalog.
- Splitting into three customer roots (`toolbelt`, `cell`, `practice`) gives
  agent-cell and maintainer work clear homes.

### Negative

- Authoring cost increases: each note requires typed anchors and at least one
  evidenced claim (the 2026-10-26 catalog grew to 197 notes, roughly double the
  August 2026 skeleton).
- Anchor resolvers read multiple repository corpora, so renaming a doc slug or
  package path breaks vault lint even when Go builds succeed.
- Retiring the legacy `maturity` and `pain` columns in M4 requires rewriting
  the three existing competence applet buffers in the same change.
- Committing the vault to a public repository requires enforcing privacy hygiene
  (no private repo names, personal paths, or real names) during diff review.

### Neutral

- Legacy `maturity` and `pain` frontmatter keys remain readable indefinitely so
  older vaults keep parsing without data loss.
- `competenceevidence` packages joins a user could write by hand so lenses do
  not duplicate derivation logic.

## Migration — Tier 1

- **Breaks:** none before M4. `competence` keeps `maturity` and `pain`, and all
  new tables and columns are additive. When M4 retires those columns, buffers
  referencing them fail the applet corpus gate and must be updated in the same
  commit. Because natural keys stay unchanged (slug), existing `boxer.facts`
  rows read back without re-keying.
- **Path:** M1 adds parsing and rendering, M2 appends memberships and
  regenerates codecs, and M3 adds the two providers. M4 then updates the
  competence lenses while retiring legacy score columns, and M5 finishes CI
  parse gating and switches the corpus-gate test off its temporary fixture.
- **Regeneration:** `capmapfacts` component codecs and SQL read handles; no FFI
  boundary changes.
- **Old format:** `maturity`, `pain`, and `lifecycle_*` stay readable
  indefinitely and are omitted when writing new `boxer` catalog notes.

## Verification plan — Tier 1

- **Lanes:**
  - Default `go test`: anchor parsing and resolution against fixture trees,
    each resolver's `unchecked` path, claim validation rules (empty basis,
    unresolved basis, retired ADR, unknown dimension, duplicate dimension),
    parse-render round-trips, golden membership ordinals, and provider
    snapshots (`competenceclaim`, `competenceevidence`, `SupportedRung`).
  - `//go:build integration`: `boxer capmap load` and `dump` round-tripping
    claims and anchors against a scratch ClickHouse instance.
  - Applet corpus gate and CI `boxer capmap parse` gate against
    `doc/competences/boxer` (pending M4 and M5 completion).
- **Failure conditions:**
  - A resolver silently reporting `direct` for an invalid anchor (caught by
    negative fixtures for every kind).
  - An unknown dimension or out-of-range rating silently passing parse.
  - Duplicate-dimension claims reaching `boxer.facts` (skipped in
    `capmapfacts.go`, whereas empty-basis claims are recorded in `problems` and
    still loaded).
  - A lens buffer querying an absent column (caught by the applet corpus gate).
- **Gap:** nothing proves a human readiness claim is accurate. A claimed rung
  above `supported_rung` is surfaced for review, matching O2's choice over O3.

## Deferrals

Each deferral names a concrete trigger:

- **Store- and snapshot-backed evidence signals (`coverage_pkgs`,
  `app_operations`, and commit recency):** deferred from `evidence.go`'s
  initial 8 checkout-only signals because each requires a loaded snapshot or
  live store without changing the rung rule. Trigger: lenses or reviews needing
  coverage percentages, operation counts, or staleness age beside readiness
  rungs.
- **Assessment claims as an ADR-0326 tuple kind:** trigger is a second consumer
  reading claims directly from `boxer.facts` rows or a non-scalar claim field.
- **Anchor-overlap similarity (Jaccard over `realised_by` sets)** alongside
  normalized compression distance (`similar:`): trigger is a merge review where
  prose similarity fails to explain why two competences overlap.
- **Failing CI when claimed readiness exceeds `supported_rung`:** trigger is
  completing the first human review pass over the `needs-review` catalog so
  failures flag regressions instead of initial drafts.
- **Porting prose from the August 2026 vault:** trigger is recovering a copy
  from another checkout or facts store.
- **Resolvers for downstream repositories' own corpora**
  ([ADR-0179](./0179-downstream-consumption-gate-and-skeleton.md)): trigger is a
  downstream repository adopting the vault format.

## Status

Proposed (awaiting review by the code owner). Written 2026-10-26 against the
measurements in the background survey's §2. Partially implemented:

- **Complete:** M0 (skeleton), M1 (parser, renderer, resolvers), M2 (vocabulary
  and `boxer.facts` encoding), M3 (`competenceclaim` and `competenceevidence`
  providers with 8 checkout-only signals and Go-computed `supported_rung`), and
  M6 (197 notes committed in [`doc/competences/boxer`](../../doc/competences/boxer)
  on 2026-10-26 with resolving anchors and agent-drafted claims tagged
  `needs-review`).
- **Partial (M5):** `.gitignore` narrowing, `doclint` exclusion in
  [`scripts/ci/lint/gov-gate.sh`](../../scripts/ci/lint/gov-gate.sh), and
  [`doc/competences/README.md`](../../doc/competences/README.md) are in place;
  wiring `boxer capmap parse` into CI and re-pointing
  [`apps/sqlapplet/sqlapplet_bookcapmap_test.go`](../../apps/sqlapplet/sqlapplet_bookcapmap_test.go)
  off its temporary fixture remain.
- **Unimplemented (M4):** updating existing competence lenses to read
  `competenceclaim` and adding `comp-evidence`.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [Competence modelling design-space survey](../adr-background-work/competence-modelling-design-space-survey.md): enterprise-architecture literature, readiness scales, diagnosis, and derived skeleton.
- [ADR-0168](./0168-capmap-business-capability-corpus.md): competence corpus foundation (§SD7 ignore rule narrowed and 2026-08-15 scope line lifted here).
- [ADR-0158](./0158-app-classification-topics-keywords-kind.md): registered-vocabulary pattern reused for assessment dimensions.
- [ADR-0080](./0080-packageprops-per-package-declarations.md), [ADR-0169](./0169-continuous-coverage-keelson.md), and [ADR-0092](./0092-adr-overview-tool.md): package properties, coverage, and ADR tables referenced by anchors and evidence.
- [ADR-0307](./0307-threat-model-for-an-interactive-single-person-cell.md): single-person agent cell described by the `cell` root.
- [ADR-0326](./0326-tuple-elements-carry-parameters-and-tuple-kinds-read-in-readrow.md): parameterized tuple kinds (deferred encoding option for claims).
- [Positioning README](../explanation/positioning/README.md): level-2 subsystem definition and `rests-on` rule.
- [Trials README](../trials/README.md): §0 citable claim rule.
