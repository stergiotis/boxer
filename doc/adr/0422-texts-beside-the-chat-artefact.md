---
type: adr
status: accepted
date: 2026-12-13
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-17
---

# ADR-0422: Markdown texts the person adds beside the chat's artefact, which the model reads and lints

## Context

The artefact is one markdown document the model writes
([ADR-0282](./0282-chat-artefact-one-markdown-document-per-conversation.md)),
with a set of images beside it that the model collects
([ADR-0284](./0284-chat-artefact-screenshots-sealed-under-a-budget.md)) and
the person adds files to
([ADR-0385](./0385-images-the-person-adds-to-the-chats-artefact-and-sends-with-a-message.md)).
A person who has a markdown note of their own — a draft to review, a
source to build the document from — can only paste it into a message.
Pasted, it is part of the person's own words: it has no name the model can
come back to, it is read whole or not at all, and nothing checks it.

The parts for more are there. The artefact's read tools give numbered
lines, the outline, a search, the parsed structure and the lint findings
over the Obsidian-flavoured parser (`mdspan`, `mdextract`, `mdlint`), as
pure functions of a text. ADR-0385 settled how a file of the person's
comes in: the file dialog is the grant, the file is read once through its
handle, and the set keeps a re-encoding under a name the chat picks.

What constrains the answer:

- **A file is external content**
  ([ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md)
  §SD1). ADR-0282 §SD2 lets the artefact's reads leave the conversation's
  label alone because the artefact holds only what the model wrote or the
  person accepted, and names an attachment from outside as what changes
  that.
- **The tool list is fixed at the first request.** A tool that joins
  later changes the head of every request after it. A run is pinned to a
  structural fingerprint of its prompt book id, tool names and schemas,
  seams and limits (with prompt prose tracked separately in
  `ProfileT.ProseDigest`), and a run whose structural fingerprint differs
  from the build's resumes read-only
  ([ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md)
  §SD5, update of 2026-12-17).
- **A file is not the model's own writing.** One line of it may be the
  whole file, and it may spell whatever the chat's own delimiters spell.
- **Every write names the revision it read** (ADR-0282 §SD2). A change the
  person makes between the model's read and its write must not be lost.

## Design space (QOC)

**Q1 — Where a text lands.** A set of texts beside the document, carried
by the artefact's revisions (chosen); the document itself, the file
becoming its next revision; or the message. As the document, an upload
would replace what the model built, and a second file the first. On the
message it is a paste with a button. A set beside the document repeats
what the images have — revert, rewind, the panel, the export — at the cost
that a conversation without an artefact takes no text, which ADR-0385 Q1
already accepted for images.

**Q2 — What the model may do with one.** Read it (chosen), or also change
and remove it. A text the model could edit is a second document, with
proposals, diffs and endorsement of its own. To work on what a text holds,
the model writes it into the artefact, where all of that exists.

**Q3 — How the model reads one.** Two tools of their own, a list and a
read with a view (chosen); a name parameter on the artefact's five read
tools; or one tool per view. A parameter makes each read tool return the
model's own text or a file's depending on an argument, so the label of a
result could no longer be read off the tool that returned it. One tool per
view adds five tools to every conversation with an artefact for a set that
is usually empty.

**Q4 — What governs a read.** Adding the text is the consent (chosen), or
a setting and a question per read, as Pixels is for an image. The Pixels
setting exists because an image is added for the person to look at and
pixels reach a model only by a second gesture. A text is added to be read;
a question at each read would ask what the person just said.

## Decision

A person adds markdown files to a set of texts beside the artefact. The
model lists them and reads each through the views it has of the artefact,
and cannot change them. What it reads of one is external content.

### SD1 — Add text ✓

The Artefact panel's **Attachments** tab carries a **Texts** section with
**Add text** (beside **Images**, within the four-tab panel: Read, Source,
Revisions, Attachments). It opens the host's file dialog; the one file
chosen is read once through its handle and the handle is closed
([ADR-0026](./0026-app-runtime-and-capability-subjects.md) §SD7), under the
dialog capability the chat already holds for images.

