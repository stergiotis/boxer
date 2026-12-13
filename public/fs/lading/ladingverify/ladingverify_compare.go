package ladingverify

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"

	"lukechampine.com/blake3"

	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ChangeE is how a live tree differs from a snapshot at one path.
type ChangeE uint8

const (
	// ChangeMissing is a path of the snapshot the tree does not have.
	ChangeMissing ChangeE = iota
	// ChangeAdded is a path of the tree the snapshot does not have.
	ChangeAdded
	// ChangeKind is a node of another kind, a directory where a file was.
	ChangeKind
	// ChangeContent is a file of other bytes, or of another size.
	ChangeContent
	// ChangeTarget is a symlink that points elsewhere.
	ChangeTarget
	// ChangeUnreadable is a node of the tree that could not be read, so
	// nothing is known of it or of what is under it.
	ChangeUnreadable
)

// AllChanges lists the changes.
var AllChanges = []ChangeE{ChangeMissing, ChangeAdded, ChangeKind, ChangeContent, ChangeTarget, ChangeUnreadable}

// String is the change's name as reports carry it.
func (inst ChangeE) String() string {
	switch inst {
	case ChangeMissing:
		return "missing"
	case ChangeAdded:
		return "added"
	case ChangeKind:
		return "kind"
	case ChangeContent:
		return "content"
	case ChangeTarget:
		return "target"
	case ChangeUnreadable:
		return "unreadable"
	}
	return "unknown"
}

// MarshalText makes the name the JSON form as well.
func (inst ChangeE) MarshalText() (text []byte, err error) { return []byte(inst.String()), nil }

// Difference is one path where a live tree is not what the snapshot says.
type Difference struct {
	Path   string
	Change ChangeE
	Detail string
}

// Comparison is a snapshot held against a live tree.
type Comparison struct {
	// Entries is how many paths of the snapshot were looked up.
	Entries uint64
	// Hashed counts the files read and compared by digest, SizeOnly those
	// the snapshot records no digest of, and Unknown the entries the walk
	// itself could not read, which nothing can be compared with.
	Hashed   uint64
	SizeOnly uint64
	Unknown  uint64
	// Differences is sorted by path.
	Differences []Difference
}

// Compare holds every node of a snapshot against a live tree: that it is
// there, its kind, a symlink's target and a file's size and digest. Modes and
// modification times are not compared, since a remote or a copy seldom keeps
// them.
//
// snapshot is a view of package ladingadapter; its nodes carry the stored row
// ([fs.FileInfo.Sys]), which is where the digests are. A view that was
// preloaded, or that has no store, is read without a query per directory. The
// live tree is read in full, up to the first difference of each file.
func Compare(ctx context.Context, snapshot fs.FS, live fs.FS) (out Comparison, err error) {
	recorded := map[string]ladingmeta.LadingEntry{}
	err = fs.WalkDir(snapshot, ".", func(name string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return eb.Build().Str("path", name).Errorf("read the snapshot: %w", werr)
		}
		if cerr := ctx.Err(); cerr != nil {
			return eh.Errorf("%w", cerr)
		}
		info, ierr := d.Info()
		if ierr != nil {
			return eb.Build().Str("path", name).Errorf("read the snapshot: %w", ierr)
		}
		row, ok := info.Sys().(*ladingmeta.LadingEntry)
		if !ok {
			return eh.Errorf("the tree to compare with is not a view of a snapshot")
		}
		recorded[name] = *row
		return nil
	})
	if err != nil {
		return
	}
	out.Entries = uint64(len(recorded))

	add := func(name string, change ChangeE, detail string) {
		out.Differences = append(out.Differences, Difference{Path: name, Change: change, Detail: detail})
	}
	seen := make(map[string]struct{}, len(recorded))
	closed := map[string]struct{}{}
	err = fs.WalkDir(live, ".", func(name string, d fs.DirEntry, werr error) error {
		if cerr := ctx.Err(); cerr != nil {
			return eh.Errorf("%w", cerr)
		}
		if werr != nil {
			if name == "." {
				return eh.Errorf("read the tree: %w", werr)
			}
			seen[name], closed[name] = struct{}{}, struct{}{}
			add(name, ChangeUnreadable, werr.Error())
			return nil
		}
		seen[name] = struct{}{}
		row, ok := recorded[name]
		if !ok {
			add(name, ChangeAdded, "")
			return nil
		}
		if row.Err != "" {
			out.Unknown++
			return nil
		}
		kind := kindOf(d.Type())
		if kind != row.NodeKind {
			add(name, ChangeKind, row.NodeKind+" in the snapshot, "+kind+" in the tree")
			return nil
		}
		switch kind {
		case "symlink":
			target, lerr := fs.ReadLink(live, name)
			if lerr != nil {
				add(name, ChangeUnreadable, lerr.Error())
			} else if target != row.LinkTarget {
				add(name, ChangeTarget, row.LinkTarget+" in the snapshot, "+target+" in the tree")
			}
		case "file":
			detail, rerr := out.compareFile(live, name, row)
			if rerr != nil {
				add(name, ChangeUnreadable, rerr.Error())
			} else if detail != "" {
				add(name, ChangeContent, detail)
			}
		}
		return nil
	})
	if err != nil {
		return
	}
	for name := range recorded {
		if _, ok := seen[name]; !ok && !underAny(closed, name) {
			add(name, ChangeMissing, "")
		}
	}
	slices.SortFunc(out.Differences, func(a, b Difference) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Change, b.Change))
	})
	return
}

