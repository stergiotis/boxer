package eh

import (
	"bytes"
	"encoding/json" //boxer:lint disable=CS009 reason="type-switches on encoding/json.Number passed from zerolog.ConsoleWriter"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/rs/zerolog"
)

// ErrorMarshalFuncHuman is a drop-in replacement for zerolog.ErrorMarshalFunc
// that produces the human-readable plain-text format (no ANSI) in the "error" field.
func ErrorMarshalFuncHuman(err error) any {
	return FormatErrorPlainS(err)
}

// ConsoleFormatErrorExtra returns a FormatExtra function for zerolog.ConsoleWriter
// that appends the formatted error below the log line. It reads the "error" field
// from the event map (string or MarshalError structured map) and renders it,
// honoring useColor for ANSI styling.
func ConsoleFormatErrorExtra(useColor bool) func(map[string]any, *bytes.Buffer) error {
	return func(evt map[string]any, buf *bytes.Buffer) error {
		errField, ok := evt[zerolog.ErrorFieldName]
		if !ok {
			return nil
		}

		var formatted string
		switch v := errField.(type) {
		case string:
			if v == "" {
				return nil
			}
			if strings.Contains(v, "cause:") || strings.Contains(v, "Error:") {
				formatted = v
			} else {
				if useColor {
					formatted = fmt.Sprintf("%s%sError:%s %s", ansiBold, ansiRed, ansiReset, v)
				} else {
					formatted = "Error: " + v
				}
			}
		case map[string]any:
			var ok bool
			if formatted, ok = formatMarshaledError(v, useColor); !ok {
				return nil
			}
		default:
			return nil
		}

		if !useColor {
			formatted = stripAnsi(formatted)
		}

		buf.WriteByte('\n')
		lines := strings.Split(strings.TrimRight(formatted, "\n"), "\n")
		for i, line := range lines {
			if i > 0 {
				buf.WriteByte('\n')
			}
			buf.WriteString("  ")
			buf.WriteString(line)
		}
		return nil
	}
}

func parseFactID(raw any) (id int, ok bool) {
	switch v := raw.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case uint64:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return 0, false
		}
		return int(n), true
	case string:
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

