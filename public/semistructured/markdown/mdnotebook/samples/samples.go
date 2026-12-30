// Package samples holds notebooks to read and to start from (ADR-0371),
// each with the blobs it names: `minimal`, a notebook in two records;
// `report`, a report that leads with its figures and ends with how they
// were collected; `decisions`, a report over this repository's decision
// records, read out of boxer.facts; `wind`, a 48-hour global wind report
// over the committed NOAA GFS 10 m forecast; and `renderers`, one cell per
// renderer over the smallest record that satisfies it.
//
// Except for `decisions` and `wind`, every record makes its own rows, so a
// sample collects against any ClickHouse. A sample is changed by editing its
// text and collecting it again; the integration lane of package mdnotebook
// holds each to what collection writes. `decisions` is collected by
// scripts/dev/notebook-decisions.sh and `wind` by
// scripts/dev/notebook-wind.sh; what each stores is of the day it was
// collected, which its entries' `at` says.
package samples

import (
	"embed"
	"io/fs"
)

//go:embed *.md *.blobs
var files embed.FS

// FS is the samples' directory: each notebook's text and its blobs beside
// it, which is the file system a notebook is loaded from.
func FS() fs.FS { return files }

// BookId is the id the samples are registered under as a book of
// notebooks, where a package registers them as one.
const BookId = "samples"

// Names are the notebooks' files in [FS], in the order a reader meets them.
func Names() []string { return []string{"minimal.md", "report.md", Decisions, Wind, "renderers.md"} }

// Decisions is the sample that reads boxer.facts: it cannot be collected
// against an empty server.
const Decisions = "decisions.md"

// Wind is the sample that reads the NOAA GFS wind table populated by
// scripts/dev/notebook-wind.sh: it cannot be collected against an empty
// server.
const Wind = "wind.md"
