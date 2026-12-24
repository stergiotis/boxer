// Package sqlcomplete answers "what may stand where the caret is" for a
// ClickHouse buffer (ADR-0190, ADR-0432).
//
// It is built on one commitment, ADR-0190 §SD1: a candidate is offered only
// from a source of truth — a registry, the grammar's own vocabulary, the
// parsed statement's names, or a catalog answer for the buffer's endpoint.
// Where none exists the engine offers nothing and says why. There is no
// "plausible" band below an "exact" one: matching and ranking order the
// candidates a source of truth gave, and add none.
//
// # The three inputs
//
//   - The *site* ([github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/highlight.CaretSite]),
//     which answers every frame from the lex tier: the enclosing call, the
//     argument ordinal, the literal being typed, the member access.
//   - The *vocabulary*
//     ([github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlvocab]), which
//     says what each argument position *is* — a component kind, a section, a
//     tuple element of a sibling argument.
//   - The *providers*, wired by the host per buffer (ADR-0147 §SD7), which turn
//     a domain into candidates. A provider that has not answered yet reports
//     "not ready", which is not the same as "empty": the engine stays silent
//     rather than claiming the domain has no members.
//
// # The answer
//
// [Result.Items] is the domain at the caret and [Result.Matches] the items the
// typed text matches, best first (ADR-0432 §SD2): [MatchText] places a
// candidate in a tier — equal, prefix, the starts of its words, its letters in
// order, case ignored from the second tier on — and within a tier the nearer
// candidate ([Item.Near]) comes first. [Result.Exact] is narrower on purpose:
// the candidate equal to the whole token, case included, which is what an
// editor may tint as resolved.
//
// [Result.Accept] turns a candidate into an [Edit] that replaces the token
// under the caret with the candidate's spelling for that position — quoted
// where an argument takes a literal, followed by a parenthesis for a function
// or a space for a keyword (ADR-0432 §SD3).
//
// Keywords are offered per clause from a walk over the lex tier
// (ADR-0432 §SD5). The walk is this package's own model of the grammar; a
// test parses every keyword it offers, in place, with grammar1.
//
// # What the engine does not do
//
// It does not parse: it lexes the statement for the keyword walk, and anything
// needing the tree arrives through [Request.Scope] a quiescence window later.
// It keeps no state between calls, so it knows nothing about what a list
// showed before or what a person chose from it.
package sqlcomplete
