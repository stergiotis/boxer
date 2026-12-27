package recordtable

import (
	"slices"

	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

type footerAggDecl struct {
	arrow    int
	agg      AggE
	needFold bool
}

func footerDeclOf(col *Column) footerAggDecl {
	need := col.Agg != AggNone || col.FooterCell != nil
	if !need {
		return footerAggDecl{arrow: -1}
	}
	return footerAggDecl{arrow: col.Arrow, agg: col.Agg, needFold: true}
}

func (in *Input) hasFooter() bool {
	if in.ShowFooter {
		return len(in.Columns) > 0 || in.lead() > 0
	}
	return slices.ContainsFunc(in.Columns, func(col Column) bool { return col.FooterCell != nil })
}

// flatFooterTotals computes or returns the cached grand-total accumulators over
// the active flat (Record, Order) slice, indexed by hostCols position.
func (in *Input) flatFooterTotals(hostCols []Column) (vals []AggValue, count int64) {
	st := in.State
	total := in.sourceRows()
	if in.Record == nil || total <= 0 {
		return make([]AggValue, len(hostCols)), 0
	}
	var orderPtr *int64
	if len(in.Order) > 0 {
		orderPtr = &in.Order[0]
	}
	sample := orderSampleOf(in.Order)
	declsSame := len(st.footerDecls) == len(hostCols)
	for i := range hostCols {
		if !declsSame {
			break
		}
		declsSame = st.footerDecls[i] == footerDeclOf(&hostCols[i])
	}
	if st.footerValid && st.footerRec == in.Record &&
		st.footerOrderPtr == orderPtr && st.footerOrderLen == len(in.Order) &&
		st.footerOrderSample == sample && st.footerN == total && declsSame {
		return st.footerVals, st.footerCount
	}

	st.footerDecls = st.footerDecls[:0]
	activeCols := make([]int, 0, len(hostCols))
	for i := range hostCols {
		d := footerDeclOf(&hostCols[i])
		st.footerDecls = append(st.footerDecls, d)
		if d.needFold {
			activeCols = append(activeCols, i)
		}
	}
	st.footerVals = growZero(st.footerVals, len(hostCols))
	numRows := in.Record.NumRows()
	ncols := int(in.Record.NumCols())
	validCount := int64(0)
	for pos := range total {
		row := in.recordRow(pos)
		if row < 0 || row >= numRows {
			continue
		}
		validCount++
		for _, ci := range activeCols {
			col := &hostCols[ci]
			var v float64
			ok := false
			if col.Arrow >= 0 && col.Arrow < ncols && (col.Agg != AggCount || col.FooterCell != nil) {
				v, ok = chrows.Float64(in.Record.Column(col.Arrow), int(row))
			}
			st.footerVals[ci].addLeaf(v, ok)
		}
	}
	st.footerRec = in.Record
	st.footerOrderPtr = orderPtr
	st.footerOrderLen = len(in.Order)
	st.footerOrderSample = sample
	st.footerN = total
	st.footerCount = validCount
	st.footerValid = true
	return st.footerVals, st.footerCount
}

// renderFooters emits the non-scrolling summary footer cells (ADR-0440
// (proposed) §SD4), reusing Layout.Total on grouped grids and flatFooterTotals
// on flat grids.
func (in *Input) renderFooters(et c.EndETableFluid, hostCols []Column, lay *Layout, pad float32, avail []float32) {
	if !in.hasFooter() {
		return
	}
	ids := in.Ids
	lead := in.lead()
	chrome := Chrome{Ids: ids}

	var flatVals []AggValue
	var leafCount int64
	if lay != nil {
		if len(lay.Groups) > 0 {
			leafCount = lay.Groups[0].Leaves
		}
	} else {
		flatVals, leafCount = in.flatFooterTotals(hostCols)
	}

	labelCol := -1
	if in.FooterLabel != "" {
		for i := range in.Columns {
			if in.Columns[i].FooterCell == nil && in.Columns[i].Agg == AggNone {
				labelCol = i
				break
			}
		}
	}

	emitted := false
	for range c.IdScope(ids.PrepareStr("footer")) {
		emitFooterCell := func(pos uint32, cell Cell, strong bool) {
			emitted = true
			for range et.Footers(pos) {
				drawCell := func() {
					barW, barCol := cell.barSpec()
					chrome.InsetBar(uint64(pos)^CellFrameSalt, pad, cell.Fill, cell.Filled, barW, barCol, func() {
						var rt c.RichTextScope
						if cell.Toned {
							rt = c.Atoms().BeginRichTextColored(cell.Tone, color.Transparent, cell.Text)
						} else {
							rt = c.Atoms().BeginRichText(cell.Text)
						}
						if !cell.Proportional {
							rt = rt.Monospace()
						}
						if cell.Weak {
							rt = rt.Weak()
						} else if strong {
							rt = rt.Strong()
						}
						emit := func() {
							lb := c.LabelAtoms(rt.End().Keep()).Selectable(false)
							if !cell.Untruncated {
								lb = lb.Truncate()
							}
							lb.Send()
						}
						cell.justify(emit)
					})
				}
				if cell.Hover != "" {
					for range c.HoverText(cell.Hover).KeepIter() {
						drawCell()
					}
				} else {
					drawCell()
				}
			}
		}

		if lead > 0 && labelCol < 0 && in.FooterLabel != "" {
			cell := Cell{Text: in.FooterLabel, Align: AlignRight, Weak: true}
			if len(avail) > 0 && isCutFace(cell.Text, avail[0], false) {
				cell.Hover = FitRunes(cell.Text, hoverMaxRunes)
			}
			emitFooterCell(0, cell, false)
		}

		for i := range in.Columns {
			col := &in.Columns[i]
			pos := uint32(lead + i)
			hostIdx := in.hostColumn(i)

			var v AggValue
			if lay != nil {
				v, _ = lay.Total(hostIdx)
			} else if hostIdx >= 0 && hostIdx < len(flatVals) {
				v = flatVals[hostIdx]
			}

			var cell Cell
			hasCell := false
			strong := true
			switch {
			case col.FooterCell != nil:
				cell = col.FooterCell(v, leafCount)
				hasCell = true
			case col.Agg != AggNone:
				cell = Cell{Text: FormatAgg(col.Agg, v)}
				hasCell = true
			case i == labelCol:
				cell = Cell{Text: in.FooterLabel}
				hasCell = true
			}
			if !hasCell {
				continue
			}
			if col.Proportional {
				cell.Proportional = true
			}
			if int(pos) < len(avail) {
				cell.colWidth = avail[pos] + 2*pad
			}
			cell.Align = cell.resolvedAlign(in.State.align[i])
			cell.Untruncated = in.State.fits[i]
			if cell.Untruncated {
				cell.Text = FitRunes(cell.Text, FitMaxRunes)
			}
			if !cell.Untruncated && int(pos) < len(avail) {
				if cell.Hover == "" && isCutFace(cell.Text, avail[pos], cell.Proportional) {
					cell.Hover = FitRunes(cell.Text, hoverMaxRunes)
				}
				cell.Text = elideFace(cell.Text, avail[pos], cell.Elide, cell.Proportional)
			}
			emitFooterCell(pos, cell, strong)
		}

		// Keep the footer block map non-empty whenever ShowFooter is set, even
		// when every column's aggregate text is empty, so EndETable reserves
		// the footer strip height consistently.
		if !emitted {
			for range et.Footers(0) {
				c.AddSpace(0)
			}
		}
	}
}
