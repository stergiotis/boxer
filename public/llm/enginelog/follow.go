package enginelog

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"iter"
	"os"

	"github.com/zeebo/xxh3"

	"github.com/stergiotis/boxer/public/functional/option"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// headBytes bounds how much of a file's first line its identity covers.
const headBytes = 4096

// DefaultMaxLineBytes bounds one line. A `start` line and an expert log
// line of a large model run to a few hundred KiB; a line past the bound is
// skipped and counted.
const DefaultMaxLineBytes = 64 << 20

// maxRetainedScratch caps how much backing memory Follower keeps between lines
// after reading an unusually large line.
const maxRetainedScratch = 256 << 10

// FileId identifies a log file by its beginning: a hash of its first line
// (up to the first newline), or of the first 4096 bytes when the first line
// exceeds 4096 bytes. A file shorter than 4096 bytes without a newline has no
// identity yet.
type FileId uint64

// String is the identity as sixteen hex digits, the form it is stored in.
func (inst FileId) String() string {
	const digits = "0123456789abcdef"
	var b [16]byte
	for i := range b {
		b[i] = digits[(uint64(inst)>>(60-4*i))&0xf]
	}
	return string(b[:])
}

// ResumeFunc says where a file was read to before this process followed
// it: the offset of the last line known for the file, absent for a file
// never read. The Follower continues after that line.
type ResumeFunc func(ctx context.Context, file FileId) (last option.Option[int64], err error)

// FollowStats counts what a Follower met. Resets counts the times the path
// was found to hold another file, or the file to be shorter than what was
// read of it. Missing says the last read found no file.
type FollowStats struct {
	Lines    int64
	Overlong int64
	Resets   int64
	Missing  bool
}

// Line is one complete line of a followed file, without its newline, with
// the file's identity and the byte the line starts at. Bytes is valid
// until the iteration goes on.
type Line struct {
	Bytes  []byte
	File   FileId
	Offset int64
}

// Follower reads the complete lines appended to one file since the last
// read. The file is opened for each read and closed after it, so a file
// that does not exist yet is not an error, and a file replaced at the path
// is taken up as the file it is. A last line without its newline is left
// for the next read. A Follower is not safe for concurrent use.
type Follower struct {
	path    string
	maxLine int
	resume  ResumeFunc
	known   bool
	file    FileId
	offset  int64
	stats   FollowStats
	scratch []byte
	reader  *bufio.Reader
	headBuf [headBytes]byte
}

// NewFollower follows path. resume is asked once for each file the path
// turns out to hold; nil reads every file from its start. maxLine of zero
// or less is DefaultMaxLineBytes.
func NewFollower(path string, resume ResumeFunc, maxLine int) (inst *Follower) {
	if maxLine <= 0 {
		maxLine = DefaultMaxLineBytes
	}
	return &Follower{path: path, maxLine: maxLine, resume: resume}
}

func (inst *Follower) Path() string       { return inst.path }
func (inst *Follower) Stats() FollowStats { return inst.stats }

// Forget drops what the Follower knows of the file at its path, so the
// next read asks resume again. A caller whose lines did not reach where
// they were going calls it to read them again.
func (inst *Follower) Forget() { inst.known = false }

