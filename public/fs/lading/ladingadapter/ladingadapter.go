// Package ladingadapter turns one snapshot of one mount into an `io/fs.FS`
// (ADR-0198 §SD8).
//
// The view is pinned: [Open] fixes the mount and the snapshot, and every query
// the adapter issues carries both. Nothing it returns can change afterwards —
// a walk running against the same mount writes a different `ts` and is
// invisible here until someone opens it. That is the property the caches below
// rest on: an immutable view needs no invalidation, so there is none.
//
// # What it costs
//
// Every miss is a query, so this is a batch and templating surface, not a hot
// serving path — millisecond latency per call, and never a write. What makes
// it affordable is the key: `(mount, snapshot, path)` makes a Stat a point
// lookup, a subtree a `startsWith` range, and a directory a bloom-filtered
// equality on the materialised `dir`.
//
// # A view with no store
//
// [OpenRows] is the same view over rows the caller already has, a file's
// for one (package ladingdump). Nothing is a query, so nothing above about
// cost applies, and the three things a store's view leaves to SQL are said
// in Go there: the pin, the commit rule and the path constraint. Everything
// else is this package's code for both.
//
// # Symlinks
//
// The store records a link, never what it points at — that is the walker's
// contract, and [FS.Lstat] and [FS.ReadLink] serve it verbatim. Reading is the
// other half: `io/fs` says an FS that implements ReadLinkFS resolves links on
// Open and Stat, so this one does, within the snapshot and with a depth limit.
// The snapshot holds the graph; the adapter interprets it the way `io/fs`
// callers expect.
package ladingadapter

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/fs/fsmatch"
	"github.com/stergiotis/boxer/public/fs/lading"
	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// Errors a caller can match on. Everything else arrives as an *fs.PathError
// wrapping one of these or a store failure.
var (
	// ErrNoContent is what reading an entry the snapshot stats but does not
	// hold returns — a directory, a symlink, or a file under a metadata-only
	// policy. The entry lists and stats; it has no bytes.
	ErrNoContent = errors.New("lading: entry carries no stored content")
	// ErrReferenced is what reading a `ref` entry returns without a
	// [SourceFetcherI]. The file was too large for the mount's inline
	// threshold, so the snapshot kept its size, its mtime and its hash but
	// not its bytes.
	ErrReferenced = errors.New("lading: entry content is referenced, not stored; no source fetcher configured")
	// ErrTooManyLinks is a symlink cycle, or a chain deeper than the limit.
	ErrTooManyLinks = errors.New("lading: too many levels of symbolic links")
)

// maxLinkDepth bounds symlink resolution. The number is a fs convention, not a
// property of the store; a snapshot can hold a cycle because the source did.
const maxLinkDepth = 32

// SourceFetcherI serves the bytes of an entry the snapshot only references.
//
// A `ref` entry is one the mount's policy decided not to store: the snapshot
// has everything about it except its content. Where that content is still
// reachable — the live tree, an object store, whatever the mount was of — a
// fetcher hands it back, and the hash on the entry is what a caller checks it
// against.
//
// The default is no fetcher, and then reading a `ref` entry fails with
// [ErrReferenced] rather than pretending the file is empty.
type SourceFetcherI interface {
	FetchContent(ctx context.Context, mount identifier.TaggedId, snap time.Time, name string, contentHash []byte) ([]byte, error)
}

// Option configures an [FS].
type Option func(*FS)

// WithSourceFetcher serves `ref` entries from a live source.
func WithSourceFetcher(f SourceFetcherI) Option {
	return func(inst *FS) { inst.fetcher = f }
}

// WithContext binds the context the adapter's queries run under.
//
// `io/fs` has no context in its signatures, so it has to be held rather than
// passed. One per FS, fixed at Open: a cancelled context makes every later
// call fail, which is what a caller cancelling a batch wants.
func WithContext(ctx context.Context) Option {
	return func(inst *FS) { inst.ctx = ctx }
}

