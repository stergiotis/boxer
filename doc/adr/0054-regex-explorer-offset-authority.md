---
type: adr
status: accepted
date: 2026-04-23
reviewed-by: "p@stergiotis"
reviewed-date: 2026-06-21
---

# ADR-0054: Regex Explorer Match-Offset Authority

> **Amendment 2026-07-25 — transport, tab inventory, the known-difference ledger, and the debounce that never shipped.**
> Five parts of this ADR no longer describe the code. Recorded here rather than edited in place, per the append-only rule.
>
> **1. SD7 is superseded — the transport is the chlocalbroker, not `os/exec`.** SD7 describes spawning a fresh `clickhouse local --query … --format ArrowStream` per query through `os/exec`. The app now publishes on the capability subject `ch.local.exec.regex_explorer` and a pre-spawned pooled worker answers (ADR-0028 §SD9); no subprocess management remains in the package. The consequences SD7 argued for still hold — no server, no auth, no network, wall-clock-only timing — and cold-start cost is now amortised across the pool rather than paid per query. The `Format: "ArrowStream"` request travels with the publish, so the SQL builders emit no `FORMAT` clause.
>
> **2. The four-tab table is wrong in two rows.** As shipped: **Test** (renamed **Preview (Go)**) is a Go-only surface that highlights matches and breaks out capture groups, and issues no SQL at all; **List** runs `extractAll`, plus `extractAllGroups` when the pattern captures; **Replace** runs `replaceRegexpAll`; **Multi** is not a tab — it renders inline beneath the multi-pattern input, because unlike the other three it owns its own input and a tab would separate the input from its results. That asymmetry is deliberate, not an oversight.
>
> **3. SD1 gains a known-difference ledger, because a binary tripwire could not work.** `tripwireCase` now carries a `KnownDrift` note; a case that declares one is still evaluated and logged, but its disagreement is counted as *known* rather than lighting the DRIFT indicator. This was forced by discovering that the original ten-case corpus already contained a permanent divergence — `group-capture` — so the indicator had read DRIFT since the day it was written and could never signal anything else. Two differences are now documented:
>
> - **`extractAll` returns capture group 1, not the full match, whenever the pattern has a capture group.** `extractAll('(x) (yz)', '\(([^)]+)\)')` is `['x','yz']` where Go's `FindAllString` gives `["(x)","(yz)"]`. This is the most load-bearing difference for this app: the List tab renders `extractAll` output directly while the Preview tab highlights full matches, so the List tab now states the caveat and shows the `extractAllGroups` breakdown alongside.
> - **Empty-match enumeration.** `extractAll('xyz','a*')` is `[]`; Go reports one zero-width match per position. RE2 specifies what matches, not how a caller enumerates repeated empty matches. The Go-side preview sides with ClickHouse (zero-width matches are filtered) because predicting ClickHouse is the product; the tripwire compares the raw engines so the difference stays visible.
>
> SD1 coverage also extends past `extractAll`: every corpus pattern is probed against VectorScan via `multiMatchAllIndices`, because the Multi tab decides which lines to send using Go's `regexp` — a *different engine's* opinion. A pattern Go accepts and VectorScan rejects fails the whole set's query, so that mismatch is now reported as drift in its own right.
>
> **4. SD5 is now testable.** Capture-group display was specified across this ADR, the package doc, and the cheatsheet, but never implemented — the painter only ever called `FindAllStringIndex`, so group offsets were computed nowhere and SD5's numbering-parity assumption had nothing to compare. The Preview tab now uses `FindAllStringSubmatchIndex` and paints per-group tints with byte ranges, which is what C2's "engine fidelity" rating assumed all along.
>
> **5. Criterion C1's 300 ms debounce never existed, and is no longer wanted.** No timer was ever implemented; every keystroke dispatched up to four queries. Rather than adding one, dispatch became *level-triggered*: each frame states the input fingerprint each lane should hold results for, and a lane converges. At most one run per lane is in flight, so the query rate is bounded by query latency instead of keystroke rate — twenty characters typed during one round-trip produce exactly one follow-up query, for the twentieth. This also fixes the defect the edge-triggered design carried: an edit arriving while a query was in flight was dropped and never re-fired, so the UI could report `CH: match=true` for a pattern that no longer matched. A debounce would have added a fixed latency floor to every edit without fixing that.

