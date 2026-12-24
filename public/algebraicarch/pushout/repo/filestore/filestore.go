// Package filestore is the reference [repo.StorageI] implementation: a
// transparent on-disk layout under one root directory, hardened for
// crash consistency.
//
//	<root>/applied.txt          one 64-hex hash per line, apply order
//	<root>/snapshot.bin         repo.Snapshot (own framing, see below)
//	<root>/retention.txt        one "<64-hex> <index> <unixnano>[ purged]" per line
//	<root>/changes/<hh>/<hash>  framed envelopes, sharded by first byte
//	<root>/lock                 advisory inter-process lock (see lock_unix.go)
//
// Durability discipline: envelope files and the snapshot are written to
// a temp file in the destination directory, fsynced, renamed into
// place, and the directory fsynced (atomic replace). Log appends use
// O_APPEND + fsync; Open repairs a last line that lacks its newline: part of a
// hash is cut off, a whole one kept. After a log write that failed but may
// have landed, the store refuses further ones (repo.ErrReopen).
// ReplaceApplied rewrites the whole log atomically via the same temp+rename
// path, and so does UpdateRetention: the ledger is one file, so a delta is
// folded into the set in memory and the file replaced — the whole-value write
// is this store's implementation choice, not the seam's contract (ADR-0221).
//
// The layout stays human-debuggable on purpose: envelopes are framed
// cbor1 by default and the applied log is a text file.
package filestore

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"

	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/repo"
)

// ErrLocked is returned by Open when another live process already holds
// the store's directory lock. The engine assumes a single writer per
// store (StorageI methods run under the engine's in-memory locks); two
// processes on one root would interleave applied-log and snapshot writes
// and corrupt acknowledged state, so Open refuses rather than race.
var ErrLocked = errors.New("store directory is locked by another process")

// Store implements repo.StorageI over a root directory.
type Store struct {
	root string
	// lockFile holds the advisory whole-directory lock for this store's
	// lifetime (see acquireLock); Close releases it, and process death
	// releases it automatically (no stale lock to clean up after a crash).
	// nil on platforms without advisory locking.
	lockFile *os.File
	// logErr is the failed log write after which the log on disk may hold
	// what the caller was told failed; log writes are refused from then on.
	logErr error
	// syncLog makes an append to the log durable; tests make it fail.
	syncLog func(f *os.File) error
}

var _ repo.StorageI = (*Store)(nil)

// Open creates (if needed) and opens a store rooted at dir. It takes an
// advisory inter-process lock on dir; a second Open against a root a live
// process already holds fails with ErrLocked. An applied log a crash cut short
// is repaired here (repairLog), before anything can follow it.
func Open(dir string) (st *Store, err error) {
	if err = os.MkdirAll(filepath.Join(dir, "changes"), 0o755); err != nil {
		err = eh.Errorf("create store layout: %w", err)
		return
	}
	lockFile, lerr := acquireLock(dir)
	if lerr != nil {
		err = lerr
		return
	}
	opened := &Store{root: dir, lockFile: lockFile, syncLog: (*os.File).Sync}
	if err = opened.repairLog(); err != nil {
		_ = opened.Close()
		return
	}
	st = opened
	return
}

// repairLog leaves an applied log that ends in a newline, creating an empty
// one in a fresh store, and makes the store's layout durable. A last line
// without its newline was never acknowledged: a whole hash is completed, a
// part of one is cut off.
func (inst *Store) repairLog() (err error) {
	f, err := os.OpenFile(inst.appliedPath(), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return eh.Errorf("open applied log: %w", err)
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = eh.Errorf("close applied log: %w", cerr)
		}
	}()
	data, err := io.ReadAll(f)
	if err != nil {
		return eh.Errorf("read applied log: %w", err)
	}
	whole := bytes.LastIndexByte(data, '\n') + 1
	if tail := data[whole:]; len(tail) > 0 {
		var h t.PatchHash
		if h.UnmarshalText(tail) == nil {
			_, err = f.WriteAt([]byte{'\n'}, int64(len(data)))
		} else {
			err = f.Truncate(int64(whole))
		}
		if err == nil {
			err = f.Sync()
		}
		if err != nil {
			return eh.Errorf("repair applied log: %w", err)
		}
	}
	for _, dir := range []string{filepath.Join(inst.root, "changes"), inst.root} {
		if err = syncDir(dir); err != nil {
			return
		}
	}
	// A parent this process may not list was not created by it either.
	if err = syncDir(filepath.Dir(inst.root)); errors.Is(err, fs.ErrPermission) {
		err = nil
	}
	return
}