// FS is one snapshot of one mount as a read-only file system.
//
// It implements [fs.StatFS], [fs.ReadDirFS], [fs.ReadFileFS], [fs.GlobFS],
// [fs.ReadLinkFS] and [fs.SubFS]. It is not safe for concurrent use: the
// generated stores it reads through are single-goroutine, so an FS is one
// goroutine's handle on a snapshot. A view of rows it was given ([OpenRows])
// is the exception: it has no store and changes nothing once built, so it,
// its Subs and the files it opens may be read from several goroutines, a
// file by one at a time.
type FS struct {
	st      lading.Stores
	mount   identifier.TaggedId
	snap    time.Time
	ctx     context.Context
	fetcher SourceFetcherI

	// prefix is non-empty for an FS returned by Sub: every name is resolved
	// under it, and every name handed back is relative to it.
	prefix string

	// entries and dirs cache what has been read. No invalidation, no TTL and
	// no size bound: the view is immutable, so a hit is always right, and the
	// working set is the caller's own access pattern.
	entries map[string]*entry
	dirs    map[string][]*entry

	// complete is whether the pinned instant is a complete snapshot — whether
	// its root row carries the commit record (ADR-0198 §SD6). Answered once,
	// by the first query, and shared with every Sub: a pointer so the copy
	// Sub makes sees the same answer.
	complete *completeness

	// held is the snapshot read whole by [FS.Preload]; shared with every Sub,
	// as complete is.
	held *held
}

// completeness is the once-asked answer to "does this snapshot have a root
// row". Nil answer means not asked yet.
type completeness struct {
	asked bool
	yes   bool
}

var (
	_ fs.StatFS     = (*FS)(nil)
	_ fs.ReadDirFS  = (*FS)(nil)
	_ fs.ReadFileFS = (*FS)(nil)
	_ fs.GlobFS     = (*FS)(nil)
	_ fs.ReadLinkFS = (*FS)(nil)
	_ fs.SubFS      = (*FS)(nil)
	_ fsmatch.FS    = (*FS)(nil)
)

// entry is one decoded row, with the path it was read under.
type entry struct {
	name string
	row  ladingmeta.LadingEntry
}

// Open pins one snapshot of one mount and returns it as a file system.
//
// snap is the snapshot's instant — a value from [Snapshots] or [Latest], or
// the one a walk returned. Nothing is read here: the first query is the first
// call on the result.
func Open(st lading.Stores, mount identifier.TaggedId, snap time.Time, opts ...Option) (inst *FS, err error) {
	if st.Meta == nil {
		err = eh.Errorf("no entry store")
		return
	}
	if !mount.IsValid() {
		err = eh.Errorf("mount id is not a valid tagged id")
		return
	}
	inst = newFS(mount, snap, opts)
	inst.st = st
	return
}

// newFS is a view with nothing read and no store.
func newFS(mount identifier.TaggedId, snap time.Time, opts []Option) (inst *FS) {
	inst = &FS{
		mount: mount, snap: snap.UTC(), ctx: context.Background(), //boxer:lint disable=CS020 reason="documented root: the default until WithContext binds the caller's; fs.FS carries no ctx per call"
		entries:  map[string]*entry{},
		dirs:     map[string][]*entry{},
		complete: &completeness{},
		held:     &held{},
	}
	for _, o := range opts {
		o(inst)
	}
	return
}

// Snap is the instant this view is pinned to.
func (inst *FS) Snap() time.Time { return inst.snap }

// Mount is the mount this view is of.
func (inst *FS) Mount() identifier.TaggedId { return inst.mount }

// --- the io/fs surface.

// Open opens a file for reading, following symlinks.
func (inst *FS) Open(name string) (fs.File, error) {
	e, err := inst.resolve(name)
	if err != nil {
		return nil, pathErr("open", name, err)
	}
	return inst.openEntry(name, e)
}

