// Package ladingverify checks that a snapshot's rows still say what the walk
// that wrote them said (ADR-0198 §SD5, §SD6).
//
// The walker records more than a reader uses: the commit record counts the
// entries and their bytes, an entry counts its blocks and carries the file's
// digest, a block carries its ordinal, its own digest where the profile says
// so, and the line it starts at. Each [CheckE] holds one of those statements
// against the rows it is about, so a row that was lost, doubled or altered
// after the walk is found whichever of them it was.
//
// # Two ways in
//
//   - [Store] asks a store, in the SQL surface's macros; the
//     bytes stay in the server.
//   - [Rows] checks decoded rows, which is how a dump is checked with no
//     store ([github.com/stergiotis/boxer/public/fs/lading/ladingdump]).
//
// The rules are stated once in each language and nothing but a test makes the
// two agree: it damages a store in every way a check names, asks both, and
// compares the findings. [CheckIndex] is the store's alone, because decoded
// rows have no index.
//
// [Compare] answers a different question. It holds a snapshot against a live
// tree, and what it reports is that the tree moved on or is another one, not
// that the store is damaged.
//
// # What it costs
//
// A verification reads every stored byte in scope, several times over on a
// store: each check is a statement of its own. The server does the reading.
//
// # What a clean report does not say
//
// Every digest is in the same tables as the bytes it covers. The checks find
// what was damaged, not what was rewritten by someone who also rewrote the
// digests. And what the policy left referenced has no bytes here: its size and
// digest are taken as recorded.
package ladingverify

import (
	"errors"
	"time"

	"github.com/stergiotis/boxer/public/identity/identifier"
)

// ErrDigest is what [ReadFile] answers when a file's stored bytes are not the
// ones its digest was taken of.
var ErrDigest = errors.New("the stored content is not what the snapshot's digest was taken of")

// CheckE names one rule the rows of a snapshot are held against.
type CheckE uint8

const (
	// CheckTotals holds the commit record's entry count and byte total
	// against the entry rows. It is what notices an entry row that is gone.
	CheckTotals CheckE = iota
	// CheckDuplicate finds a path with more than one entry row. The tables
	// enforce no key, so rows inserted twice are all there.
	CheckDuplicate
	// CheckParent finds an entry whose directory has no directory entry.
	CheckParent
	// CheckBlocks holds a file's block count and size against its block
	// rows, and their ordinals against 0, 1, 2 and so on.
	CheckBlocks
	// CheckOrphan finds block rows of a path that has no entry storing
	// content.
	CheckOrphan
	// CheckLines holds the line number each block of a text file starts at
	// against the newlines before it, and the rule that every block but the
	// last ends in one. The line numbers of a content search rest on both.
	CheckLines
	// CheckBlockDigest recomputes a block's digest where one was recorded.
	// The fleet profile records none; [CheckFileDigest] covers its bytes.
	CheckBlockDigest
	// CheckFileDigest recomputes a file's digest over its blocks, for a file
	// [CheckBlocks] has nothing to say about.
	CheckFileDigest
	// CheckIndex holds the snapshot index against the root rows, both ways.
	// It is asked of the mounts in scope whatever snapshot was named: a
	// committed snapshot the index lacks is one no query can name.
	CheckIndex
)

// AllChecks lists the checks in the order they run and report.
var AllChecks = []CheckE{CheckTotals, CheckDuplicate, CheckParent, CheckBlocks, CheckOrphan,
	CheckLines, CheckBlockDigest, CheckFileDigest, CheckIndex}

// String is the check's name as reports carry it.
func (inst CheckE) String() string {
	switch inst {
	case CheckTotals:
		return "totals"
	case CheckDuplicate:
		return "duplicate"
	case CheckParent:
		return "parent"
	case CheckBlocks:
		return "blocks"
	case CheckOrphan:
		return "orphan"
	case CheckLines:
		return "lines"
	case CheckBlockDigest:
		return "block-digest"
	case CheckFileDigest:
		return "file-digest"
	case CheckIndex:
		return "index"
	}
	return "unknown"
}

// MarshalText makes the name the JSON form as well.
func (inst CheckE) MarshalText() (text []byte, err error) { return []byte(inst.String()), nil }

// DefaultMaxFindings is how many findings a report lists per check when the
// caller names no number. The counts are never capped.
const DefaultMaxFindings = 100

// Options says how much a verification does.
type Options struct {
	// MaxFindings bounds the findings listed per check; zero is
	// [DefaultMaxFindings]. [Report.Counts] says how many there were.
	MaxFindings int
}

func (inst Options) maxFindings() int {
	if inst.MaxFindings <= 0 {
		return DefaultMaxFindings
	}
	return inst.MaxFindings
}

// Finding is one thing the rows contradict themselves on.
type Finding struct {
	Check CheckE
	Mount identifier.TaggedId
	Snap  time.Time
	// Path is what the finding is about, the root key for one about the
	// snapshot as a whole.
	Path   string
	Detail string
}

// Count is how many findings one check had, listed or not.
type Count struct {
	Check    CheckE
	Findings uint64
}

// Walk is an instant of a mount that has rows and no root row: a walk that
// died, or one that is still running. No query offers its rows and they expire
// with their day, so it is no finding.
type Walk struct {
	Mount identifier.TaggedId
	Snap  time.Time
	Rows  uint64
}

// Report is what a verification read and what it found.
type Report struct {
	// Snapshots, Entries, Blocks and StoredBytes are what was in scope.
	Snapshots   uint64
	Entries     uint64
	Blocks      uint64
	StoredBytes uint64
	// Unreadable counts the entries the walk could not read and Referenced
	// the files whose content the policy left out. Neither is damage: they
	// are what the snapshot says it does not hold.
	Unreadable uint64
	Referenced uint64
	// Counts has an element for each check that ran, in [AllChecks] order.
	Counts []Count
	// Findings lists them, at most [Options.MaxFindings] per check.
	Findings []Finding
	// Unfinished is every walk without a root row of the mounts in scope.
	Unfinished []Walk
}

// Total is how many findings there were, listed or not.
func (inst Report) Total() (n uint64) {
	for _, c := range inst.Counts {
		n += c.Findings
	}
	return
}

// IsClean reports whether no check found anything.
func (inst Report) IsClean() bool { return inst.Total() == 0 }
