// Package enginelog reads two logs an inference server may keep of its own
// work, and follows them as they grow (ADR-0421, proposed). Both are files
// of JSON lines the server appends to. This documentation is the
// specification of what the package reads: a server that writes these
// members is read, whichever server it is. The package knows nothing of
// keelson; the reader that stores the lines as facts is
// [github.com/stergiotis/boxer/public/keelson/runtime/enginetrail].
//
// # The request log
//
// Every line has `ts`, an RFC 3339 time, and `event`:
//
//   - `start` opens a run of the server. It may carry `pid`, `server.ctx`
//     (the longest prompt, in tokens), `server.slots` (how many
//     conversations' states the run holds at once), `engine.model.name`,
//     `engine.model.family` and `engine.device.backend`.
//   - `stop` is written at a clean shutdown and may carry `pid`.
//   - `request` is written when an HTTP request ended. Its members are
//     those of [Request], under the names of the struct's wire form in
//     decode.go: the response id (`id`), what the request asked for, the
//     name it gave its conversation (`session`) with the server's `turn`
//     and `step`, the prompt's tokens and how many of them were not read
//     again (`cached_tokens`, from `cache_source`), the place the request
//     ran in (`slot`), why it got that one (`slot_route`) and what was
//     given up for it (`evicted_tokens`), the answer's tokens and why it
//     stopped (`finish`), and the stages' times in milliseconds
//     (`queue_ms`, `prefill_ms`, `decode_ms`, `total_ms` among them).
//
// A line with another `event` is decoded as [EntryKindOther].
//
// # The expert log
//
// One line per request of a model that routes each row through a few of
// many experts. `time` is an RFC 3339 time to the second. `session`,
// `turn` and `step` repeat the request's label; the line has no response
// id. `sites`, `experts` and `k` give the extent: routing sites, experts
// per site, and experts a row is routed through. `rows` maps a phase
// (`prefill`, `decode`, `verify`, `draft`, or another name, which is kept)
// to the number of rows the phase routed. `uses` maps a phase to a list of
// `[site, expert, selections, weight]`: how often the router chose the
// expert at the site in the phase, and the sum of the gate weights it was
// chosen with. `ran`, when present, has the shape of `uses` and holds the
// experts that ran where the server rerouted rows after the router.
//
// # Reading
//
// [DecodeRequestLogLine] and [DecodeExpertLine] decode one line:
//
//   - An unknown member is ignored.
//   - A member the server left out is an absent
//     [github.com/stergiotis/boxer/public/functional/option.Option], never
//     a zero; a zero the server wrote is a zero.
//   - A line that is not JSON, lacks its time, or carries a member of the
//     wrong type is an error wrapping [ErrMalformedLine], for the caller
//     to count and skip.
//
// [Follower] yields the complete lines appended to a file, each with the
// file's [FileId] and the byte it starts at; the two name the line. A last
// line without its newline is left for the next read. A file replaced at
// the path has another identity and is read as the new file it is.
package enginelog