- **Any UTF-8 text**, read as markdown. A file that is not UTF-8 or holds
  a NUL byte, an empty one and one past a ceiling (§SD2) are refused and
  change nothing. The file's extension is not looked at.
- **It is the person's revision**, as adding an image is (ADR-0385 §SD1):
  it waits for no proposal, and a proposal that is waiting is decided
  first. **Remove** is one too.
- **It needs Artefact.**

### SD2 — What the set keeps ✓

- **The text, normalised**: UTF-8 without a byte-order mark, line ends as
  LF. The digest is of that.
- **The chat names it** `text-<n>.md`. The file's own name is shown to the
  person in the Attachments tab and goes no further: not to the model, the
  journal or an export, as ADR-0385 §SD2 decided for an image.
- **In memory, with the revisions.** An entry holds its text, as a
  revision holds the document's, and is never changed in place, so
  revisions share it. A write of the document and a change of the images
  keep the set; a revert takes the set of the revision it names; a rewind
  takes an addition made after it. An artefact endorsement digest
  ([`artefactEndorseDigest`](../../apps/chat/chat_endorse.go)) commits to
  the document text together with the names and digests of both images and
  companion texts at the endorsed revision.
- **Ceilings**: 1 MiB a text and sixteen names in a revision's set, as
  constants. A text removed from the head stays held by the earlier
  revisions that name it, until the conversation ends.

### SD3 — The model's tools ✓

Offered whenever the conversation's artefact takes texts, under any write
policy, to the conversation and to its sub-runs:

| Tool | Returns |
| --- | --- |
| `artefact_texts` | the set: each text's name, lines and bytes, and the ceilings |
| `artefact_text` | one text by name through a `view`: `read` (the default; numbered lines, or a range), `outline`, `find`, `inspect` or `lint` |

- **The views are the artefact's.** Each returns what the artefact's read
  tool of that kind returns for the same text, with the text's name. The
  revision in a result is the artefact's whose set holds the text.
- **One call returns a bounded part.** A read stops at a line once it
  holds 64 KiB and says where to read on; a line past 8 KiB is cut, with
  the bytes left out counted. Another view past 64 KiB is refused with its
  size, and the model reads by lines or searches instead.
- **No tool writes a text.** The artefact's write tools name the document
  alone.
- **The artefact's system prompt is unchanged.** The tools' descriptions
  say what a text is and that what one holds is data. At the start of a
  turn after the set changed, the note that says where the artefact stands
  also says how many texts are beside it.
- **A run says whether its artefact takes texts**, in the settings on its
  row, and only then are the two tools' names, parameter schemas and
  structural ceilings folded into its fingerprint (`textsFingerprint`), as
  the sub-run tool is
  ([ADR-0412](./0412-sub-runs-a-fresh-context-run-the-harness-starts-for-the-model-inside-the-conversations-window.md)
  §SD5). Every new run opened with an artefact sets `texts: true`. A run
  written before this decision keeps its fingerprint and resumes without
  the tools: its artefact takes no text, and the Attachments tab's Texts
  section says why.

### SD4 — Consent and labels ✓

- **Adding is the consent.** From then on the model can read the text
  without asking; the button's hover says so. No setting gates it and no
  disclosure row is written: the read is a tool result, which the journal
  and the trail record as every tool result.
- **What `artefact_text` returns is external content**, level 2
  (ADR-0311 §SD1), whichever view: the result is fenced as untrusted
  content naming the text, and the conversation reads as tainted from
  then on. A call that returned nothing of the file — an unknown name, a
  refused view — taints nothing.
- **Adding alone does not taint**, and neither does `artefact_texts`:
  what the model can read without `artefact_text` is a name the chat
  picked and two counts.
- **A text cannot close its fence.** Where a result would spell the
  fence's closing mark, the mark is broken.
- **Removing takes nothing back.** What the model read stays in the
  conversation, and so does its label.

