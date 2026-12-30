---
type: adr
status: accepted
date: 2026-11-15
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0375: An app states its maturity — a grade on the manifest, and two columns on keelson.apps

## Context

Apps in one registry make very different stability promises. One app exists to prototype an idea and may disappear next month, while another holds stored state that users and other apps depend on. Before this decision, nothing in `app.Manifest` distinguished them.

[ADR-0158](./0158-app-classification-topics-keywords-kind.md) added two classification axes: `Topics` (subject matter) and `Kind` (how the app came to exist). Neither states stability. `KindDemo` comes closest, but it describes purpose: a demo can be dependable while a regular app is an early prototype.

This missing axis affects three areas:

- **Deployment filtering.** SQL predicates over `keelson.apps` control which apps a host can open ([ADR-0272](./0272-limit-launchable-apps-with-a-sql-predicate.md)), which headless apps start or are denied as services ([ADR-0352](./0352-services-headless-apps-a-service-host-runs-at-boot-under-a-predicate-composed-with-the-launch-limit.md), [ADR-0414](./0414-services-start-and-stop-while-the-host-runs.md)), and which apps may request an agent task grant ([ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md)). A deployment wanting only dependable apps had no column to filter on.
- **User visibility.** The launcher displayed prototypes and dependable tools identically.
- **Review depth.** Exploratory apps and foundational apps warrant different review scrutiny, and manifests did not indicate which was which.

Two constraints bound the design. Under ADR-0158 §SD9, a manifest failing validation was dropped with a warning, so requiring a new field would have silently hidden every ungraded app. Under [ADR-0396](./0396-the-app-contract-a-host-promises.md), `registration.Fail` halts host startup on any invalid manifest, so requiring a grade would break startup whenever any linked app omits one. In addition, maturity is a human-authored label: as ADR-0337 (proposed) argues, a rating without attached evidence is an affirmation, and this field is treated as one.

## Decision

### SD1 — Four grades, ordered ✓

`app.MaturityE` ([`public/keelson/runtime/app/maturity.go`](../../public/keelson/runtime/app/maturity.go)) defines four ordered grades, from weakest to strongest:

| Grade | Promises |
| --- | --- |
| `unstated` | Nothing; nobody has graded the app. The zero value. |
| `incubating` | Nothing, deliberately: the app exists to explore what can be built. Its operations, stored state, and existence may change or disappear. |
| `supported` | Other work may depend on it; breaking changes to callers or stored state are announced. |
| `core` | Other apps or deployments depend on its stored data or bus contract; changing either requires a migration. |

`unstated` and `incubating` stay separate. Both make no stability promise, but one is an explicit statement and the other is the absence of a grade: filtering for apps under incubation must not return every ungraded app.

### SD2 — The grade is a manifest field, and omitting it is valid ✓

`Manifest.Maturity` defaults to the zero value (`unstated`) when omitted. `Validate` rejects only values outside the four declared grades, matching `Kind`. Because `unstated` ranks below every stated grade, forgetting the field under-promises.

### SD3 — Two columns on keelson.apps ✓

`keelson.apps` exposes the grade twice: `maturity` holds the grade name for equality checks, and `maturity_rank` holds its numeric position in SD1's order (0 to 3), since alphabetical sorting does not match stability order. The predicates of ADR-0272, ADR-0352, ADR-0364, and ADR-0414 read both columns without changes of their own:

```sql
maturity_rank >= 2                    -- only supported and core apps
maturity = 'incubating' OR shell      -- incubating apps plus host chrome
maturity_rank >= 2 OR kind = 'applet' -- include ungraded minted apps (see SD6)
```

### SD4 — The launcher filters by grade and marks incubating apps ✓

The launcher adds a row of grade checkboxes inside the collapsible *Filters* fold beside the kind checkboxes. Leaving all boxes unchecked applies no restriction, matching the topic chips' include-filter polarity (ADR-0158 §SD6). The fold starts closed, lists any selected grades in its title, and hides the grade row when launchable apps share a single grade so ungraded hosts stay uncluttered.

In the app list, only `incubating` rows show a badge; the detail pane displays any stated grade. The launcher's `set_filter` and `get_view` operations ([ADR-0345](./0345-system-apps-join-the-operations-contract-the-log-viewer-first.md)) accept and return the selected grades.

### SD5 — The launch limit stays a limit ✓

`KEELSON_LAUNCHABLE_APPS_WHERE` determines which apps a host permits anyone to open. Filtering by grade there removes excluded apps from the host completely, including host chrome (such as the launcher and help) and target apps that admitted apps launch. Browsing a single grade belongs to SD4's launcher checkboxes; SD3's predicates enforce host policy.

### SD6 — Minted apps default to unstated ✓

No document minter reads a maturity grade from frontmatter. All five minted app kinds default to `unstated`:

- `applet` ([ADR-0132](./0132-sqlapplet-sql-defined-applets.md)),
- `chatlet` ([ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md)),
- `workstatelet` ([ADR-0369](./0369-workstatelets-a-desktops-windows-and-layout-as-a-markdown-document.md)),
- `dashboardlet` ([ADR-0378](./0378-dashboardlets-a-kind-for-a-dashboard-minted-from-a-committed-document.md)), and
- `notebooklet` ([ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md)).

A chatlet clones the chat app's manifest and clears its maturity grade, because a chatlet's reliability depends on its own prompt and permissions, which the base chat app cannot vouch for. A host filtering by `maturity_rank` therefore excludes minted documents unless its predicate explicitly includes their kinds, as shown in SD3's third example. Adding a `maturity` frontmatter key to committed documents is deferred.