// Stat follows symlinks; [FS.Lstat] does not.
func (inst *FS) Stat(name string) (fs.FileInfo, error) {
	e, err := inst.resolve(name)
	if err != nil {
		return nil, pathErr("stat", name, err)
	}
	return infoOf(e), nil
}

// Lstat describes the named node without following it — a symlink stats as a
// symlink.
func (inst *FS) Lstat(name string) (fs.FileInfo, error) {
	e, err := inst.lookup(name)
	if err != nil {
		return nil, pathErr("lstat", name, err)
	}
	return infoOf(e), nil
}

// ReadLink returns a symlink's target exactly as the source held it —
// unresolved, and relative if it was relative.
func (inst *FS) ReadLink(name string) (string, error) {
	e, err := inst.lookup(name)
	if err != nil {
		return "", pathErr("readlink", name, err)
	}
	if !isSymlink(e) {
		return "", pathErr("readlink", name, fs.ErrInvalid)
	}
	return e.row.LinkTarget, nil
}

// ReadDir lists a directory, sorted by filename as [fs.ReadDirFS] requires.
//
// One query: `dir = <name>` over the materialised tree column, which is what
// the bloom filter on it exists for. The sort is in memory — the store's key
// orders by the whole path, and a directory's own order is a different
// question.
func (inst *FS) ReadDir(name string) ([]fs.DirEntry, error) {
	e, err := inst.resolve(name)
	if err != nil {
		return nil, pathErr("readdir", name, err)
	}
	if !modeOf(e).IsDir() {
		return nil, pathErr("readdir", name, errors.New("not a directory"))
	}
	kids, err := inst.children(e.name)
	if err != nil {
		return nil, pathErr("readdir", name, err)
	}
	out := make([]fs.DirEntry, 0, len(kids))
	for _, k := range kids {
		out = append(out, fs.FileInfoToDirEntry(infoOf(k)))
	}
	return out, nil
}

// ReadFile returns a file's whole content.
func (inst *FS) ReadFile(name string) ([]byte, error) {
	e, err := inst.resolve(name)
	if err != nil {
		return nil, pathErr("readfile", name, err)
	}
	data, err := inst.content(e)
	if err != nil {
		return nil, pathErr("readfile", name, err)
	}
	return data, nil
}

// Glob matches against the tree, with [path.Match]'s semantics.
//
// A pattern with no meta characters is one Stat. Anything else walks, because
// matching in SQL would mean re-implementing [path.Match] in RE2 and having
// the edge cases agree — a divergence a caller would not see and a test would
// find only by luck. The SQL surface offers `match()` directly for callers who
// want a regular expression rather than a glob.
func (inst *FS) Glob(pattern string) ([]string, error) {
	if _, err := path.Match(pattern, ""); err != nil {
		return nil, err
	}
	if !strings.ContainsAny(pattern, "*?[\\") {
		// A pattern that matches nothing is an empty result, per path/filepath
		// — but a query that failed is not "nothing", and returning nil for it
		// would report a dead server or a cancelled context as an empty tree.
		if _, err := inst.Stat(pattern); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil
			}
			return nil, err
		}
		return []string{pattern}, nil
	}
	return fs.Glob(struct{ fs.FS }{inst}, pattern)
}