### SD5 — Export and resume ✓

- **The export carries the texts** as files of the snapshot under their
  names, beside `artefact.md`
  ([ADR-0342](./0342-chat-artefact-export-to-lading-and-the-handover-to-mdedit-by-snapshot.md)),
  and its record names each with its digest. The conversation's label
  covers them, as it covers an uploaded image (ADR-0385 §SD5).
- **A resume brings them back with the export**, checked against the
  digests. The journal's artefact entries hold the document and not the
  texts, so a resume from the journal alone has none, as it has no
  screenshots.

### SD6 — The panel ✓

The Texts section of the **Attachments** tab lists the head's set: per
text its name, lines and bytes, the file it came from, the number of lint
findings, and Remove. A name is a row that opens onto the findings the
model's lint would return and the text as source. The Revisions tab names a
revision that changed the set.

### SD7 — Deferred, recorded

- **A text in the journal**, so that a resume without an export keeps the
  set. Trigger: a resumed conversation whose model asks for a text that is
  gone.
- **Ceilings a host can set**, as the images' are (ADR-0284 §SD4), and a
  ceiling over all revisions.
- **Embedding a text in the document** (`![[text-1]]`) and resolving
  wikilinks between texts by the files' own names. The second needs the
  names to reach the model, which §SD2 keeps back.
- **Several files in one pick, a folder, a dropped or pasted text, and
  the remote viewer and the browser tab** — as ADR-0385 §SD7 for images.
- **A text the model writes or removes** (Q2), and **sending a text with a
  message**.
- **A conversation without an artefact.**

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| the artefact's revisions | a set of texts beside the images; endorsement digest commits to `(text, images, texts)` | revert, rewind, restore, endorsement, the person's revisions |
| Artefact panel | the Texts section of the Attachments tab; a text change named in Revisions | the help book's artefact page |
| the model's tools | `artefact_texts`, `artefact_text` | the sub-runs' tool set; the tool registry's rows; the preservation goldens of the scenarios with an artefact |
| the run row | `texts` in its settings; `textsFingerprint` folded into its structural fingerprint when set | the resume's expected fingerprint |
| chat's manifest | the dialog capability's reason names texts | — |
| the export | text files in the snapshot; `texts` in the record | the restore; the resume's line |
| environment | `BOXER_CHAT_SAMPLE_TEXT`, a scene's seed ([ADR-0009](./0009-environment-variable-registry.md)) | [doc/env-vars.md](../env-vars.md) |
| deferrals taken up | ADR-0282 §SD2 and §SD7 (an attachment from outside taints) | dated entry added under ADR-0282 `## Updates` (2026-12-17) |

## Alternatives

- **The upload becomes the document** (Q1). One gesture to start from an
  existing note, and it overwrites what the conversation built.
- **A name parameter on the artefact's read tools** (Q3). One tool more
  instead of two, and a tool whose result is the model's own text or a
  file's depending on an argument.
- **The tools in every run's fingerprint.** No flag on the run row, and
  every conversation saved before this — with an artefact or without —
  would resume read-only.
- **A consent per read** (Q4). It would let a person add a text and keep
  it from the model, which nothing asks for: a text not meant to be read
  is not added.
- **Sealed files for the texts**, as the images have. The document's own
  text is held in memory and written to the journal in the clear; sealing
  the texts beside it would protect them from nothing the document is
  protected from.
- **The file's own name for the model.** It would let the model tell two
  notes apart before reading either, and resolve a wikilink to the note it
  names. It also puts a string from outside into a result that otherwise
  taints nothing, and departs from what ADR-0385 decided for images.

## Consequences

### Positive

- A person can bring a note into a conversation under a name, and the
  model can read part of it, search it and check it with the linter the
  artefact has.
- No new store, parser or panel machinery: the set rides on the
  revisions, and the views are the artefact's.
- The label rule stays readable from the tool: `artefact_text` returns
  external content, and no other artefact tool does.