// All yields the complete lines past what was read, advancing past each
// line as it is yielded; a caller that stops early continues after the
// last line it took. A missing file, or one without a complete first
// line, yields nothing. Any failure is yielded once as an error and ends
// the iteration.
func (inst *Follower) All(ctx context.Context) iter.Seq2[Line, error] {
	return func(yield func(Line, error) bool) {
		if err := ctx.Err(); err != nil {
			yield(Line{}, err)
			return
		}
		f, err := os.Open(inst.path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				inst.stats.Missing = true
				return
			}
			yield(Line{}, eb.Build().Str("path", inst.path).Errorf("open the followed file: %w", err))
			return
		}
		defer func() { _ = f.Close() }()
		inst.stats.Missing = false

		id, has, err := fileIdOf(f, inst.headBuf[:])
		if err != nil {
			yield(Line{}, eb.Build().Str("path", inst.path).Errorf("read the head of the followed file: %w", err))
			return
		}
		if !has {
			return
		}
		fi, err := f.Stat()
		if err != nil {
			yield(Line{}, eb.Build().Str("path", inst.path).Errorf("stat the followed file: %w", err))
			return
		}
		if inst.reader == nil {
			inst.reader = bufio.NewReaderSize(f, 64<<10)
		} else {
			inst.reader.Reset(f)
		}
		r := inst.reader
		switch {
		case !inst.known || id != inst.file:
			if inst.known {
				inst.stats.Resets++
			}
			var last option.Option[int64]
			if inst.resume != nil {
				if last, err = inst.resume(ctx, id); err != nil {
					yield(Line{}, eb.Build().Str("path", inst.path).Str("file", id.String()).Errorf("find where the followed file was read to: %w", err))
					return
				}
			}
			offset := int64(0)
			if last.Has && last.Val >= 0 && last.Val < fi.Size() {
				// Continue after the line at the offset: skip it.
				if _, err = f.Seek(last.Val, io.SeekStart); err != nil {
					yield(Line{}, eb.Build().Str("path", inst.path).Int64("offset", last.Val).Errorf("seek the followed file: %w", err))
					return
				}
				r.Reset(f)
				_, size, _, complete, rErr := inst.readLine(r)
				if rErr != nil {
					yield(Line{}, eb.Build().Str("path", inst.path).Int64("offset", last.Val).Errorf("read the followed file: %w", rErr))
					return
				}
				if !complete {
					return
				}
				offset = last.Val + size
			} else if last.Has {
				// Known further than the file reaches: not the file that
				// was read, whatever its first line says.
				inst.stats.Resets++
			}
			inst.known, inst.file, inst.offset = true, id, offset
		case fi.Size() < inst.offset:
			inst.stats.Resets++
			inst.offset = 0
			fallthrough
		default:
			if _, err = f.Seek(inst.offset, io.SeekStart); err != nil {
				yield(Line{}, eb.Build().Str("path", inst.path).Int64("offset", inst.offset).Errorf("seek the followed file: %w", err))
				return
			}
			r.Reset(f)
		}

		for {
			if err = ctx.Err(); err != nil {
				yield(Line{}, err)
				return
			}
			line, size, overlong, complete, rErr := inst.readLine(r)
			if rErr != nil {
				yield(Line{}, eb.Build().Str("path", inst.path).Int64("offset", inst.offset).Errorf("read the followed file: %w", rErr))
				return
			}
			if !complete {
				return
			}
			offset := inst.offset
			inst.offset += size
			if overlong {
				inst.stats.Overlong++
				continue
			}
			line = bytes.TrimSuffix(line, []byte{'\r'})
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			inst.stats.Lines++
			if !yield(Line{Bytes: line, File: id, Offset: offset}, nil) {
				return
			}
		}
	}
}

// readLine reads up to and including the next newline. size counts every
// byte taken, the newline included; complete is false at the end of the
// file without a newline, and nothing is taken then. A line past maxLine is
// scanned to its end but not kept.
func (inst *Follower) readLine(r *bufio.Reader) (line []byte, size int64, overlong bool, complete bool, err error) {
	if cap(inst.scratch) > maxRetainedScratch {
		inst.scratch = nil
	} else {
		inst.scratch = inst.scratch[:0]
	}
	for {
		chunk, rErr := r.ReadSlice('\n')
		size += int64(len(chunk))
		if !overlong {
			if len(inst.scratch)+len(chunk) > inst.maxLine+1 {
				overlong = true
				inst.scratch = inst.scratch[:0]
			} else {
				inst.scratch = append(inst.scratch, chunk...)
			}
		}
		switch {
		case rErr == nil:
			complete = true
			if !overlong {
				line = inst.scratch[:len(inst.scratch)-1]
			}
			return
		case errors.Is(rErr, bufio.ErrBufferFull):
			continue
		case errors.Is(rErr, io.EOF):
			return nil, 0, false, false, nil
		default:
			return nil, 0, false, false, rErr
		}
	}
}

// fileIdOf reads the file's identity into buf (which must have len == headBytes).
// has is false while the file holds neither a complete first line nor headBytes
// of one.
func fileIdOf(f *os.File, buf []byte) (id FileId, has bool, err error) {
	n, err := f.ReadAt(buf, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, false, err
	}
	head := buf[:n]
	if i := bytes.IndexByte(head, '\n'); i >= 0 {
		head = head[:i+1]
	} else if n < len(buf) {
		return 0, false, nil
	}
	return FileId(xxh3.Hash(head)), true, nil
}
