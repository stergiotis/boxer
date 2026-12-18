package gen

import (
	"fmt"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
)

// ViewSpec declares a generated flat SQL current-state view (and optional
// ReplacingMergeTree materialized projection table + MATERIALIZED VIEW) for
// one non-bag component kind of the store.
type ViewSpec struct {
	// Kind is the component's Go type name (e.g. "Metric"). Must name a
	// non-bag component in ComponentPaths.
	Kind string
	// ViewName is the unqualified view name (defaults to
	// "<lowerKind>_current"). Qualified with Input.Database when set.
	ViewName string
	// DedupBy overrides the deduplication column expression used in
	// `LIMIT 1 BY <DedupBy>` (defaults to the Key physical column).
	DedupBy string
	// MaterializedTable, when non-empty, additionally emits a flat
	// ReplacingMergeTree(<orderCol>) table and a MATERIALIZED VIEW populated
	// on insert from the store's table filtered by the component's Filter.
	MaterializedTable string
	// MaterializedViewName overrides the MATERIALIZED VIEW name (defaults
	// to "<MaterializedTable>_mv").
	MaterializedViewName string
}

type resolvedView struct {
	kind        string
	viewName    string
	viewSQL     string
	matTable    string
	matTableSQL string
	matViewName string
	matViewSQL  string
}

func (inst Input) qualifyName(name string) string {
	if inst.Database == "" || strings.Contains(name, ".") {
		return name
	}
	return inst.Database + "." + name
}

func (inst Input) resolveViews(comps []storeComponent, model plainModel) (views []resolvedView, err error) {
	if len(inst.Views) == 0 {
		return nil, nil
	}
	byKind := make(map[string]storeComponent, len(comps))
	for _, c := range comps {
		byKind[c.Kind] = c
	}
	tableRef := inst.qualifiedTableName()
	keyCol := `"` + model.key.physical + `"`
	orderCol := `"` + model.order.physical + `"`
	var naturalKeyCol string
	for _, pt := range model.passthrough {
		if pt.name == "naturalKey" {
			naturalKeyCol = `"` + pt.physical + `"`
			break
		}
	}

	for _, vs := range inst.Views {
		sc, ok := byKind[vs.Kind]
		if !ok {
			err = eb.Build().Str("kind", vs.Kind).Errorf("Views: unknown component kind")
			return
		}
		if sc.bag {
			err = eb.Build().Str("kind", vs.Kind).Errorf("Views: tuple/bag component cannot be projected to a flat current-state view")
			return
		}
		if len(sc.fields) == 0 {
			err = eb.Build().Str("kind", vs.Kind).Errorf("Views: component has no structured field projections")
			return
		}
		vname := vs.ViewName
		if vname == "" {
			vname = strings.ToLower(vs.Kind) + "_current"
		}
		vnameQual := inst.qualifyName(vname)
		dedup := vs.DedupBy
		if dedup == "" {
			if naturalKeyCol != "" {
				dedup = naturalKeyCol
			} else {
				dedup = keyCol
			}
		}

		// Build flat column projection list: envelope key/order (+ naturalKey
		// when present) followed by each structured component field aliased in
		// snake_case.
		selectCols := make([]string, 0, len(sc.fields)+3)
		matCols := make([]string, 0, len(sc.fields)+3)
		selectCols = append(selectCols, keyCol+" AS id")
		matCols = append(matCols, "id "+plainClickHouseType(model.key.goType))
		if naturalKeyCol != "" {
			selectCols = append(selectCols, naturalKeyCol+" AS natural_key")
			matCols = append(matCols, "natural_key String")
		}
		selectCols = append(selectCols, orderCol+" AS ts")
		matCols = append(matCols, "ts "+plainClickHouseType(model.order.goType))

		for _, f := range sc.fields {
			colAlias := string(naming.ConvertNameStyle(naming.MustBeValidStylableName(f.GoField), naming.LowerSnakeCase))
			selectCols = append(selectCols, f.Expr+" AS "+colAlias)
			sqlType := f.SQLType
			if sqlType == "" {
				sqlType = "String"
			}
			if f.Nullable && !strings.HasPrefix(sqlType, "Nullable(") && !strings.HasPrefix(sqlType, "Array(") {
				sqlType = "Nullable(" + sqlType + ")"
			}
			matCols = append(matCols, colAlias+" "+sqlType)
		}

		rv := resolvedView{
			kind:     vs.Kind,
			viewName: vnameQual,
		}
		orderExpr := orderCol + " DESC"
		if model.revision != nil {
			orderExpr += `, "` + model.revision.physical + `" DESC`
		}
		rv.viewSQL = fmt.Sprintf(
			"CREATE OR REPLACE VIEW %s AS\nSELECT\n\t%s\nFROM %s\nWHERE (%s)\nORDER BY %s\nLIMIT 1 BY %s",
			vnameQual,
			strings.Join(selectCols, ",\n\t"),
			tableRef,
			sc.filter,
			orderExpr,
			dedup,
		)

		if vs.MaterializedTable != "" {
			mtQual := inst.qualifyName(vs.MaterializedTable)
			mvName := vs.MaterializedViewName
			if mvName == "" {
				mvName = vs.MaterializedTable + "_mv"
			}
			mvQual := inst.qualifyName(mvName)
			orderByCol := "id"
			if naturalKeyCol != "" {
				orderByCol = "natural_key"
			}
			rv.matTable = mtQual
			rv.matTableSQL = fmt.Sprintf(
				"CREATE TABLE IF NOT EXISTS %s (\n\t%s\n) ENGINE = ReplacingMergeTree(ts)\nORDER BY %s",
				mtQual,
				strings.Join(matCols, ",\n\t"),
				orderByCol,
			)
			rv.matViewName = mvQual
			rv.matViewSQL = fmt.Sprintf(
				"CREATE MATERIALIZED VIEW IF NOT EXISTS %s TO %s AS\nSELECT\n\t%s\nFROM %s\nWHERE (%s)",
				mvQual,
				mtQual,
				strings.Join(selectCols, ",\n\t"),
				tableRef,
				sc.filter,
			)
		}
		views = append(views, rv)
	}
	return views, nil
}

