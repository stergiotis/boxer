package docgen

import (
	"fmt"
	"io"
	"strings"

	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/thestack/fffi2/compiletime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
)

func nodeTypeName(node ir.NodeI) string {
	switch node.(type) {
	case *ir.BuilderFactoryNode:
		return "BuilderFactory"
	case *ir.ProceduralNode:
		return "Procedural"
	case *ir.FetcherNode:
		return "Fetcher"
	}
	return "Unknown"
}

func formatFeatures(factory *ir.BuilderFactoryFeaturesSpec) string {
	var parts []string
	if factory.Immediate {
		parts = append(parts, "Immediate")
	}
	if factory.Retained {
		parts = append(parts, "Retained")
	}
	if factory.BlockIterator {
		parts = append(parts, "BlockIterator")
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ", ")
}

func formatIdentity(spec ir.IdentityArgumentSpec) string {
	if !spec.HasId {
		return "No"
	}
	if spec.IsReference {
		return "Reference"
	}
	return "Yes"
}

func formatEffect(e ir.EffectE) string {
	if e == ir.EffectUnset {
		return ""
	}
	return e.String()
}

func formatReturnType(t ir.TypeI) string {
	if t == nil {
		return "-"
	}
	return t.GetName().Convert(naming.UpperCamelCase).String()
}

func annotationSuffix(annotations []ir.ArgAnnotation, i int) string {
	if i < len(annotations) && annotations[i] != ir.ArgAnnotationNone {
		return fmt.Sprintf(" [@%s]", annotations[i])
	}
	return ""
}

func writeArgumentTable(w io.Writer, plain ir.PlainArgumentSpec, evaluated ir.EvaluatedArgumentSpec, acc *compiletime.ErrAccumulator) {
	hasPlain := !plain.IsEmpty()
	hasEval := !evaluated.IsEmpty()
	if !hasPlain && !hasEval {
		return
	}

	_, err := fmt.Fprint(w, "\n#### Constructor Arguments\n\n")
	acc.Merge(err)
	_, err = fmt.Fprint(w, "| Name | Kind | Type |\n|------|------|------|\n")
	acc.Merge(err)

	for i, name := range plain.Names {
		typ := plain.Types[i]
		_, err = fmt.Fprintf(w, "| %s | plain | %s%s |\n",
			name.Convert(naming.LowerCamelCase),
			typ.String(),
			annotationSuffix(plain.Annotations, i),
		)
		acc.Merge(err)
	}

	for i, name := range evaluated.Names {
		typ := evaluated.AcceptedTypes[i]
		qualifier := "concrete"
		if typ.IsAbstract() {
			qualifier = "abstract"
		}
		_, err = fmt.Fprintf(w, "| %s | evaluated | %s (%s)%s |\n",
			name.Convert(naming.LowerCamelCase),
			typ.GetName().Convert(naming.UpperCamelCase),
			qualifier,
			annotationSuffix(evaluated.Annotations, i),
		)
		acc.Merge(err)
	}
}