### SD7 — The grade is an affirmation that the runtime does not verify ✓

Evidence required to promote an app (an ADR, a help book, a headless scene, or zero open findings) belongs in repository tests over registered apps, outside `Manifest.Validate`.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `app.Manifest` | adds `Maturity` field; zero value valid | nothing; existing manifests read as `unstated` |
| `keelson.apps` | adds `maturity` (string) and `maturity_rank` (int32) | deployment predicates may query both columns |
| Launcher operations `set_filter`, `get_view` | adds optional `Maturities` field | nothing; omitted restricts nothing |

## Alternatives

- **Make `incubating` the zero value.** Rejected. Every existing ungraded app would immediately appear as incubating, breaking "show incubating apps" (SD1).
- **Make `Maturity` a required field.** Rejected. Under ADR-0158 §SD9, invalid manifests were dropped with a warning, which would silently hide every ungraded app from the launcher. Under [ADR-0396](./0396-the-app-contract-a-host-promises.md), `registration.Fail` halts host startup on any invalid manifest, so making the field required would stop the host from booting whenever any linked app omits a grade.
- **Encode maturity as a `Kind` value.** Rejected. Provenance (`Kind`) and stability promise (`Maturity`) are independent: an applet can be incubating and a demo can be supported.
- **Expose only the string `maturity` column.** Rejected. Alphabetical sorting puts `core` before `incubating`, preventing range queries like "supported or better".
- **Use an exclusion set in the launcher filter (matching kind toggles).** Rejected. With four grades, the common action of viewing one grade would require three clicks.
- **Use Greek labels (`alpha`, `beta`, `gamma`).** Rejected. They obscure what is promised, and `gamma` has no agreed meaning.
- **Add an owner handle to the manifest.** Rejected. Ownership belongs to repository paths, including libraries, and belongs in a code-owners file instead of being compiled into binaries.

## Consequences

### Positive

- Deployments express stability requirements in one SQL predicate, covering both windowed apps and headless services.
- Exploratory apps are visibly marked for both users and agents.

### Negative

- Unmaintained grades mislead: an app left `supported` after its author stops maintaining it makes an unkept promise.
- Because minted apps default to `unstated` (SD6), rank predicates must explicitly include minted kinds until document frontmatter supports maturity.
- Hosts restricting by rank must explicitly admit host chrome such as the launcher and help (SD5).

### Neutral

- Demos leave `Maturity` unset. Their `KindDemo` classification states their role, and rank predicates naturally exclude them from hosts showing only supported apps.
- A predicate naming `maturity` fails against older builds that lack the column, preventing the host from booting. Deploy the updated binary before enabling predicates that reference the column.

## Migration — Tier 1

Nothing to migrate. Existing manifests, stored records, and bus messages remain compatible, and the two `keelson.apps` columns are additive.

## Verification plan — Tier 1

- **Unit tests.** Default `go test` verifies grade ordering, parsing, and validation in [`public/keelson/runtime/app`](../../public/keelson/runtime/app); the `maturity` and `maturity_rank` columns in [`public/keelson/runtime/introspect/providers`](../../public/keelson/runtime/introspect/providers); and the launcher filter and operations in [`public/keelson/runtime/launcher`](../../public/keelson/runtime/launcher). Launch-limit tests evaluate predicates over both columns on `clickhouse-local` when the binary is installed.
- **Regression signals.** A rank diverging from grade order; a predicate over `maturity` or `maturity_rank` failing to select matching apps; a `set_filter` command failing to round-trip selected grades.
- **Headless scene.** [`public/keelson/runtime/launcher/scenes/maturity.scene.md`](../../public/keelson/runtime/launcher/scenes/maturity.scene.md) selects `incubating`, verifies that the list narrows and displays the badge, and confirms clearing the filter restores the full list.
- **Gap.** No runtime check verifies that an app deserves its declared grade (SD7).

## Status

Accepted 2026-12-26. Fully implemented across [`public/keelson/runtime/app`](../../public/keelson/runtime/app), [`public/keelson/runtime/introspect/providers`](../../public/keelson/runtime/introspect/providers), [`public/keelson/runtime/launcher`](../../public/keelson/runtime/launcher), [`public/keelson/runtime/launcher/scenes/maturity.scene.md`](../../public/keelson/runtime/launcher/scenes/maturity.scene.md), and app manifests (SD1–SD7).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place, Tier 2 dated `## Updates` entry, Tier 3 new superseding ADR).

## References

- [ADR-0158](./0158-app-classification-topics-keywords-kind.md): topics, keywords, and kind; §SD9 on rejected manifests.
- [ADR-0214](./0214-launcher-as-app-summary-detail-recall.md): the launcher as an app.
- [ADR-0272](./0272-limit-launchable-apps-with-a-sql-predicate.md): the launch limit predicate.
- [ADR-0352](./0352-services-headless-apps-a-service-host-runs-at-boot-under-a-predicate-composed-with-the-launch-limit.md): headless services and the boot selection predicate.
- [ADR-0414](./0414-services-start-and-stop-while-the-host-runs.md): runtime service claims and the deny predicate.
- [ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md): chatlets and the coordinator predicate.
- [ADR-0378](./0378-dashboardlets-a-kind-for-a-dashboard-minted-from-a-committed-document.md): dashboardlets.
- [ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md): notebooklets.
- ADR-0337 (proposed): ratings and evidence.
- [ADR-0396](./0396-the-app-contract-a-host-promises.md): invalid manifests halting startup through `registration.Fail`.
