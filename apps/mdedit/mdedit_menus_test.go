package mdedit

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdline"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
)

// land is what the source pane's field makes of an edit.
func (e sourceEdit) land(src string) string {
	return src[:mdline.CharToByte(src, e.lo)] + e.text + src[mdline.CharToByte(src, e.hi):]
}

func TestInsertBlock_LandsBelowTheBlockTheCaretIsIn(t *testing.T) {
	divider := mdline.BlockType{Name: "Divider", Text: "---", Caret: 3}
	for _, tc := range []struct {
		name, src string
		at        int
		want      string
	}{
		{"not into the middle of a paragraph", "one\ntwo\n\nthree", 1, "one\ntwo\n\n---\n\nthree"},
		{"not into a fence", "```\na\n\nb\n```\n", 5, "```\na\n\nb\n```\n\n---\n"},
		{"not into the frontmatter", "---\ntitle: x\n---\n\nbody", 6, "---\ntitle: x\n---\n\n---\n\nbody"},
		{"after text that is wider than its characters", "äöü\n\nß", 3, "äöü\n\n---\n\nß"},
		{"into an empty document", "", 0, "---"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := markdown.Parse([]byte(tc.src))
			e := blockEdit(tc.src, blockStop(doc, tc.at), divider)
			got := e.land(tc.src)
			assert.Equal(t, tc.want, got)
			at := mdline.CharToByte(got, e.caret)
			assert.Equal(t, "---", got[at-3:at], "the caret is where the type puts it")
		})
	}
}

func TestSourceEdit_IsDroppedWhenTheTextMoved(t *testing.T) {
	e := sourceEdit{src: "a", text: "x", placed: true}
	e.applyTo(c.TextEditFluid{}, "b")
	assert.Empty(t, e.text)
}

func TestInBlocks_BringsTheChangeIntoTheBuffer(t *testing.T) {
	inst := newApp()
	inst.src, inst.viewMode = "one", viewBlocks
	inst.insertBlock(mdline.BlockType{Name: "Divider", Text: "---", Caret: 3})
	assert.Equal(t, "one\n\n---", inst.src)
	assert.True(t, inst.rebindSrc, "the source pane drops its copy")
	inst.inBlocks(func() { inst.blocks.Undo() })
	assert.Equal(t, "one", inst.src)
}

func TestWhyNoFormat_SaysWhatToDo(t *testing.T) {
	inst := newApp()
	assert.Empty(t, inst.whyNoFormat())
	inst.viewMode = viewRead
	assert.Equal(t, whyReading, inst.whyNoFormat())
	inst.viewMode = viewBlocks
	assert.Equal(t, whyNoText, inst.whyNoFormat())
}
