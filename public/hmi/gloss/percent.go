package gloss

import (
	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// MediaTypePercent shows a share of a whole as a percentage.
const MediaTypePercent = "gloss/percent"

// The stored units of a percentage, as written after `unit=`. The unit is
// required: 0.5 is a half in one column and half a percent in the next, and
// nothing in the value tells which.
const (
	// UnitShare is a part of one: 0.25 is a quarter.
	UnitShare = "share"
	// UnitPercent is a part of a hundred: 25 is a quarter.
	UnitPercent = "percent"
)

type percentGloss struct{}

var _ GlossI = percentGloss{}

func (percentGloss) MediaType() string { return MediaTypePercent }
func (percentGloss) Doc() string {
	return "a share of a whole as a percentage: 12.5%, and 0.032% or 99.95% near the ends"
}
func (percentGloss) Params() []ParamSpec {
	return []ParamSpec{{Name: ParamUnit, Doc: "what is stored: share, where 1 is all, or percent, where 100 is", Values: []string{UnitShare, UnitPercent}}}
}
func (percentGloss) Affinities() []string { return nil }
func (inst percentGloss) Bind(params map[string]string) (InstanceI, error) {
	unit, ok := params[ParamUnit]
	if !ok {
		return nil, eb.Build().Str("mediaType", MediaTypePercent).Errorf(MediaTypePercent + " requires " + ParamUnit + "=" + UnitShare + "|" + UnitPercent + " (is 1 all of it, or 100?)")
	}
	write := humanfmt.Percent
	if unit == UnitShare {
		write = humanfmt.Share
	}
	return &percentInstance{params: params, write: write}, nil
}

type percentInstance struct {
	params map[string]string
	write  func(float64) string
}

var _ InstanceI = (*percentInstance)(nil)

func (inst *percentInstance) Gloss() GlossI             { return percentGloss{} }
func (inst *percentInstance) Params() map[string]string { return inst.params }
func (inst *percentInstance) Accepts(kind ValueKindE) (bool, string) {
	return acceptsKind(MediaTypePercent, numericOnly, kind)
}
func (inst *percentInstance) Inline(cell CellI) Inline {
	v, ok := cell.Float64()
	if !ok {
		return Inline{Text: cell.Text()}
	}
	return Inline{Text: inst.write(v)}
}
