package definition

import (
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/thestack/fffi2/compiletime/rustclient"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
	"github.com/valyala/fasttemplate"
	"golang.org/x/exp/maps"
)

type templatedRustClientCode struct {
	str    string
	tmpl   *fasttemplate.Template
	caller string
}

func (inst *templatedRustClientCode) UseDefaultCode() bool {
	return false
}

var _ ir.VerbatimCodeI = (*templatedRustClientCode)(nil)

func (inst *templatedRustClientCode) GetVerbatimCode() string {
	if inst.tmpl == nil {
		return inst.str
	}
	return inst.caller + inst.tmpl.ExecuteFuncString(func(w io.Writer, tag string) (int, error) {
		v, h := rustClientTemplateValues[tag]
		if !h {
			log.Panic().Str("tag", tag).
				Str("caller", inst.caller).
				Str("in", inst.str).
				Strs("available", maps.Keys(rustClientTemplateValues)).
				Msg("unable to find tag in template values")
		}
		return fmt.Fprint(w, v)
	})
}
func toMap(in any) (out map[string]any) {
	v := reflect.ValueOf(in)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}

	if v.Kind() != reflect.Struct {
		log.Panic().Type("in", in).Msg("unable to convert anything else than structs")
	}

	typ := v.Type()
	out = make(map[string]any, v.NumField())
	for i := 0; i < v.NumField(); i++ {
		fi := typ.Field(i)
		out[fi.Name] = v.Field(i).Interface()
	}
	return out
}

var rustClientTemplateValues = func() map[string]any {
	m := toMap(rustclient.DefaultCodeGenExprs)
	m["EguiContext"] = "c"
	m["EguiUiOptionalOuter"] = "u"
	m["EguiUiOptionalInner"] = "u2"
	m["AtomsRegister0Reference"] = "self.r0_atoms"
	m["AtomsRegister0Transfer"] = "std::mem::take(&mut self.r0_atoms)\n"
	m["WidgetTextRegister0Reference"] = "self.r1_widget_text"
	m["WidgetTextRegister0Transfer"] = "std::mem::take(&mut self.r1_widget_text)\n"
	m["Color32Register0Transfer"] = "self.r11_color32\n"
	m["CodeViewJobRegister0Reference"] = "self.r12_code_view_job"
	m["CodeViewJobRegister0Transfer"] = "std::mem::take(&mut self.r12_code_view_job)\n"
	m["StyledSectionsRegister0Reference"] = "self.r24_styled_sections"
	m["StyledSectionsRegister0Transfer"] = "std::mem::take(&mut self.r24_styled_sections)\n"
	return m
}()

func rustClientCode(s string) *templatedRustClientCode {
	c := ir.NewStackCapture(2, 1)
	var caller string
	if len(c.Files) > 0 {
		// Emit only the file basename, not the absolute build-machine path:
		// the build runs without -trimpath, so c.Files[0] is an absolute
		// path that would leak the builder's home directory into committed
		// generated code. c.Funcs[0] already carries the full package import
		// path, so basename + line locates the source unambiguously.
		caller = fmt.Sprintf("// generating location: %s:%d %s(...)\n", filepath.Base(c.Files[0]), c.Lines[0], c.Funcs[0])
	}
	if strings.Contains(s, "{{") {
		t, err := fasttemplate.NewTemplate(s, "{{", "}}")
		if err != nil {
			log.Panic().Err(err).Str("template", s).Msg("invalid template")
		}
		return &templatedRustClientCode{
			str:    s,
			tmpl:   t,
			caller: caller,
		}
	}
	return &templatedRustClientCode{
		str:    s,
		tmpl:   nil,
		caller: caller,
	}
}