// formatMarshaledError renders the event-map form of MarshalError's
// output — {streams:[{<name>:[fact…]}], stackDropped?: true} — preserving
// parentId tree structure, frame locations, structured data diagnostics, and
// stackDropped markers. ok is false for any other shape.
func formatMarshaledError(m map[string]any, useColor bool) (s string, ok bool) {
	streams, isArr := m["streams"].([]any)
	if !isArr {
		return
	}
	type entry struct {
		id          int
		parentId    int
		hasParent   bool
		msg         string
		frame       string
		dataDiag    string
		childrenIds []int
	}
	byId := map[int]*entry{}
	for _, sRaw := range streams {
		st, isMap := sRaw.(map[string]any)
		if !isMap {
			continue
		}
		for _, factsRaw := range st {
			facts, isFacts := factsRaw.([]any)
			if !isFacts {
				continue
			}
			var lastFrame string
			for _, fRaw := range facts {
				f, isFact := fRaw.(map[string]any)
				if !isFact {
					continue
				}
				if msg, hasMsg := f["msg"].(string); hasMsg {
					id, idOk := parseFactID(f["id"])
					if !idOk {
						continue
					}
					pid, hasParent := parseFactID(f["parentId"])
					e := byId[id]
					if e == nil {
						e = &entry{id: id}
						byId[id] = e
					}
					if e.msg == "" {
						e.msg = msg
						e.frame = lastFrame
						if hasParent && pid != id {
							e.parentId = pid
							e.hasParent = true
						}
					}
					continue
				}
				if diag, hasDiag := f["dataDiag"].(string); hasDiag {
					if id, idOk := parseFactID(f["id"]); idOk {
						e := byId[id]
						if e == nil {
							e = &entry{id: id}
							byId[id] = e
						}
						if e.dataDiag == "" {
							e.dataDiag = diag
						}
					}
					continue
				}
				if fn, hasFn := f["func"].(string); hasFn {
					lastFrame = fmt.Sprintf("%s (%s:%v)", fn, filepath.Base(fmt.Sprint(f["source"])), f["line"])
				}
			}
		}
	}
	if len(byId) == 0 {
		return
	}

	// Build parent -> children links and find roots (sorted by id).
	ids := make([]int, 0, len(byId))
	for id := range byId {
		ids = append(ids, id)
	}
	sort.Ints(ids)

	var roots []*entry
	for _, id := range ids {
		e := byId[id]
		if e.hasParent {
			if p, exists := byId[e.parentId]; exists {
				p.childrenIds = append(p.childrenIds, id)
				continue
			}
		}
		roots = append(roots, e)
	}

	styled := func(color, text string) string {
		if !useColor {
			return text
		}
		return color + text + ansiReset
	}

	var b strings.Builder
	writeMeta := func(prefix string, e *entry) {
		if e.frame != "" {
			b.WriteString("\n" + prefix + styled(ansiDim, "at ") + e.frame)
		}
		if e.dataDiag != "" {
			b.WriteString("\n" + prefix + styled(ansiCyan, "data:") + " " + e.dataDiag)
		}
	}

	var renderLinear func(root *entry)
	var isLinear func(e *entry) bool
	isLinear = func(e *entry) bool {
		if len(e.childrenIds) == 0 {
			return true
		}
		if len(e.childrenIds) != 1 {
			return false
		}
		return isLinear(byId[e.childrenIds[0]])
	}

	renderLinear = func(root *entry) {
		var chain []*entry
		cur := root
		for cur != nil {
			chain = append(chain, cur)
			if len(cur.childrenIds) == 1 {
				cur = byId[cur.childrenIds[0]]
			} else {
				cur = nil
			}
		}
		for i, e := range chain {
			msg := e.msg
			if i+1 < len(chain) {
				msg = strings.TrimSuffix(msg, ": "+chain[i+1].msg)
			}
			switch {
			case i == 0:
				b.WriteString(styled(ansiBold+ansiRed, "Error:") + " " + msg)
				if len(chain) > 1 {
					writeMeta("│   ", e)
				} else {
					writeMeta("    ", e)
				}
			case i == len(chain)-1:
				b.WriteString("\n└── " + styled(ansiYellow, "cause:") + " " + msg)
				writeMeta("    ", e)
			default:
				b.WriteString("\n├── " + styled(ansiYellow, "cause:") + " " + msg)
				writeMeta("│   ", e)
			}
		}
	}

	var renderChildren func(parent *entry, rail string)
	renderChildren = func(parent *entry, rail string) {
		for i, cid := range parent.childrenIds {
			child := byId[cid]
			isLast := i == len(parent.childrenIds)-1
			connector := "├─"
			childRail := rail + "│ "
			if isLast {
				connector = "└─"
				childRail = rail + "  "
			}
			msg := child.msg
			if len(child.childrenIds) == 1 {
				msg = strings.TrimSuffix(msg, ": "+byId[child.childrenIds[0]].msg)
			}
			if len(parent.childrenIds) > 1 {
				b.WriteString(fmt.Sprintf("\n%s%s[%d] %s", rail, connector, i+1, msg))
			} else {
				b.WriteString(fmt.Sprintf("\n%s%s %s %s", rail, connector, styled(ansiYellow, "cause:"), msg))
			}
			writeMeta(childRail+"  ", child)
			if len(child.childrenIds) > 0 {
				renderChildren(child, childRail)
			}
		}
	}

	for ri, root := range roots {
		if ri > 0 {
			b.WriteByte('\n')
		}
		if isLinear(root) {
			renderLinear(root)
		} else {
			msg := root.msg
			b.WriteString(styled(ansiBold+ansiRed, "Error:") + " " + msg)
			writeMeta("│   ", root)
			renderChildren(root, "")
		}
	}

	if dropped, _ := m[StackDroppedFieldName].(bool); dropped {
		b.WriteString("\n" + styled(ansiDim, "(stack dropped: inconsistent frames)"))
	}
	return b.String(), true
}