> **Amendment 2026-10-08 — the empty-match entry was wrong, the dot default was missing, SD1 now checks a model, and the tabs are reorganised around ClickHouse's functions.**
> Corrects point 3 of the 2026-07-25 amendment; checked against clickhouse-local 26.9.
>
> **1. `extractAll` does not skip zero-width matches — it stops at the first one.** The earlier entry generalised from `extractAll('xyz','a*') = []`, where every match is empty. With a real match after the empty one, the difference shows: `a*` over `xaay` is `[]`, not `['aa']`, and `\w*` over `ab cd` is `['ab']` — `extractAll` also stops on the zero-width match abutting a match, which Go's `FindAll` discards. Filtering zero-width matches therefore did not predict `extractAll`, and the List tab could disagree with the preview with no explanation. `countMatches` counts the non-empty matches. `extractAllGroups` agrees with `FindAll` until an empty match is in play and then follows rules of its own — it reports the empty match abutting a match, steps one byte (not one character) past an empty match, and never matches at the end of the text — so the app predicts it only where no empty match is met, and says so where it declines.
>
> **2. ClickHouse compiles RE2 with dot-matches-newline on; Go does not.** `match('a\nb','a.b')` is 1 in ClickHouse, and VectorScan behaves the same. With the dot-all box clear, the preview and every ClickHouse surface disagreed over any haystack with a newline. The app now states the dot flag in every pattern it sends, `(?s)` or `(?-s)`, so both engines read one pattern; the box defaults to on, ClickHouse's own default.
>
> **3. SD1 checks the app's model of ClickHouse, not only the raw engines.** The app predicts `extractAll`'s output in Go — the `FindAll` enumeration cut at ClickHouse's stop, capture group 1 when the pattern captures, ClickHouse's dot default. That prediction is what users read, so a case where it misses ClickHouse is drift. The raw comparison stays: a raw difference is *known* only when a `KnownDrift` note documents it and the model accounts for it, and drift otherwise. The corpus gains cases for both corrections, and an integration test compares the model with ClickHouse for every predicted function over a grid of empty-matchable and context-sensitive patterns in one query. The playground hand-off numbers Go's non-empty matches, which `extractAll` returns a prefix of, so the join shows where it stopped.
>
> **4. The tab inventory of point 2 above changes again.** Three plain tabs (a selector, not a dock — the dock's close and collapse controls read as actions that lose the results) under the pattern and haystack, which now sit together: **Matches** (Go's highlighting and capture groups), **ClickHouse functions** (one row per function — `match`, `countMatches`, `extract`, `regexpExtract`, `extractAll`, `extractAllGroups`, `replaceRegexpOne`, `replaceRegexpAll` — with ClickHouse's value, the model's prediction where there is one, and the expression to copy; this replaces List, Replace and the status bar's `match`), and **Multi-pattern (VectorScan)**. Multi becomes a tab without giving up what kept it inline: its input moved into the tab with it, so input and results stay together. When VectorScan refuses one line the app asks again line by line, marks the refused line with ClickHouse's message, and still reports hits for the rest. The playground hand-off moved into the functions tab, disabled with a reason when there is nothing to hand off.

## Context

The regex-explorer demo app ([`public/thestack/imzero2/egui2/demo/apps/regex_explorer/`](../../public/thestack/imzero2/egui2/demo/apps/regex_explorer)) lets a user type a pattern and a haystack, runs the regex through a [`clickhouse local`](https://clickhouse.com/docs/en/operations/utilities/clickhouse-local) subprocess (invoked via `os/exec` with `--format ArrowStream`, stdout piped into an Arrow IPC reader), and paints inline-highlighted matches on the haystack text widget using egui Atoms' `StyledTextColored`. Four tabs:

| Tab     | SQL primitive                              | Engine     |
|---------|--------------------------------------------|------------|
| Test    | `extractAllGroups(h, p)`                   | RE2        |
| List    | `extractAll(h, p)`                         | RE2        |
| Replace | `replaceRegexpAll(h, p, r)`                | RE2        |
| Multi   | `multiMatchAllIndices([h], [p1, p2, …])`   | VectorScan |

Inline highlighting requires `(start_byte, end_byte)` pairs per match and per capture group. ClickHouse's `extractAll*` family returns captured *substrings*, not offsets. Getting offsets server-side requires a per-match `position` / `positionUTF8` or a custom `arrayMap(m -> position(h, m), matches)`, with edge cases (repeated matches, capture inside capture, UTF-8 vs byte offsets) that do not cleanly survive the SQL round-trip.

Go's [`regexp`](https://pkg.go.dev/regexp) package implements RE2 syntax (minus `\C`) and RE2's linear-time matching guarantee — per the package overview: *"it is the syntax accepted by RE2 and described at https://golang.org/s/re2syntax, except for \C"*. ClickHouse's single-pattern regex functions use the [RE2 C++ library](https://github.com/google/re2) directly — per the ClickHouse docs on `match` / `extract`: *"This function uses the RE2 regular expression library"*. The two are independent implementations of the same specification. `regexp.Regexp.FindAllStringSubmatchIndex` returns `(start, end)` pairs for the full match and each capture group, in one call, at Go's in-process speed.

VectorScan has no Go port in this repo, nor is one planned; but `multiMatchAllIndices` already returns per-pattern hit indicators without needing offsets — the Multi tab's result UI is a "which patterns hit" list, not inline highlighting.

The question this ADR settles: when the UI needs byte offsets, who computes them?

### Why this decision is non-obvious

A naive design picks ClickHouse as the single source of truth — "the tool exists to predict ClickHouse behaviour; therefore ClickHouse is the oracle for everything". That reading ignores two facts. First, interactive highlighting repaints on every debounced keystroke; every round-trip adds user-visible lag. Second, Go's `regexp` and ClickHouse's single-pattern functions target the same RE2 specification. They are independent implementations, but their syntax and linear-time guarantee are the same — so in-process offset computation is specification-equivalent, not an approximation. (SD1 guards against drift between the two implementations.)

## Design space (QOC)

**Question.** Where should match-offset computation live for the regex explorer?

**Options.**

- **O1** — ClickHouse as sole authority. Extend the SQL per tab to include `arrayMap((m, i) -> (m, positionUTF8(h, m, i)), matches, arrayEnumerate(matches))`, return parallel arrays of matches-and-offsets, parse on the Go side. Same scheme for every tab, RE2 and VectorScan.
- **O2** — Go as authority for RE2 tabs; ClickHouse's `multiMatchAllIndices` for the Multi tab *(chosen)*. Server returns match strings / replacement text / pattern-hit indicators for the results surface; Go re-runs the same RE2 pattern in-process via `regexp.Regexp.FindAllStringSubmatchIndex` to derive offsets for highlighting.
- **O3** — Pre-compute everything on the client. Never ask ClickHouse for matches; run the regex locally, highlight, and use ClickHouse only as a "does it parse?" / "what would ClickHouse say on the full dataset?" oracle consulted on demand.
- **O4** — Custom ClickHouse UDF that returns `(match, start, end)` tuples. One SQL function handles every tab; the app ships with a server patch.

**Criteria.**

- **C1 — Highlight latency.** Time from keystroke to repainted highlights. Debounce is 300 ms; any additional round-trip (~10–100 ms typical, much more on a cold or remote connection) is user-visible.
- **C2 — Engine fidelity.** Do the highlighted ranges match what ClickHouse would compute in production? This is the product's reason to exist.
- **C3 — Implementation complexity.** Lines of SQL, Arrow-parsing code, memory management for arrays-of-arrays, retries on partial failure.
- **C4 — Scales to VectorScan.** Can the chosen approach extend to the Multi tab without rearchitecting?
- **C5 — Failure-mode clarity.** If ClickHouse and Go disagree on a match, is the disagreement visible to the user or silently masked?

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 |
|----|----|----|----|----|
| C1 | −  | ++ | ++ | −  |
| C2 | ++ | +  | −  | ++ |
| C3 | −  | +  | ++ | −− |
| C4 | ++ | +  | −  | +  |
| C5 | −  | +  | −  | −  |

O2 dominates on C1 (highlights repaint without the round-trip; the server query feeds the detail pane and status bar but does not gate painting), is `+` on C2 (engine-compatible RE2; see [SD1](#subsidiary-design-decisions) tripwire), is `+` on C3 (two code paths — Go `regexp` for offsets, Arrow parsing for server results — each small, with boxer helpers handling SQL construction), is `+` on C4 (Multi tab uses `multiMatchAllIndices` natively; no cross-engine offset problem), and is `+` on C5 (SD1 surfaces disagreements instead of hiding them).

O1 is tempting for the single-source story but pays a round-trip per debounce cycle and pushes edge-case handling (UTF-8 offsets, repeated matches) into SQL that Go's `regexp` already covers correctly. O3 reverses the tool's purpose — ClickHouse stops being the thing the user is predicting and becomes a bystander. O4 forks the ClickHouse deployment; unmaintained forks are a worse operational burden than extra round-trips.

## Decision

Go is the authority for match offsets in all RE2-backed tabs (Test, List, Replace). ClickHouse is the authority for the Multi tab, via `multiMatchAllIndices`' native `Array(UInt64)` return.

### Subsidiary design decisions

- **SD1 — Engine-fidelity tripwire.** A startup-time self-test runs a small fixed corpus of `(haystack, pattern, expected_matches)` tuples against both Go's `regexp` and ClickHouse (one `extractAll` per tuple) and logs any disagreement via `eh` structured logging. Divergence does not block the app but is surfaced in the status bar. Rationale: Go and ClickHouse both wrap RE2, but they pin upstream versions independently; future divergence on edge-case syntax (e.g., Unicode class support, `\p{…}` semantics) should not fail silently on the user.
- **SD2 — Parameter binding via [`marshalling.EscapeString`](../../public/db/clickhouse/dsl/marshalling/ch_marshalling_marshall.go) inlined into SQL.** `clickhouse local` does not offer an HTTP `?param_<name>=…` channel, and the SETTINGS-clause form was falsified under both transports via `clickhouse local` at Phase 1: `SELECT match({hay:String}, {pat:String}) SETTINGS param_hay='…', param_pat='…'` returns *Code 456: Substitution `hay` is not set (UNKNOWN_QUERY_PARAMETER)*. ClickHouse's SETTINGS clause is for query-level server settings (`max_execution_time` etc.); it is not a parameter-binding mechanism. Multi-statement `SET param_<name> = '…'; SELECT … {<name>:Type} …` does work, and could be layered in via `clickhouse local`'s implicit multi-statement handling, but gains nothing over inline escaping given this app's SQL shape (single `SELECT` per dispatch). The app therefore inlines escaped literals via [`marshalling.EscapeString`](../../public/db/clickhouse/dsl/marshalling/ch_marshalling_marshall.go). Example: user pattern `it's a test` becomes the SQL literal `'it\'s a test'` (boxer-tested escape of `'`, `\`, `\n`, `\t`, `\r`, `\0`), interpolated directly into the SELECT. [`passes.WriteSettings`](../../public/db/clickhouse/dsl/nanopass/passes/nanopass_passes_manipulate_setting.go) remains available for actual server settings (query caps like `max_execution_time` / `max_result_rows`) but is not used for parameter binding. The decision's core premise — that Go sees the same `pat` / `hay` strings it sends to ClickHouse — holds: both Go's `regexp` compile and ClickHouse's parse see the same pre-escape source string, so `regexp.MustCompile(pat).FindAllStringSubmatchIndex(hay, -1)` remains an accurate local mirror.
- **SD3 — One compile per unique pattern per session.** `regexp.MustCompile` is invoked lazily and cached on the app struct keyed by pattern string. A compile failure is treated as an empty match set plus a status-bar error — it does not stall the UI or the ClickHouse query. Rationale: interactive regex entry generates many invalid intermediate patterns; compile errors are the expected case, not an exception.
- **SD4 — Multi tab does not attempt offsets.** The Multi tab's output is "pattern X hit the haystack" (a pattern index, or a count), not inline highlighting. `multiMatchAllIndices` returns pattern indices, not byte offsets, and VectorScan's API is not structured for offset retrieval. A future extension that wants per-pattern highlighting is a new ADR, not an incremental change to this one.
- **SD5 — No attempt to reconcile capture-group numbering.** Both Go and ClickHouse RE2 number capture groups left-to-right by open paren. This ADR assumes parity; if a divergence is ever observed, SD1's tripwire surfaces it and a follow-up ADR decides the reconciliation rule.
- **SD6 — UTF-8 offsets everywhere.** Highlights are painted in byte offsets into the UTF-8 haystack. Go's `FindAllStringSubmatchIndex` already returns byte offsets; the egui Atoms painter slices the UTF-8 haystack by byte range. No code path operates in codepoints or grapheme clusters, avoiding a class of off-by-one bugs around multi-byte characters.
- **SD7 — ClickHouse transport via `clickhouse local` subprocess, not HTTP.** Every query spawns a fresh `clickhouse local --query ... --format ArrowStream` subprocess through `os/exec`; stdout is piped into the Arrow IPC reader, stderr is captured for error diagnostics, and wall-clock from dispatch to drain is the elapsed number shown in the status bar. Cold-start latency is ~60 ms on a warm cache, fast enough for interactive use given the per-change dispatcher is coalesced by per-query atomic flags. The trade-off vs. HTTP-backed `play.Client.ExecuteArrowStream` is explicit: (a) no server, no auth, no network, no `REGEX_EXPLORER_CLICKHOUSE_URL` env var; (b) server-side counters like `X-ClickHouse-Summary.read_rows` are not exposed by `clickhouse local`, so the status bar shows only wall-clock elapsed (ReadRows was zero on no-FROM queries anyway); (c) multi-tenant isolation comes for free because each tab dispatches its own subprocess with its own memory. The decision is demo-specific: `play.Client` remains the right choice for demos that exercise a real ClickHouse dataset (see case 5 in [`imzero2_demo_resolve.go`](../../public/thestack/imzero2/egui2/demo/carousel/imzero2_demo_resolve.go)); the regex explorer is an SQL-correctness tool, not a data tool.

## Alternatives

Rejection rationale for the top-level options is in the QOC matrix; notes below capture detail not visible in the ratings.

- **O1 — ClickHouse as sole authority.** The SQL:
  ```sql
  WITH positions AS (
    SELECT arrayMap((m, i) -> (m, positionUTF8({hay:String}, m, i)), matches, arrayEnumerate(matches)) AS mp
    FROM (SELECT extractAll({hay:String}, {pat:String}) AS matches)
  )
  SELECT mp FROM positions SETTINGS param_hay = '…', param_pat = '…'
  ```
  runs once per debounce cycle. On a 100 ms round-trip this adds 100 ms to every repaint; on a remote or cold connection, much more. The `arrayMap` with enumerated offsets handles the repeated-match case (`abab` with pattern `ab`), but every capture-group variant needs parallel scaffolding, and replace-preview needs its own scheme. Net: correct-ish but slow, and hostile to the "feels like a local tool" target.
- **O3 — Pre-compute on client.** ClickHouse becomes an oracle consulted only when the user hits "run on table". The interactive loop never talks to the server. This is *exactly* what this tool is trying not to be — the value proposition is "see what ClickHouse will do on this regex *before* you paste it into a production query". Ruled out on product scope.
- **O4 — Custom UDF.** Clean signature, single code path, but forks the ClickHouse deployment. Any user of the tool must patch their server or install the UDF; the demo is no longer self-contained. Rejected on operational grounds.

## Consequences

### Positive

- **Sub-debounce repaints.** Highlights refresh at Go speed; the ClickHouse query continues in the background to populate the detail pane, status bar, and summary header. The UI stays responsive even on slow networks.
- **Small SQL surface.** Each RE2 tab maps to one short query (`extractAllGroups` / `extractAll` / `replaceRegexpAll`) with `WriteSettings` parameter binding. No `arrayMap`, no `position`, no parallel-array parsing.
- **Clean VectorScan integration.** `multiMatchAllIndices` is already the right shape for the Multi tab; no cross-engine offset gymnastics.
- **Boxer reuse.** [`passes.WriteSettings`](../../public/db/clickhouse/dsl/nanopass/passes/nanopass_passes_manipulate_setting.go) + `ExecuteArrowStream` cover the round-trip; no new SQL-construction code in the demo beyond template strings.
- **Engine-compatibility tripwire.** SD1 makes any future Go / ClickHouse RE2 version drift visible rather than silent.

### Negative

- **Two regex engines live in the same UI context.** Go's `regexp` drives highlighting; ClickHouse's RE2 drives the result list. A user who constructs a pattern where the two disagree sees highlighted ranges that do not match the result rows. SD1 surfaces this; it does not prevent it.
- **Capture-group divergence is not guarded beyond SD5's open-paren counting assumption.** If ClickHouse introduces a named-group or non-capturing-group behaviour change that Go does not mirror, the detail-pane groups and highlight groups misalign silently. A follow-up ADR will be required if that occurs.
- **Pattern is compiled twice per unique session pattern.** Once by ClickHouse, once by Go. For interactive use this is negligible; catastrophic-compile patterns show up on both engines, so the error surface is symmetric.
- **Multi tab is a dead end for inline highlighting.** By design — VectorScan is a pattern-set matcher, not a capturer — but newcomers may expect feature parity across tabs and file the absence as a bug.
- **Tripwire adds startup cost.** SD1 runs on app init. The corpus is small (expected ≤ 20 tuples, single round-trip) but a user running against an unavailable ClickHouse sees the app start degraded. Acceptable: the rest of the app requires ClickHouse too.

### Neutral

- **`play.Client.ExecuteArrowStream` is unchanged.** The param mechanism slots in via `WriteSettings` pre-processing; the client stays a pure HTTP → Arrow pipe, consistent with its role in `hn_explorer`.
- **Tests live alongside the app.** The tripwire corpus is a table-driven test in the `regex_explorer` package, not a separate fixture.
- **The decision is pattern-matcher-specific, not general.** Other demos that visualise ClickHouse output (histograms, aggregations, treemaps) do not inherit this pattern; they do not have an engine-compatible in-process equivalent to duplicate.

### Derived practices

- **Interactive previews of ClickHouse primitives compute locally when the engines match.** If a future app needs a VectorScan-, Hyperscan-, or column-codec-flavoured preview, the `regex_explorer` structure does not generalise — plan a distinct app or a distinct tab, not a refactor. The generalisation is "same engine available in-process → compute locally"; it is not "always compute locally".
- **Engine-fidelity self-tests are a first-class feature, not a test-suite item.** SD1's tripwire runs in the running app, logs via `eh`, and surfaces in the UI. Regex engines drift; silent drift is worse than visible disagreement.
- **`marshalling.EscapeString` is the default parameter-binding mechanism for ClickHouse-facing demos in this repo, pending a richer client.** Empirically verified at Phase 1 (see SD2). The next-better mechanism is HTTP `?param_<name>=value` with `{name:Type}` placeholders, which requires extending `play.Client.ExecuteArrowStream` to accept a `map[string]string` of query-string params — a worthwhile follow-up, but out of scope for this ADR. Until then, `EscapeString`-inlined literals are the safe, boxer-tested default.
- **SETTINGS clause is not a parameter-binding vehicle.** Retain `passes.WriteSettings` only for actual server settings — `max_execution_time`, `max_result_rows`, `max_memory_usage` — not for user-supplied strings. This distinction is not obvious from the pass name and is worth codifying.

## Status

Accepted — 2026-06-21 (reviewed by @spx).

Status lifecycle: `Proposed → Accepted → (Deprecated | Superseded by ADR-XXXX)`. ADRs are append-only; supersession is recorded, not deleted.

## Updates

### 2026-12-31 — two modes, a dock, and the matches marked in the text itself

This changes point 4 of the 2026-10-08 amendment, the tab inventory. Who
computes offsets, and how the model is checked, are unchanged.

- **Two modes.** The window opens in *Regex*: one pattern, its flags, the text,
  the matches with their groups, and the syntax, by ClickHouse's rules.
  *Advanced* adds the ClickHouse functions, a replacement, several patterns, and
  the way to the playground. The modes separate two jobs. They decide what is
  drawn: every query lane converges in both, so an agent reads the functions
  whichever is on, and changing the mode keeps every input.
- **A dock in place of the selector.** The selector was chosen because the
  dock's close control read as an action that loses the results. A dock tab now
  has a close control only when it asks for one, so the reason is gone.
- **The matches are marked in the text editor.** The text was drawn twice, once
  to edit and once highlighted. It now has one pane that scrolls by itself, so a
  long text no longer pushes the results out of the window.
- **ClickHouse's count is beside the match count at all times.** The marks come
  from Go, so the status row says whether `countMatches` finds as many, or that
  ClickHouse did not answer. The startup check appears only when the model
  missed.
- The syntax reference is a tab and a menu in place of a side panel.

### 2026-12-31 — ClickHouse decides whether a pattern is valid

A review found patterns that Go's `regexp` accepts and ClickHouse's RE2 refuses,
`\p{Letter}` among them since Go 1.27, and the reverse, `(?P<é>a)`. The window
took Go's word: it marked matches for a pattern ClickHouse cannot run, and never
asked about one ClickHouse can.

- **Go still computes the offsets, and ClickHouse decides validity.** The
  pattern functions are asked about every pattern that is entered. A refusal
  makes the pattern not valid, whatever Go matched. An answer makes it valid;
  where Go cannot read it there are no marks and no predictions, and the window
  says so.
- **The enumeration model covers matches inside a character.** RE2 looks at
  every byte, so `\B` holds between the bytes of `é` and stops `extractAll`
  there.
- **A long text is sent.** The text is a literal in the query, which
  ClickHouse's default `max_query_size` cut at 256 KiB. The explorer asks for
  64 MiB, a setting the broker now passes on.
- **A refused set of patterns is halved** until the refused ones stand alone,
  in place of one query per line.

## References

- [`0050-clickhouse-observability-pipeline.md`](0050-clickhouse-observability-pipeline.md), [`0051-query-categorization-provenance.md`](0051-query-categorization-provenance.md), [`0052-imzero2-unified-color-type.md`](0052-imzero2-unified-color-type.md), [`0053-retire-alpha-cbor-for-jsonv2.md`](0053-retire-alpha-cbor-for-jsonv2.md) — prior ADRs; template shape followed here.
- [`DOCUMENTATION_STANDARD.md`](../DOCUMENTATION_STANDARD.md) — Diátaxis + ADR conventions this document follows.
- [`CODINGSTANDARDS.md`](../../CODINGSTANDARDS.md) — Go conventions the demo implementation follows.
- [`public/db/clickhouse/dsl/nanopass/passes/nanopass_passes_manipulate_setting.go`](../../public/db/clickhouse/dsl/nanopass/passes/nanopass_passes_manipulate_setting.go) — `WriteSettings` pass used for parameter binding (SD2).
- [`public/db/clickhouse/dsl/marshalling/ch_marshalling_marshall.go`](../../public/db/clickhouse/dsl/marshalling/ch_marshalling_marshall.go) — `EscapeString` / `MarshalGoValueToSQL`, the fallback if SD2 verification fails.
- [`clickhouse local` reference](https://clickhouse.com/docs/en/operations/utilities/clickhouse-local) — the zero-setup ClickHouse CLI the app's transport uses (SD7).
- `public/spinnaker/hmi/play/play_client.go` — the HTTP-based `ExecuteArrowStream` retained for other demos (case 5); not used by the regex explorer.
- [`public/thestack/imzero2/egui2/demo/apps/sccmap/sccmap.go`](../../public/thestack/imzero2/egui2/demo/apps/sccmap/sccmap.go) — a self-contained sibling demo for structural reference (the earlier `hn_explorer` template this demo followed has since been removed).
- [`public/thestack/imzero2/egui2/demo/apps/widgets/egui2_hl_sql_demo.go`](../../public/thestack/imzero2/egui2/demo/apps/widgets/egui2_hl_sql_demo.go) — prior art for `{name:Type}` placeholder SQL display.
- Go [`regexp`](https://pkg.go.dev/regexp) package — pure-Go implementation of RE2 syntax (minus `\C`) with RE2's linear-time guarantee; used for in-process offset computation.
- [RE2 syntax reference](https://github.com/google/re2/wiki/Syntax) — the specification both Go `regexp` and ClickHouse's single-pattern functions target.
- [ClickHouse string-search functions](https://clickhouse.com/docs/en/sql-reference/functions/string-search-functions) — `match` / `extract` / `extractAll` / `extractAllGroups` documentation; *"This function uses the RE2 regular expression library"*.
- [ClickHouse string-replace functions](https://clickhouse.com/docs/en/sql-reference/functions/string-replace-functions) — `replaceRegexpOne` / `replaceRegexpAll`; *"in re2 syntax"*.