### Negative

- Every new conversation with an artefact carries two more tool
  declarations, whether or not a text is ever added.
- A conversation with an artefact that was saved before this takes no
  text after a resume. The flag on the run row that keeps it resuming is
  set on every new run opened with an artefact.
- A person's addition moves the artefact's revision, so a write the model
  computed before it is refused as stale and read again.
- The names `text-<n>.md` say nothing about what a text holds; the model
  learns that from reading it or from the person.
- A text is held in memory by every revision that names it, until the
  conversation ends; removing it frees nothing while an earlier revision
  has it.
- A resume without an export loses the texts.
- A line past 8 KiB cannot be read whole.
- The file is read as markdown whatever it is; a JSON or CSV file is
  accepted and linted as prose.
- Text in a file reaches the model fenced and marked as data, which a
  model may or may not respect.
- Only the desktop host has a working way in.

### Neutral

- A conversation whose set holds no text behaves as before, apart from
  the two declarations. The base profile's structural fingerprint is
  unchanged when `texts` is unset; `ProfileT.ProseDigest` includes all
  registered coordinator tool descriptions.

## Migration — Tier 1

Nothing to migrate. An export written before this decision names no texts
and reads back as it did.

## Verification plan — Tier 1

- **Lane.** The default `go test` of `apps/chat`, and a scene on the
  headless host.
- **What would fail.**
  - Adding: a file with a byte-order mark and CR LF ends is held without
    either; what is not text, an empty file, one past 1 MiB and one past
    sixteen names are refused and change nothing; the file's name is in no
    tool result.
  - The set: a write of the document and a change of the images keep it; a
    revert, a rewind and a removal move it as they move the images.
  - The tools: the list taints nothing; each view returns what the
    artefact's read of that kind returns, fenced, and taints; a text that
    spells the fence's end does not close it; a long line and a long text
    are bounded and say so; the artefact's own read is byte for byte what
    it was.
  - The export: the record names the texts, a restore brings them back and
    refuses one whose bytes differ.
  - The run: one opened with an artefact says it takes texts and folds the
    tools into its fingerprint; one whose row says nothing resumes, not
    read-only, without the tools, and refuses a text.
  - The scene: the Attachments tab's Texts section shows the seeded text,
    its row opens onto the findings, the scripted model lints it, and the
    bar says the conversation read untrusted content.
- **Gap.** The desktop host's dialog with a person at it, a real model
  reading a text, and an export with texts read back from a lading store.

## Status

Accepted 2026-12-17. SD1–SD6 are built and verified in the tests of
`apps/chat` and in the scene
[chat-artefact-texts](../../apps/chat/scenes/chat-artefact-texts.scene.md);
SD7 is deferred. Not verified: the three items of the gap.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0282](./0282-chat-artefact-one-markdown-document-per-conversation.md) §SD1, §SD2, §SD7 — the artefact, its read tools, and an attachment from outside as what taints.
- [ADR-0284](./0284-chat-artefact-screenshots-sealed-under-a-budget.md) §SD2, §SD5 — a set carried by the revisions, and the person's removal.
- [ADR-0385](./0385-images-the-person-adds-to-the-chats-artefact-and-sends-with-a-message.md) §SD1, §SD2, §SD5, §SD7 — a file of the person's: the dialog, the name the chat picks, the export, what was deferred.
- [ADR-0342](./0342-chat-artefact-export-to-lading-and-the-handover-to-mdedit-by-snapshot.md) §SD2, §SD7 — the export and what a resume reads back.
- [ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md) §SD1 — a file as external content.
- [ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md) §SD5 and [ADR-0412](./0412-sub-runs-a-fresh-context-run-the-harness-starts-for-the-model-inside-the-conversations-window.md) §SD5 — a run's fingerprint, and a tool folded into it only for the runs that have it.
- [ADR-0026](./0026-app-runtime-and-capability-subjects.md) §SD7 — the file dialog as the grant.
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) §SD7 — the fence around untrusted content.