// MatchPaths lists the entries under dir whose path matches pattern, in one
// query: `match()` over the path column inside a `startsWith` range on the
// same key — the push-down [fsmatch.FS] describes, and the reason a browser
// over a snapshot filters a subtree at the cost of one directory listing
// rather than one per directory. pattern is RE2, which ClickHouse's match()
// and Go's regexp share; an invalid one is the server's error, returned.
// Paths are this FS's own (a Sub's are relative to its root), and so is what
// the pattern sees.
//
// A view with no store ([OpenRows]) has nowhere to push the pattern down to
// and answers [errors.ErrUnsupported], which [fsmatch.FS] makes a consumer's
// cue to walk; the walk is over rows already held.
func (inst *FS) MatchPaths(dir, pattern string, hidden bool, limit int) (matches []fsmatch.Match, more bool, err error) {
	if !fs.ValidPath(dir) {
		return nil, false, pathErr("match", dir, fs.ErrInvalid)
	}
	if inst.st.Meta == nil {
		return nil, false, errors.ErrUnsupported
	}
	full := inst.full(dir)
	col := ladingschema.ColNaturalKey
	// rel is the path as this FS names it; under is the path below dir —
	// both are the stored path with a prefix cut off, 1-based as ClickHouse
	// counts.
	rel := col
	if inst.prefix != "" {
		rel = fmt.Sprintf("substring(%s, %d)", col, len(inst.prefix)+2)
	}
	under := rel
	preds := make([]string, 0, 3)
	if full == "." {
		preds = append(preds, col+" != '.'")
	} else {
		preds = append(preds, fmt.Sprintf("startsWith(%s, %s)", col, ladingschema.QuoteLiteral(full+"/")))
		under = fmt.Sprintf("substring(%s, %d)", col, len(full)+2)
	}
	preds = append(preds, fmt.Sprintf("match(%s, %s)", rel, ladingschema.QuoteLiteral(pattern)))
	if !hidden {
		preds = append(preds, fmt.Sprintf("NOT arrayExists(s -> startsWith(s, '.'), splitByChar('/', %s))", under))
	}
	n := 0
	if limit > 0 {
		n = limit + 1
	}
	rows, err := inst.scan(strings.Join(preds, " AND "), n)
	if err != nil {
		return nil, false, pathErr("match", dir, err)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
	if limit > 0 && len(rows) > limit {
		rows, more = rows[:limit], true
	}
	matches = make([]fsmatch.Match, 0, len(rows))
	for _, r := range rows {
		if _, hit := inst.entries[r.name]; !hit {
			inst.entries[r.name] = r
		}
		name := r.name
		if inst.prefix != "" {
			name = strings.TrimPrefix(name, inst.prefix+"/")
		}
		matches = append(matches, fsmatch.Match{Path: name, Info: infoOf(r)})
	}
	return
}

// Sub returns the subtree rooted at dir as a file system of its own. It shares
// this one's caches and its pinning: a Sub of a snapshot is the same snapshot.
func (inst *FS) Sub(dir string) (fs.FS, error) {
	if !fs.ValidPath(dir) {
		return nil, pathErr("sub", dir, fs.ErrInvalid)
	}
	if dir == "." {
		return inst, nil
	}
	e, err := inst.resolve(dir)
	if err != nil {
		return nil, pathErr("sub", dir, err)
	}
	if !modeOf(e).IsDir() {
		return nil, pathErr("sub", dir, errors.New("not a directory"))
	}
	sub := *inst
	sub.prefix = e.name
	return &sub, nil
}

// --- resolution.

// contains reports whether a full snapshot path is inside this FS's subtree.
// The whole snapshot contains everything; a Sub contains its own root and what
// is under it.
func (inst *FS) contains(full string) bool {
	if inst.prefix == "" {
		return true
	}
	return full == inst.prefix || strings.HasPrefix(full, inst.prefix+"/")
}

// full maps a name in this FS's namespace to the snapshot's.
func (inst *FS) full(name string) string {
	if inst.prefix == "" {
		return name
	}
	if name == "." {
		return inst.prefix
	}
	return inst.prefix + "/" + name
}

// lookup is one entry by name, without following a symlink in its last
// component. Links in the components before it are followed — a path through
// a linked directory names what is under the directory it points at.
func (inst *FS) lookup(name string) (*entry, error) {
	if !fs.ValidPath(name) {
		return nil, fs.ErrInvalid
	}
	return inst.walkPath(inst.full(name), false)
}

// resolve is [FS.lookup] with the last component's symlinks followed too, the
// way io/fs expects of a ReadLinkFS. A target is interpreted relative to the
// link's own directory, and an absolute target is taken as rooted at the
// snapshot — a snapshot has no other root to offer.
func (inst *FS) resolve(name string) (*entry, error) {
	if !fs.ValidPath(name) {
		return nil, fs.ErrInvalid
	}
	return inst.walkPath(inst.full(name), true)
}

// walkPath resolves a full snapshot path component by component, following
// every symlink on the way and, when follow is set, the one the path ends in.
// All links followed share one maxLinkDepth budget.
//
// The exact path is tried first: the walker never descends into a link, so a
// row under a path means no component above it is one, and the common case
// stays one point lookup. Only a miss looks for a linked ancestor.
func (inst *FS) walkPath(full string, follow bool) (*entry, error) {
	depth := 0
	for {
		e, err := inst.byPath(full)
		if errors.Is(err, fs.ErrNotExist) {
			next, moved, aerr := inst.viaLinkedAncestor(full, &depth)
			if aerr != nil {
				return nil, aerr
			}
			if !moved {
				return nil, err
			}
			full = next
			continue
		}
		if err != nil {
			return nil, err
		}
		if !follow || !isSymlink(e) {
			return e, nil
		}
		full, err = inst.linkTarget(e, &depth)
		if err != nil {
			return nil, err
		}
	}
}

// viaLinkedAncestor finds the first component of full that is a symlink and
// rewrites full through the link's target. moved is false when every ancestor
// is a real directory, i.e. full is simply absent.
func (inst *FS) viaLinkedAncestor(full string, depth *int) (next string, moved bool, err error) {
	comps := strings.Split(full, "/")
	for i := 1; i < len(comps); i++ {
		prefix := strings.Join(comps[:i], "/")
		pe, perr := inst.byPath(prefix)
		if perr != nil {
			return "", false, perr
		}
		if isSymlink(pe) {
			target, terr := inst.linkTarget(pe, depth)
			if terr != nil {
				return "", false, terr
			}
			rest := strings.Join(comps[i:], "/")
			if target == "." {
				return rest, true, nil
			}
			return target + "/" + rest, true, nil
		}
		if !modeOf(pe).IsDir() {
			return "", false, fs.ErrNotExist
		}
	}
	return "", false, nil
}

// linkTarget is the full snapshot path one symlink names, counted against the
// depth budget.
func (inst *FS) linkTarget(e *entry, depth *int) (next string, err error) {
	if *depth >= maxLinkDepth {
		return "", ErrTooManyLinks
	}
	*depth++
	target := e.row.LinkTarget
	if target == "" {
		return "", fs.ErrInvalid
	}
	if strings.HasPrefix(target, "/") {
		next = path.Clean(strings.TrimPrefix(target, "/"))
	} else {
		next = path.Join(path.Dir(e.name), target)
	}
	if next == "" || !fs.ValidPath(next) {
		return "", fs.ErrInvalid
	}
	if !inst.contains(next) {
		// A Sub is a boundary, not a relabelling: resolution walks full
		// snapshot paths, so without this a link inside the subtree could
		// name anything in the snapshot and be followed there. `..` above
		// the snapshot root is already refused by fs.ValidPath; this is
		// the same refusal one level in.
		return "", fs.ErrNotExist
	}
	return next, nil
}

// byPath reads one entry of the snapshot, by its full path.
func (inst *FS) byPath(full string) (*entry, error) {
	if e, hit := inst.entries[full]; hit {
		if e == nil {
			return nil, fs.ErrNotExist
		}
		return e, nil
	}
	if inst.held.done {
		return nil, fs.ErrNotExist
	}
	rows, err := inst.scan(fmt.Sprintf("%s = %s", ladingschema.ColNaturalKey, ladingschema.QuoteLiteral(full)), 1)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		// Absence is cacheable for the same reason presence is: the view
		// cannot gain a row.
		inst.entries[full] = nil
		return nil, fs.ErrNotExist
	}
	inst.entries[full] = rows[0]
	return rows[0], nil
}

