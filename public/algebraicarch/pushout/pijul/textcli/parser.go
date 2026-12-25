package textcli

import (
	"bufio"
	"encoding/json/v2"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pijul"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// LogEntry maps the JSON record emitted by `pijul log
// --output-format json`. It is an internal staging type for the text
// backend; the demo sees only [pijul.PatchMetadata].
type LogEntry struct {
	Hash       string    `json:"hash"`
	Authors    []string  `json:"authors"`
	Timestamp  string    `json:"timestamp"`
	Message    string    `json:"message"`
	ParsedTime time.Time `json:"-"`
}

// ParseLogJSON parses the JSON document emitted by `pijul log
// --output-format json`. ParsedTime is filled in for each entry from
// the RFC3339Nano Timestamp; entries whose Timestamp is unparseable
// keep the zero time and will sort as "oldest" under
// [ApplyCreditToCells]'s before-comparison.
func ParseLogJSON(logOut []byte) (entries []LogEntry, err error) {
	if len(logOut) == 0 {
		return
	}
	uerr := json.Unmarshal(logOut, &entries)
	if uerr != nil {
		err = eh.Errorf("parse pijul log JSON: %w", uerr)
		return
	}
	for i := range entries {
		if len(entries[i].Authors) == 0 || entries[i].Authors[0] == "" {
			entries[i].Authors = []string{"System"}
		}
		t, terr := time.Parse(time.RFC3339Nano, entries[i].Timestamp)
		if terr == nil {
			entries[i].ParsedTime = t
		}
	}
	return
}

func (e LogEntry) toPatchMetadata() (m pijul.PatchMetadata) {
	m = pijul.PatchMetadata{
		ID:        pijul.PatchID{Hex: e.Hash},
		Authors:   append([]string(nil), e.Authors...),
		Timestamp: e.ParsedTime,
		Message:   e.Message,
	}
	return
}

// ApplyCreditToCells parses the block-based output of `pijul credit`
// and attaches per-cell provenance to each [pijul.KVLine]. When a cell is
// introduced by multiple patches (a "context node" on a graph edge),
// the OLDEST patch wins by graph-age resolution — that yields stable
// authorship across rebases and channel mixing.
//
// A scanner error (e.g. a line beyond the buffer cap) is returned
// instead of silently truncating the credit data.
func ApplyCreditToCells(creditOut string, cells []pijul.KVLine, entries []LogEntry) (out []pijul.KVLine, err error) {
	shortToEntry := buildShortHashIndex(entries)

	contentToEntry := make(map[string]LogEntry)
	var currentHashes []string

	scanner := bufio.NewScanner(strings.NewReader(creditOut))
	scanner.Buffer(make([]byte, 64*1024), maxScanLineBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if content, isContent := strings.CutPrefix(line, "> "); isContent {
			content = strings.TrimSpace(content)
			oldest, found := oldestEntry(currentHashes, shortToEntry)
			if found {
				contentToEntry[content] = oldest
			}
			continue
		}
		currentHashes = splitAndTrim(line, ",")
	}
	if serr := scanner.Err(); serr != nil {
		err = eh.Errorf("scan pijul credit output: %w", serr)
		return
	}

	out = cells
	for i := range out {
		if out[i].Conflict != nil {
			continue
		}
		key := out[i].Path + " " + strconv.Quote(out[i].Value)
		entry, ok := contentToEntry[key]
		if !ok {
			continue
		}
		meta := entry.toPatchMetadata()
		out[i].Credit = &meta
	}
	return
}

func buildShortHashIndex(entries []LogEntry) (idx map[string]LogEntry) {
	idx = make(map[string]LogEntry, len(entries)*4)
	for _, e := range entries {
		full := e.Hash
		for n := 8; n <= len(full); n++ {
			idx[full[:n]] = e
		}
	}
	return
}

func oldestEntry(shortHashes []string, idx map[string]LogEntry) (oldest LogEntry, found bool) {
	for _, sh := range shortHashes {
		sh = strings.TrimSpace(sh)
		if sh == "" {
			continue
		}
		entry, ok := idx[sh]
		if !ok {
			continue
		}
		if !found || entry.ParsedTime.Before(oldest.ParsedTime) {
			oldest = entry
			found = true
		}
	}
	return
}

func splitAndTrim(s string, sep string) (out []string) {
	parts := strings.Split(s, sep)
	out = make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return
}

// maxScanLineBytes caps a single scanned line at 1 MiB.
const maxScanLineBytes = 1 << 20

// ParseRecordText parses pijul's textual working-copy format into the
// domain [pijul.KVLine] slice. Conflict blocks become cells with a
// non-nil Conflict; clean rows become cells with Value populated.
//
// A conflict block left open at EOF (`>>>>>>>` without `<<<<<<<`) is
// flushed as a conflict cell rather than dropped. A scanner error is
// returned instead of a silently truncated cell list.
func ParseRecordText(content string) (cells []pijul.KVLine, hasConflict bool, err error) {
	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 64*1024), maxScanLineBytes)

	var (
		inConflict   bool
		cd           *pijul.ConflictData
		conflictPath string
		sideCount    int
	)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		switch {
		case strings.HasPrefix(line, ">>>>>>>"):
			inConflict = true
			hasConflict = true
			cd = &pijul.ConflictData{}
			conflictPath = ""
			sideCount = 0
		case inConflict && strings.HasPrefix(line, "======="):
			// separator between sides
		case inConflict && strings.HasPrefix(line, "<<<<<<<"):
			cells = append(cells, pijul.KVLine{Path: conflictPath, Conflict: cd})
			inConflict = false
			cd = nil
			conflictPath = ""
			sideCount = 0
		case inConflict:
			path, val, ok := pijul.SplitKVLine(line)
			if !ok {
				continue
			}
			if conflictPath == "" {
				conflictPath = path
			}
			switch sideCount {
			case 0:
				cd.AliceValue = val
			case 1:
				cd.BobValue = val
			default:
				cd.OtherValues = append(cd.OtherValues, val)
			}
			sideCount++
		default:
			path, val, ok := pijul.SplitKVLine(line)
			if ok {
				cells = append(cells, pijul.KVLine{Path: path, Value: val})
			}
		}
	}
	if serr := scanner.Err(); serr != nil {
		err = eh.Errorf("scan record text: %w", serr)
		return
	}
	if inConflict && cd != nil {
		cells = append(cells, pijul.KVLine{Path: conflictPath, Conflict: cd})
	}
	return
}

// SerializeRecordText is the inverse of [ParseRecordText]: render the
// in-memory cell slice back to pijul's textual flat-KV format, with
// values strconv.Quote'd to match [pijul.SplitKVLine].
func SerializeRecordText(cells []pijul.KVLine) (raw []byte) {
	out := make([]string, 0, len(cells)+4)
	for _, c := range cells {
		if c.Conflict != nil {
			values := c.Conflict.AllValues()
			out = append(out, fmt.Sprintf(">>>>>>> %d", 1))
			for i, v := range values {
				if i > 0 {
					out = append(out, "=======")
				}
				out = append(out, c.Path+" "+strconv.Quote(v))
			}
			out = append(out, fmt.Sprintf("<<<<<<< %d", len(values)))
		} else {
			out = append(out, c.Path+" "+strconv.Quote(c.Value))
		}
	}
	raw = []byte(strings.Join(out, "\n") + "\n")
	return
}