// compareFile says how a file differs from its row, or nothing when it does
// not. A size that differs settles it without a read.
func (inst *Comparison) compareFile(live fs.FS, name string, row ladingmeta.LadingEntry) (detail string, err error) {
	info, err := fs.Stat(live, name)
	if err != nil {
		return
	}
	if uint64(max(info.Size(), 0)) != row.Size {
		return fmt.Sprintf("%d bytes in the snapshot, %d in the tree", row.Size, info.Size()), nil
	}
	if len(row.ContentHash) == 0 {
		inst.SizeOnly++
		return
	}
	f, err := live.Open(name)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	h := blake3.New(32, nil)
	if _, err = io.Copy(h, f); err != nil {
		return
	}
	inst.Hashed++
	if !bytes.Equal(h.Sum(nil), row.ContentHash) {
		detail = "the same size and other bytes"
	}
	return
}

// underAny reports whether a directory above name is one of dirs.
func underAny(dirs map[string]struct{}, name string) bool {
	if len(dirs) == 0 {
		return false
	}
	for d := path.Dir(name); d != "."; d = path.Dir(d) {
		if _, ok := dirs[d]; ok {
			return true
		}
	}
	return false
}

// kindOf is a node's kind in the words the walker stores.
func kindOf(m fs.FileMode) string {
	switch {
	case m.IsRegular():
		return "file"
	case m.IsDir():
		return "dir"
	case m&fs.ModeSymlink != 0:
		return "symlink"
	}
	return "other"
}

// ReadFile reads a file of a snapshot's view whole, as [fs.ReadFile] does, and
// holds what it read against the digest the walk recorded. Content that does
// not match is not returned: the error wraps [ErrDigest]. A file the snapshot
// has no digest of is returned as it was read.
func ReadFile(snapshot fs.FS, name string) (data []byte, err error) {
	info, err := fs.Stat(snapshot, name)
	if err != nil {
		return
	}
	data, err = fs.ReadFile(snapshot, name)
	if err != nil {
		return
	}
	row, ok := info.Sys().(*ladingmeta.LadingEntry)
	if !ok || len(row.ContentHash) == 0 {
		return
	}
	if got := blake3.Sum256(data); !bytes.Equal(got[:], row.ContentHash) {
		return nil, eb.Build().Str("path", name).Errorf("%w", ErrDigest)
	}
	return
}