// children lists one directory, from the materialised `dir` column.
func (inst *FS) children(full string) ([]*entry, error) {
	if kids, hit := inst.dirs[full]; hit {
		return kids, nil
	}
	if inst.held.done {
		return nil, nil
	}
	// The root's children carry dir = '.', every other directory's carry the
	// directory's own path — which is what the materialised column computes.
	rows, err := inst.scan(fmt.Sprintf("dir = %s", ladingschema.QuoteLiteral(full)), 0)
	if err != nil {
		return nil, err
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
	for _, r := range rows {
		if _, hit := inst.entries[r.name]; !hit {
			inst.entries[r.name] = r
		}
	}
	inst.dirs[full] = rows
	return rows, nil
}

// scan runs one query over this snapshot's entry rows.
//
// Every predicate is ANDed onto the pinning — mount, snapshot and the expiry
// cutoff — so a caller of this package cannot reach another mount's rows,
// another snapshot's, or a snapshot the rest of the store has stopped
// offering, whatever it asks for. The first scan also asks whether the
// snapshot is complete at all ([FS.ensureComplete]); a walk that died before
// its root row is not a view, however many rows it left behind.
//
// The cutoff is [ladingschema.NotExpired], the same spelling the macros use.
// Without it this adapter — and therefore the SFTP head above it — would keep
// serving a snapshot that `fs()` and Snapshots() already report as gone,
// because `ttl_only_drop_parts = 1` leaves a partly expired part on disk until
// an explicit OPTIMIZE FINAL.
func (inst *FS) scan(pred string, limit int) (out []*entry, err error) {
	err = inst.ensureComplete()
	if err != nil {
		return nil, err
	}
	where := inst.pinned() + " AND (" + pred + ")"
	for ent, serr := range inst.st.Meta.ScanLadingEntry(inst.ctx, recordstore.ScanOpts{
		ExtraPredicate: where, Limit: limit,
	}) {
		if serr != nil {
			return nil, serr
		}
		if !ent.LadingEntry.Has {
			continue
		}
		out = append(out, &entry{name: string(ent.NaturalKey), row: ent.LadingEntry.Val})
	}
	return
}

// --- small helpers.

// pinned is the predicate every query of this view carries: its mount, its
// snapshot and the expiry cutoff.
func (inst *FS) pinned() string {
	return ladingschema.PinPredicate(inst.mount, inst.snap)
}

// ensureComplete applies the commit rule (ADR-0198 §SD6) to the pinned
// instant: a snapshot exists exactly when its root row carries the commit
// record, and a view of anything else answers [fs.ErrNotExist] for every name.
//
// The macros resolve completeness from the index and the SFTP head checks it
// before opening a view; without this, the Go surface was the one path that
// read a half-written walk back as a file system. Asked once per snapshot —
// the answer cannot change, so it is cached beside the entries — and asked of
// the entry table rather than the index, so the adapter needs no layout: the
// root row is a row of the table it already reads.
func (inst *FS) ensureComplete() (err error) {
	if inst.complete.asked {
		if !inst.complete.yes {
			return fs.ErrNotExist
		}
		return nil
	}
	pred := inst.pinned() + " AND " + ladingschema.ColNaturalKey + " = " + ladingschema.QuoteLiteral(ladingschema.RootKey)
	found := false
	for ent, serr := range inst.st.Meta.ScanLadingSnapshot(inst.ctx, recordstore.ScanOpts{
		ExtraPredicate: pred, Limit: 1,
	}) {
		if serr != nil {
			return serr
		}
		if ent.LadingSnapshot.Has {
			found = true
		}
	}
	inst.complete.asked, inst.complete.yes = true, found
	if !found {
		return fs.ErrNotExist
	}
	return nil
}

func isSymlink(e *entry) bool { return modeOf(e)&fs.ModeSymlink != 0 }

func pathErr(op, name string, err error) error {
	return &fs.PathError{Op: op, Path: name, Err: err}
}
