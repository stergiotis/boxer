package markdown

import (
	"fmt"
	"strings"

	"github.com/stergiotis/boxer/public/containers"
	"github.com/stergiotis/boxer/public/semistructured/markdown/obsidian"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// ParseFrontmatter returns what [Parse] would put in [Doc.Frontmatter] for
// src, without parsing or lowering the markdown: for a caller that reads a
// document's metadata and never renders it. fm is nil when src has no
// frontmatter or an empty one. A malformed block is an error here, where
// [Parse] records no frontmatter and carries on.
func ParseFrontmatter(src []byte) (fm *containers.BinarySearchGrowingKV[string, any], err error) {
	m, _, err := obsidian.ParseFrontmatter(src)
	if err != nil {
		return
	}
	fm = containers.NewBinarySearchGrowingKVFromAnyMap(m)
	return
}

// RenderFrontmatter emits the parsed YAML frontmatter as a labeled
// list in the current Ui scope: a Separator, a "Frontmatter (parsed):"
// header label, then one strong-key + value-text label per top-level
// entry in [containers.BinarySearchGrowingKV.IteratePairs] order
// (sorted, deterministic across frames).
//
// Nested values are stringified with [stringifyFrontmatterValue] —
// slices as "[a, b, c]", nested KVs as "{k: v, ...}", scalars via
// fmt.Sprintf("%v", …). No-op when the doc has no frontmatter (whether
// because [obsidian.FeatureFrontmatter] was disabled or the source had
// none) so it is safe to call unconditionally. [Input.Frontmatter] appends
// the same list after a [Render]'s body; this entry is for a host that
// places it elsewhere. It emits no widget ids.
//
// Callers who want a richer layout (table, side panel, pill chips,
// per-key custom widgets) should iterate
// [Doc.Frontmatter].IteratePairs directly instead of using this
// helper.
func RenderFrontmatter(doc *Doc) {
	if doc != nil {
		doc.renderFrontmatter()
	}
}

func (inst *Doc) renderFrontmatter() {
	fm := inst.frontmatter
	if fm == nil || fm.IsEmpty() {
		return
	}
	c.Separator().Send()
	c.Label("Frontmatter (parsed):").Send()
	for k, v := range fm.IteratePairs() {
		atoms := c.Atoms()
		for rt := range atoms.StyledText(k + ": ") {
			rt.Strong()
		}
		atoms = atoms.Text(stringifyFrontmatterValue(v))
		c.LabelAtoms(atoms.Keep()).Send()
	}
}

// stringifyFrontmatterValue is the default value formatter used by
// [RenderFrontmatter]. Recognised shapes:
//
//   - string                                        — passed through.
//   - []any                                         — "[v1, v2, ...]" with each element recursed.
//   - *BinarySearchGrowingKV[string, any] (nested)  — "{k: v, ...}".
//   - nil                                           — "(nil)".
//   - any other (numeric, bool, time.Time, …)        — fmt.Sprintf("%v", …).
//
// Decoded YAML produced by obsidian's frontmatter parser + the recursive converter in
// [containers.NewBinarySearchGrowingKVFromAnyMap] is fully covered by
// these cases.
func stringifyFrontmatterValue(v any) (s string) {
	switch t := v.(type) {
	case string:
		s = t
	case []any:
		parts := make([]string, len(t))
		for i, item := range t {
			parts[i] = stringifyFrontmatterValue(item)
		}
		s = "[" + strings.Join(parts, ", ") + "]"
	case *containers.BinarySearchGrowingKV[string, any]:
		var parts []string
		for k, val := range t.IteratePairs() {
			parts = append(parts, k+": "+stringifyFrontmatterValue(val))
		}
		s = "{" + strings.Join(parts, ", ") + "}"
	case nil:
		s = "(nil)"
	default:
		s = fmt.Sprintf("%v", v)
	}
	return
}