func generateBuilderFactoryDoc(w io.Writer, factory *ir.BuilderFactoryNode, acc *compiletime.ErrAccumulator) {
	var err error
	name := factory.Name.Convert(naming.UpperCamelCase)

	_, err = fmt.Fprintf(w, "\n### %s\n\n", name)
	acc.Merge(err)
	_, err = fmt.Fprint(w, "- **Type:** BuilderFactory\n")
	acc.Merge(err)
	_, err = fmt.Fprintf(w, "- **Identity:** %s\n", formatIdentity(factory.IdentityArguments))
	acc.Merge(err)
	_, err = fmt.Fprintf(w, "- **Features:** %s\n", formatFeatures(&factory.Settings))
	acc.Merge(err)
	if eff := formatEffect(factory.Effect); eff != "" {
		_, err = fmt.Fprintf(w, "- **Effect:** %s\n", eff)
		acc.Merge(err)
	}

	writeArgumentTable(w, factory.Arguments.PlainArguments, factory.Arguments.EvaluatedArguments, acc)

	if len(factory.BuilderMethods) > 0 {
		_, err = fmt.Fprint(w, "\n#### Builder Methods\n\n")
		acc.Merge(err)
		for _, mth := range factory.BuilderMethods {
			mName := mth.Spec.Name.Convert(naming.UpperCamelCase)
			visibility := ""
			if mth.Spec.UnexportedGoName {
				mName = mth.Spec.Name.Convert(naming.LowerCamelCase)
				visibility = " *(unexported)*"
			}
			var argParts []string
			for i, argName := range mth.Spec.PlainArguments.Names {
				typ := mth.Spec.PlainArguments.Types[i]
				argParts = append(argParts, fmt.Sprintf("%s: %s%s",
					argName.Convert(naming.LowerCamelCase),
					typ.String(),
					annotationSuffix(mth.Spec.PlainArguments.Annotations, i)))
			}
			for i, argName := range mth.Spec.EvaluatedArguments.Names {
				typ := mth.Spec.EvaluatedArguments.AcceptedTypes[i]
				argParts = append(argParts, fmt.Sprintf("%s: %s%s",
					argName.Convert(naming.LowerCamelCase),
					typ.GetName().Convert(naming.UpperCamelCase),
					annotationSuffix(mth.Spec.EvaluatedArguments.Annotations, i)))
			}
			_, err = fmt.Fprintf(w, "- **%s**(%s)%s\n", mName, strings.Join(argParts, ", "), visibility)
			acc.Merge(err)
		}
	}

	if len(factory.DeferredBlockMaps) > 0 {
		_, err = fmt.Fprint(w, "\n#### Deferred Block Maps\n\n")
		acc.Merge(err)
		for _, dbm := range factory.DeferredBlockMaps {
			dbmName := naming.MustBeValidStylableName(dbm.Name).Convert(naming.UpperCamelCase)
			var keyParts []string
			for _, kt := range dbm.KeyTypes {
				keyParts = append(keyParts, kt.String())
			}
			_, err = fmt.Fprintf(w, "- **%s** — keys: (%s)\n", dbmName, strings.Join(keyParts, ", "))
			acc.Merge(err)
		}
	}

	rt := formatReturnType(factory.ReturnType)
	if rt != "-" {
		_, err = fmt.Fprintf(w, "\n#### Return Type\n\n%s\n", rt)
		acc.Merge(err)
	}

	_, err = fmt.Fprint(w, "\n---\n")
	acc.Merge(err)
}

func generateProceduralDoc(w io.Writer, proc *ir.ProceduralNode, acc *compiletime.ErrAccumulator) {
	var err error
	name := proc.Name.Convert(naming.UpperCamelCase)

	_, err = fmt.Fprintf(w, "\n### %s\n\n", name)
	acc.Merge(err)
	_, err = fmt.Fprint(w, "- **Type:** Procedural\n")
	acc.Merge(err)
	_, err = fmt.Fprintf(w, "- **Identity:** %s\n", formatIdentity(proc.IdentityArguments))
	acc.Merge(err)
	if eff := formatEffect(proc.Effect); eff != "" {
		_, err = fmt.Fprintf(w, "- **Effect:** %s\n", eff)
		acc.Merge(err)
	}

	writeArgumentTable(w, proc.Arguments.PlainArguments, proc.Arguments.EvaluatedArguments, acc)

	_, err = fmt.Fprint(w, "\n---\n")
	acc.Merge(err)
}

func generateFetcherDoc(w io.Writer, fetcher *ir.FetcherNode, acc *compiletime.ErrAccumulator) {
	var err error
	name := fetcher.Name.Convert(naming.UpperCamelCase)

	_, err = fmt.Fprintf(w, "\n### %s\n\n", name)
	acc.Merge(err)
	_, err = fmt.Fprint(w, "- **Type:** Fetcher\n")
	acc.Merge(err)

	if !fetcher.ReturnTypes.IsEmpty() {
		_, err = fmt.Fprint(w, "\n#### Return Values\n\n")
		acc.Merge(err)
		_, err = fmt.Fprint(w, "| Name | Type |\n|------|------|\n")
		acc.Merge(err)
		for name, typ := range fetcher.ReturnTypes.Iterate() {
			_, err = fmt.Fprintf(w, "| %s | %s |\n",
				name.Convert(naming.LowerCamelCase),
				typ.String(),
			)
			acc.Merge(err)
		}
	}

	_, err = fmt.Fprint(w, "\n---\n")
	acc.Merge(err)
}

