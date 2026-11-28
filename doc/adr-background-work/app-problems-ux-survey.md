---
type: explanation
audience: whoever decides or reviews how apps show their own errors and warnings (ADR-0413)
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# App problems — a survey of how apps show their own errors and warnings

Background for [ADR-0413](../adr/0413-app-problems-a-window-publishes-its-current-problems-as-records-the-runtime-lists-and-one-widget-draws.md).
Surveyed 2026-11-28. Material 3, the Apple HIG alert page and the Spectrum
toast page could not be read first-hand. Claims resting on them came from
secondary quotes and are marked.

## 1. What the design systems use to choose a component

| System | Components | How it chooses |
|---|---|---|
| IBM Carbon ([notification pattern](https://carbondesignsystem.com/patterns/notification-pattern/)) | inline, toast, actionable, callout, banner, notification panel, modal | Section-tied vs. system-generated; persistence; interruption. A timed toast is never for critical messages (WCAG 2.2.4). |
| Fluent 2 MessageBar ([usage](https://fluent2.microsoft.design/components/web/react/core/messagebar/usage)) | message bar, toast, dialog | A bar is about the surface it sits on, a toast about activity elsewhere. Error and warning bars carry an action. A warning dismissed while its cause persists comes back. Stacked bars are ordered error > warning > success > info. |
| WinUI InfoBar ([Learn](https://learn.microsoft.com/windows/apps/design/controls/infobar)) | info bar, content dialog | Inline and in the layout, for a change of app state. A dialog only when all interaction is blocked. |
| Atlassian ([messages](https://atlassian.design/patterns/messages), [flag](https://atlassian.design/components/flag/usage)) | section message, flag, banner, modal | A section message sits above the affected area. A flag is an event. A banner is for loss of data or function. Never auto-dismiss an error. |
| GitLab Pajamas ([toast](https://design.gitlab.com/components/toast)) | toast, alert | A toast confirms a mutation in view and carries no action. Anything that must survive navigation is an alert. |
| Adobe Spectrum ([writing for errors](https://spectrum.adobe.com/page/writing-for-errors)) | help text, in-line alert, alert banner, alert dialog, toast | Graded by consequence, complication and the action needed. |
| SAP Fiori ([message popover](https://www.sap.com/design-system/fiori-design-web/v1-139/ui-elements/message-popover/usage)) | field message, message popover with counts | **State** messages stay until resolved; **transient** messages are separate. A footer button shows counts and opens the list. |
| GOV.UK ([error summary](https://design-system.service.gov.uk/components/error-summary/)) | error summary plus inline message | The summary links to each field and words each entry exactly as the field's own message. |
| Apple HIG (alerts; secondary quote) | alert | Use alerts sparingly. Avoid them for common or undoable actions. |
| Material 3 (secondary) | snackbar, banner | A snackbar is transient. Since Flutter's M3 alignment, a snackbar that carries an action no longer auto-dismisses. |

They share these dimensions:

- **Scope:** field, pane, window, app.
- **Event or condition.**
- **Interruption:** none, polite, assertive, modal.
- **Actionability.**
- **Severity:** always error, warning and info. Success appears for events
  only. LSP adds hint.

## 2. Problem lists in professional tools

- **VS Code** ([docs](https://code.visualstudio.com/docs/editor/editingevolved)):
  - Error and warning counts sit in the status bar and open the Problems view.
  - Markers sit inline and on the overview ruler.
  - Quick fixes come from the diagnostic's data.
  - A table view filters by source (since
    [1.68](https://code.visualstudio.com/updates/v1_68)).
- **JetBrains:**
  - The [Problems tool window](https://www.jetbrains.com/help/idea/problems-tool-window.html)
    is fed by continuous inspection.
  - The platform's [guidance](https://plugins.jetbrains.com/docs/intellij/informing-users.html)
    prefers non-modal messages: validate in place, an editor banner for a
    blocking condition, balloons for the rest.
- **Excel** ([support](https://support.microsoft.com/en-us/excel/what-are-those-buttons-and-triangles-in-my-cells)):
  - A corner marker on the cell.
  - Error checking can be turned off per rule.
  - "Ignore error" applies to one cell.
- **Grafana 13.2** ([2026-07](https://grafana.com/whats-new/2026-07-30-new-panel-query-errors-and-notices-ui/)):
  - The panel's corner icon takes the colour of its most severe notice.
  - Hovering lists all of them.
  - The inspector has an errors-and-notices tab.

What makes these lists structured:

- a record per problem with its severity, source, code, location and fixes;
- counts at every enclosing scope;
- a producer that republishes its whole set, so a fixed cause clears (LSP
  `publishDiagnostics`);
- suppression per rule or per instance.

## 3. Message content

- **NN/g** ([2023](https://www.nngroup.com/articles/error-message-guidelines/)):
  - Put the message near its source.
  - Don't rely on colour alone.
  - Make it precise and constructive, and don't blame the user.
  - Keep what the user typed.
- **Microsoft** ([Win32 UX guide](https://learn.microsoft.com/windows/win32/uxguide/mess-error)):
  - A message states the problem, its cause and a solution.
  - Never "unknown error".
- **Spectrum:**
  - Give each cause its own state.
  - The way forward goes in the message.
  - Codes go last.
- **Google AIP-193:** the localized message carries the whole resolution.

The rule here is keelson-ux N5: one plain sentence, then the verbatim text,
once.

## 4. Anti-patterns

- **Timed toasts for errors or for anything with an action.** Carbon,
  Atlassian and Pajamas forbid them. Primer
  [advises against toasts](https://primer.style/accessibility/toasts/)
  altogether.
- **The wrong live region.** WCAG 4.1.3
  ([status messages](https://www.w3.org/WAI/WCAG22/Understanding/status-messages.html))
  pairs `role=status` with results and `role=alert` with errors. Assertive
  announcements of routine content are a listed failure.
- **Alert fatigue.** Carbon and Apple both name it.
- **Modals for field errors.** WinUI and JetBrains both rule them out.
- **Partial success reported as success.**
- **A notification centre that logs conditions as events and never clears
  them.**

## 5. Structured error models

These are the field sets a UI can render.

- **RFC 9457** ([rfc](https://www.rfc-editor.org/rfc/rfc9457.html)):
  - `type` is the stable identity and `title` is stable per type.
  - `detail` is per occurrence and not for parsing.
  - `instance` identifies the occurrence.
  - Extensions carry structured values.
- **Google AIP-193** ([aip](https://google.aip.dev/193)):
  - `ErrorInfo{reason, domain, metadata}`, with values in `metadata` "so
    that machine actors do not need to parse error messages".
  - `LocalizedMessage` and `Help` links.
- **LSP 3.17** Diagnostic:
  - `range`, `severity`, `code`, `codeDescription`, `source`, `message`;
  - `tags`, `relatedInformation`;
  - `data`, round-tripped to a code action.
- **SARIF:**
  - `ruleId`, `level`, `locations`, `fixes`;
  - `partialFingerprints` for deduplication across runs;
  - `occurrenceCount`, `suppressions`.
- **MCP 2025-11-25**
  ([tools](https://modelcontextprotocol.io/specification/2025-11-25/server/tools)):
  - Execution errors are results with `isError`, so the model can correct
    itself.
  - Content annotations name the audience, user or assistant.

## 6. State in this repository on 2026-11-28

**What existed:**
- tones (`styletokens.Tone`);
- `badge`;
- `errorview`, which no app used;
- `regexedit.ErrorLabel`;
- the job row;
- `decision.Note`.

**What was missing:** no banner, toast or problem list, and no shared form for
the status row of keelson-app L7.

**How apps carried errors:**
- Apps carried `lastErr`, `lastError`, `status` and `note` strings, each
  drawn its own way: toned or untoned, often raw `err.Error()`, one slot
  overwritten by the next.
- Several failures were only logged.
- Agents saw each app's errors through bespoke fields of its state query.
  Play's `get_diagnostics` was the one structured record.
- No table listed problems across the desktop.