func plainClickHouseType(goType string) string {
	switch goType {
	case "uint64":
		return "UInt64"
	case "uint32":
		return "UInt32"
	case "string":
		return "String"
	case "time.Time":
		return "DateTime64(9, 'UTC')"
	default:
		return "String"
	}
}

func (inst emitter) emitViews(sb *strings.Builder, views []resolvedView) {
	if len(views) == 0 {
		return
	}
	p := func(format string, args ...any) { fmt.Fprintf(sb, format+"\n", args...) }
	p("// Generated flat current-state SQL views (and optional ReplacingMergeTree")
	p("// materialized projection tables + MATERIALIZED VIEWs) declared via Input.Views.")
	p("const (")
	for _, v := range views {
		p("\t%sView%sSQL = %q", inst.StoreName, v.kind, v.viewSQL)
		if v.matTableSQL != "" {
			p("\t%sMatTable%sSQL = %q", inst.StoreName, v.kind, v.matTableSQL)
			p("\t%sMatView%sSQL = %q", inst.StoreName, v.kind, v.matViewSQL)
		}
	}
	p(")")
	p("")
	p("// %sViewsDDL returns the single-statement DDL script for every declared", inst.StoreName)
	p("// view and materialized projection table, one statement per slice entry")
	p("// ready for ExecutorI.Exec.")
	p("func %sViewsDDL() []string {", inst.StoreName)
	p("\treturn []string{")
	for _, v := range views {
		p("\t\t%sView%sSQL,", inst.StoreName, v.kind)
		if v.matTableSQL != "" {
			p("\t\t%sMatTable%sSQL,", inst.StoreName, v.kind)
			p("\t\t%sMatView%sSQL,", inst.StoreName, v.kind)
		}
	}
	p("\t}")
	p("}")
	p("")
}
