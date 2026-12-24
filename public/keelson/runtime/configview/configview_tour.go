// Demo-registry enrollment for the config inspector (ADR-0057, keelson-app
// A8): one Demo draws the window over made-up variables, with one whose value
// comes from a file selected, so the picture is the same on every machine.

package configview

import (
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
)

func init() {
	registry.Register(registry.Demo{
		Name:     "configview",
		Category: "Runtime",
		Title:    icons.PhGear + " Config inspector — where a secret comes from",
		Stage:    [2]float32{900, 640},
		Flags:    registry.DemoFlagNeedsLargeArea,
		Kind:     registry.DemoKindUX,
		Description: "The config inspector over made-up variables: the ones that something sets, by section, one of them with a value " +
			"that is not valid, and the page of a secret that a file supplies.",
		Init:           tourInit,
		RenderStateful: tourRenderStateful,
		SourceFunc:     (*App).render,
	})
}

func tourVars() (rows []varRow) {
	const pkg = "github.com/example/"
	add := func(s env.Spec, raw, value string, src env.ValueSourceE) {
		s.Origin.Package = pkg + string(s.Category)
		r := varRow{spec: s, raw: raw, set: raw != "", value: value, source: src}
		if err := env.CheckValue(s, raw); err != nil {
			r.invalid = err.Error()
		}
		if s.Sensitive {
			r.file = s.Name + env.SecretFileSuffix
		}
		rows = append(rows, r)
	}
	add(env.Spec{Name: "EXAMPLE_DB_URL", Category: env.CategoryDatabase, Type: env.TypeString, Default: "http://localhost:8123/",
		Description: "address of the database server"}, "http://reader:secret@db-1:8123/", "http://reader:secret@db-1:8123/", env.ValueSourceEnv)
	add(env.Spec{Name: "EXAMPLE_DB_PASSWORD", Category: env.CategoryDatabase, Type: env.TypeString, Sensitive: true,
		Description: "password of the database user; sent with every query"}, "", "correct horse", env.ValueSourceFile)
	add(env.Spec{Name: "EXAMPLE_DB_PASSWORD_FILE", Category: env.CategoryDatabase, Type: env.TypePath,
		Description: "path of the file the password is read from"}, "/run/secrets/db", "/run/secrets/db", env.ValueSourceEnv)
	add(env.Spec{Name: "EXAMPLE_LOG_LEVEL", Category: env.CategoryObservability, Type: env.TypeCategorialString, Default: "info",
		Allowed: []string{"debug", "info", "warn", "error"}, CliFlagName: "logLevel", Description: "least severe level that is logged"},
		"", "warn", env.ValueSourceFlag)
	add(env.Spec{Name: "EXAMPLE_PLAY_ROWS", Category: "boxer-play", Type: env.TypeInt64, Default: "1000",
		Description: "rows a query result shows"}, "many", "1000", env.ValueSourceDefault)
	add(env.Spec{Name: "EXAMPLE_PLAY_AUTORUN", Category: "boxer-play", Type: env.TypeBool, Default: "false",
		Description: "run the statement when the window opens"}, "", "false", env.ValueSourceDefault)
	sortVars(rows)
	return
}

func tourInit(ids *c.WidgetIdStack) (state any) {
	inst := newInstance(manifest)
	inst.ids = ids
	inst.vars, inst.varsAt, inst.fixed = tourVars(), time.Unix(1, 0), true
	publishProblems(inst.problems, inst.vars, nil)
	inst.selected = "EXAMPLE_DB_PASSWORD"
	return inst
}

func tourRenderStateful(ids *c.WidgetIdStack, state any) {
	inst, ok := state.(*App)
	if !ok || inst == nil {
		return
	}
	inst.ids = ids
	inst.render()
}