func generateSummaryTable(w io.Writer, tls []ir.NodeI, acc *compiletime.ErrAccumulator) {
	_, err := fmt.Fprint(w, "## Summary\n\n")
	acc.Merge(err)
	_, err = fmt.Fprint(w, "| Name | Type | Identity | Plain Args | Eval Args | Methods | Features |\n")
	acc.Merge(err)
	_, err = fmt.Fprint(w, "|------|------|----------|------------|-----------|---------|----------|\n")
	acc.Merge(err)

	for _, tl := range tls {
		name := tl.GetName().Convert(naming.UpperCamelCase)
		typeName := nodeTypeName(tl)

		var identity string
		var plainCount, evalCount int
		var methodCount string
		var features string

		switch tlt := tl.(type) {
		case *ir.BuilderFactoryNode:
			identity = formatIdentity(tlt.IdentityArguments)
			plainCount = tlt.Arguments.PlainArguments.Len()
			evalCount = tlt.Arguments.EvaluatedArguments.Len()
			methodCount = fmt.Sprintf("%d", len(tlt.BuilderMethods))
			features = formatFeatures(&tlt.Settings)
		case *ir.ProceduralNode:
			identity = formatIdentity(tlt.IdentityArguments)
			plainCount = tlt.Arguments.PlainArguments.Len()
			evalCount = tlt.Arguments.EvaluatedArguments.Len()
			methodCount = "-"
			features = "-"
		case *ir.FetcherNode:
			identity = "No"
			plainCount = 0
			evalCount = 0
			methodCount = "-"
			features = "-"
		}

		_, err = fmt.Fprintf(w, "| %s | %s | %s | %d | %d | %s | %s |\n",
			name, typeName, identity, plainCount, evalCount, methodCount, features)
		acc.Merge(err)
	}
	_, err = fmt.Fprint(w, "\n")
	acc.Merge(err)
}

// GenerateDoc renders a Markdown API reference for tls into w.
func GenerateDoc(w io.Writer, tls []ir.NodeI) error {
	acc := compiletime.NewErrAccumulator("")

	// Doc front-matter + status banner required by doclint.
	_, err := fmt.Fprint(w, "---\n"+
		"type: reference\n"+
		"audience: agent reading this skill asset\n"+
		"status: draft\n"+
		"# reviewed-by: \"@<handle>\"     # fill in and uncomment when flipping to stable\n"+
		"# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable\n"+
		"---\n\n")
	acc.Merge(err)

	_, err = fmt.Fprint(w, "> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.\n"+
		"> Machine-generated FFFI2 widget-catalogue overview; regenerated from the IDL on every `./generate.sh` run.\n\n")
	acc.Merge(err)

	_, err = fmt.Fprint(w, "# fffi2 API Reference\n\n")
	acc.Merge(err)

	generateSummaryTable(w, tls, acc)
	if err = acc.Err(); err != nil {
		return err
	}

	var factories []*ir.BuilderFactoryNode
	var procedures []*ir.ProceduralNode
	var fetchers []*ir.FetcherNode

	for _, tl := range tls {
		switch tlt := tl.(type) {
		case *ir.BuilderFactoryNode:
			factories = append(factories, tlt)
		case *ir.ProceduralNode:
			procedures = append(procedures, tlt)
		case *ir.FetcherNode:
			fetchers = append(fetchers, tlt)
		}
	}

	if len(factories) > 0 {
		_, err = fmt.Fprint(w, "\n## BuilderFactory Nodes\n")
		acc.Merge(err)
		for _, f := range factories {
			generateBuilderFactoryDoc(w, f, acc)
		}
	}

	if len(procedures) > 0 {
		_, err = fmt.Fprint(w, "\n## Procedural Nodes\n")
		acc.Merge(err)
		for _, p := range procedures {
			generateProceduralDoc(w, p, acc)
		}
	}

	if len(fetchers) > 0 {
		_, err = fmt.Fprint(w, "\n## Fetcher Nodes\n")
		acc.Merge(err)
		for _, f := range fetchers {
			generateFetcherDoc(w, f, acc)
		}
	}

	return acc.Err()
}