func (inst *Store) appliedPath() string  { return filepath.Join(inst.root, "applied.txt") }
func (inst *Store) snapshotPath() string { return filepath.Join(inst.root, "snapshot.bin") }

func (inst *Store) envelopePath(h t.PatchHash) string {
	hexHash := hex.EncodeToString(h[:])
	return filepath.Join(inst.root, "changes", hexHash[:2], hexHash)
}

// writeAtomic writes data to path via temp file + fsync + rename +
// directory fsync.
func writeAtomic(path string, data []byte) (err error) {
	if err = writeAtomicNoDirSync(path, data); err != nil {
		return
	}
	err = syncDir(filepath.Dir(path))
	return
}

// writeAtomicNoDirSync is writeAtomic without the final directory
// fsync, for a batch that syncs each directory once at the end.
func writeAtomicNoDirSync(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	switch err = os.Mkdir(dir, 0o755); {
	case err == nil:
		if err = syncDir(filepath.Dir(dir)); err != nil {
			_ = os.Remove(dir) // so that a retry syncs again
			return
		}
	case !errors.Is(err, fs.ErrExist):
		return eh.Errorf("mkdir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return eh.Errorf("temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }() // no-op after successful rename
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return eh.Errorf("write: %w", err)
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return eh.Errorf("fsync: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return eh.Errorf("close: %w", err)
	}
	if err = os.Rename(tmpName, path); err != nil {
		return eh.Errorf("rename: %w", err)
	}
	return
}

func syncDir(dir string) (err error) {
	d, err := os.Open(dir)
	if err != nil {
		return eh.Errorf("open dir: %w", err)
	}
	serr := d.Sync()
	cerr := d.Close()
	if serr != nil {
		err = eh.Errorf("fsync dir: %w", serr)
		return
	}
	if cerr != nil {
		err = eh.Errorf("close dir: %w", cerr)
	}
	return
}

func (inst *Store) PutEnvelope(ctx context.Context, h t.PatchHash, framed []byte) (err error) {
	path := inst.envelopePath(h)
	if _, serr := os.Stat(path); serr == nil {
		// Content-addressed and immutable: first write wins.
		return
	}
	err = writeAtomic(path, framed)
	return
}

// PutEnvelopes writes each new envelope through the temp+fsync+rename
// path but fsyncs each shard directory once at the end, so a batch of
// n envelopes costs n file fsyncs plus at most 256 directory fsyncs
// rather than 2n. A crash mid-batch leaves any subset durable — the
// contract's "consecutive PutEnvelope" shape.
func (inst *Store) PutEnvelopes(ctx context.Context, envs []repo.Envelope) (err error) {
	dirs := make(map[string]struct{})
	for _, e := range envs {
		if err = ctx.Err(); err != nil {
			return
		}
		path := inst.envelopePath(e.Hash)
		if _, serr := os.Stat(path); serr == nil {
			continue // first write wins
		}
		if err = writeAtomicNoDirSync(path, e.Framed); err != nil {
			return
		}
		dirs[filepath.Dir(path)] = struct{}{}
	}
	for dir := range dirs {
		if err = syncDir(dir); err != nil {
			return
		}
	}
	return
}

// LoadEnvelopes is one file read per hash, in request order.
func (inst *Store) LoadEnvelopes(ctx context.Context, hs []t.PatchHash) iter.Seq2[repo.Envelope, error] {
	return repo.LoadEnvelopesOneByOne(ctx, inst, hs)
}

func (inst *Store) GetEnvelope(ctx context.Context, h t.PatchHash) (framed []byte, err error) {
	framed, rerr := os.ReadFile(inst.envelopePath(h))
	if rerr != nil {
		if errors.Is(rerr, fs.ErrNotExist) {
			err = eb.Build().Stringer("patchHash", h).Errorf("no envelope for that patch: %w", repo.ErrEnvelopeNotFound)
			return
		}
		err = eb.Build().Stringer("patchHash", h).Errorf("read envelope: %w", rerr)
	}
	return
}

func (inst *Store) AppendApplied(ctx context.Context, h t.PatchHash) (err error) {
	return inst.AppendAppliedBatch(ctx, []t.PatchHash{h})
}

// AppendAppliedBatch is one O_APPEND write and one fsync for the whole
// batch. A crash mid-write leaves a prefix of whole lines plus at most one
// torn line, which Open repairs.
func (inst *Store) AppendAppliedBatch(ctx context.Context, hs []t.PatchHash) (err error) {
	if len(hs) == 0 {
		return
	}
	if err = inst.checkLog(); err != nil {
		return
	}
	f, oerr := os.OpenFile(inst.appliedPath(), os.O_WRONLY|os.O_APPEND, 0o644)
	if oerr != nil {
		err = eh.Errorf("open applied log: %w", oerr)
		return
	}
	_, werr := f.Write(logLines(hs))
	serr := inst.syncLog(f)
	cerr := f.Close()
	if err = errors.Join(werr, serr, cerr); err != nil {
		err = inst.logFailed(err)
	}
	return
}

func (inst *Store) ReplaceApplied(ctx context.Context, hs []t.PatchHash) (err error) {
	if err = inst.checkLog(); err != nil {
		return
	}
	if err = writeAtomicNoDirSync(inst.appliedPath(), logLines(hs)); err != nil {
		return // the old log is still in place
	}
	if err = syncDir(inst.root); err != nil {
		err = inst.logFailed(err)
	}
	return
}

func logLines(hs []t.PatchHash) (lines []byte) {
	lines = make([]byte, 0, len(hs)*65)
	for _, h := range hs {
		lines = hex.AppendEncode(lines, h[:])
		lines = append(lines, '\n')
	}
	return
}

func (inst *Store) checkLog() (err error) {
	if inst.logErr != nil {
		err = eh.Errorf("%w: %w", repo.ErrReopen, inst.logErr)
	}
	return
}

// logFailed records a log write that failed after it may have reached the
// disk, so that later ones are refused.
func (inst *Store) logFailed(cause error) error {
	inst.logErr = cause
	return eh.Errorf("write applied log: %w", cause)
}

func (inst *Store) LoadApplied(ctx context.Context) (hs []t.PatchHash, err error) {
	data, rerr := os.ReadFile(inst.appliedPath())
	if rerr != nil {
		err = eh.Errorf("read applied log: %w", rerr)
		return
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		if line == "" {
			continue
		}
		var h t.PatchHash
		if uerr := h.UnmarshalText([]byte(line)); uerr != nil {
			err = eb.Build().Int("line", i+1).Errorf("applied log line is malformed: %w", uerr)
			return
		}
		hs = append(hs, h)
	}
	return
}

// Snapshot file framing: "PSNP" | uvarint(count) | count×hash32 |
// pushoutgraph bytes (rest of file).
const snapshotMagic = "PSNP"

func (inst *Store) SaveSnapshot(ctx context.Context, snap repo.Snapshot) (err error) {
	buf := make([]byte, 0, 4+10+len(snap.Applied)*32+len(snap.PushoutGraph))
	buf = append(buf, snapshotMagic...)
	buf = binary.AppendUvarint(buf, uint64(len(snap.Applied)))
	for _, h := range snap.Applied {
		buf = append(buf, h[:]...)
	}
	buf = append(buf, snap.PushoutGraph...)
	err = writeAtomic(inst.snapshotPath(), buf)
	return
}

func (inst *Store) LoadSnapshot(ctx context.Context) (snap repo.Snapshot, ok bool, err error) {
	data, rerr := os.ReadFile(inst.snapshotPath())
	if rerr != nil {
		if errors.Is(rerr, fs.ErrNotExist) {
			return
		}
		err = eh.Errorf("read snapshot: %w", rerr)
		return
	}
	if len(data) < len(snapshotMagic) || string(data[:len(snapshotMagic)]) != snapshotMagic {
		err = eh.Errorf("snapshot file magic mismatch")
		return
	}
	rest := data[len(snapshotMagic):]
	n, used := binary.Uvarint(rest)
	if used <= 0 || n > uint64(len(rest)-used)/32 {
		err = eh.Errorf("snapshot file applied-list truncated")
		return
	}
	rest = rest[used:]
	snap.Applied = make([]t.PatchHash, n)
	for i := range snap.Applied {
		copy(snap.Applied[i][:], rest[i*32:(i+1)*32])
	}
	snap.PushoutGraph = rest[n*32:]
	ok = true
	return
}

func (inst *Store) retentionPath() string { return filepath.Join(inst.root, "retention.txt") }

// UpdateRetention folds the delta into the ledger read from disk and
// atomically replaces the file. Entries are written sorted by node id
// (deterministic, debuggable); an empty set writes an empty file.
func (inst *Store) UpdateRetention(ctx context.Context, delta repo.RetentionDelta) (err error) {
	current, err := inst.LoadRetention(ctx)
	if err != nil {
		return
	}
	sorted := repo.ApplyRetentionDelta(current, delta)
	slices.SortFunc(sorted, func(a, b repo.RetentionEntry) int { return t.CompareNodeID(a.Node, b.Node) })
	var sb strings.Builder
	for _, e := range sorted {
		sb.WriteString(hex.EncodeToString(e.Node.Patch[:]))
		sb.WriteByte(' ')
		sb.WriteString(strconv.FormatUint(e.Node.Index, 10))
		sb.WriteByte(' ')
		sb.WriteString(strconv.FormatInt(e.UnixNano, 10))
		if e.Purged {
			sb.WriteString(" purged")
		}
		sb.WriteByte('\n')
	}
	err = writeAtomic(inst.retentionPath(), []byte(sb.String()))
	return
}

// LoadRetention reads the retention ledger. A missing file (fresh store)
// yields an empty slice. The whole file is replaced atomically, so there
// is no torn-tail case: any malformed line is corruption.
func (inst *Store) LoadRetention(ctx context.Context) (entries []repo.RetentionEntry, err error) {
	data, rerr := os.ReadFile(inst.retentionPath())
	if rerr != nil {
		if errors.Is(rerr, fs.ErrNotExist) {
			return
		}
		err = eh.Errorf("read retention ledger: %w", rerr)
		return
	}
	for i, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, " ")
		if len(fields) != 3 && !(len(fields) == 4 && fields[3] == "purged") {
			err = eb.Build().Int("line", i+1).Int("fields", len(fields)).Errorf("retention ledger line wants 3 fields, or 4 with a trailing 'purged'")
			return
		}
		var e repo.RetentionEntry
		if uerr := e.Node.Patch.UnmarshalText([]byte(fields[0])); uerr != nil {
			err = eb.Build().Int("line", i+1).Errorf("retention ledger line is malformed: %w", uerr)
			return
		}
		idx, perr := strconv.ParseUint(fields[1], 10, 64)
		if perr != nil {
			err = eb.Build().Int("line", i+1).Errorf("retention ledger line index is malformed: %w", perr)
			return
		}
		e.Node.Index = idx
		nanos, perr := strconv.ParseInt(fields[2], 10, 64)
		if perr != nil {
			err = eb.Build().Int("line", i+1).Errorf("retention ledger line unixnano is malformed: %w", perr)
			return
		}
		e.UnixNano = nanos
		e.Purged = len(fields) == 4
		entries = append(entries, e)
	}
	return
}

// Capabilities: the filestore persists everything the seam offers.
func (inst *Store) Capabilities() repo.Capabilities { return repo.AllCapabilities() }

func (inst *Store) Close() (err error) {
	err = releaseLock(inst.lockFile)
	inst.lockFile = nil
	return
}
