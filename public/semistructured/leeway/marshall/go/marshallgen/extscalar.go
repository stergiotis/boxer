package marshallgen

import (
	"fmt"
	"go/types"
	"slices"
	"strings"
	"sync"

	"golang.org/x/tools/go/packages"
)

// extScalarCache caches loaded type information for imported packages across
// ParsePlan calls in the same process so repeated codegen passes pay the
// go/packages load at most once per (dir, importPath).
var (
	extScalarMu    sync.Mutex
	extScalarCache = map[string]*types.Package{}
)

// extScalarResolver lazily resolves cross-package named scalar types (e.g.
// `otherpkg.Status` where `type Status string`, or `type Local otherpkg.Code`)
// via go/packages + go/types, and records the Go import specs that generated
// code needs when referencing those marker types directly.
type extScalarResolver struct {
	dir         string
	usedImports map[string]string // importPath -> rendered Go import spec
}

func newExtScalarResolver(dir string) *extScalarResolver {
	return &extScalarResolver{
		dir:         dir,
		usedImports: map[string]string{},
	}
}

func (r *extScalarResolver) resolve(localIdent, pkgPath, typeName string, recordImport bool) (base string, ok bool) {
	if r == nil || pkgPath == "" || typeName == "" {
		return "", false
	}
	tpkg := loadTypesPackage(r.dir, pkgPath)
	if tpkg == nil {
		return "", false
	}
	obj := tpkg.Scope().Lookup(typeName)
	if obj == nil {
		return "", false
	}
	tn, isType := obj.(*types.TypeName)
	if !isType {
		return "", false
	}
	base, ok = underlyingScalarGoType(tn.Type().Underlying())
	if !ok {
		return "", false
	}
	if recordImport && localIdent != "" {
		r.recordImport(localIdent, pkgPath)
	}
	return base, true
}

func (r *extScalarResolver) recordImport(localIdent, pkgPath string) {
	if _, exists := r.usedImports[pkgPath]; exists {
		return
	}
	defaultName := pkgPath
	if idx := strings.LastIndexByte(pkgPath, '/'); idx >= 0 {
		defaultName = pkgPath[idx+1:]
	}
	if localIdent == defaultName {
		r.usedImports[pkgPath] = fmt.Sprintf("%q", pkgPath)
	} else {
		r.usedImports[pkgPath] = fmt.Sprintf("%s %q", localIdent, pkgPath)
	}
}

func (r *extScalarResolver) extraImports() []string {
	if r == nil || len(r.usedImports) == 0 {
		return nil
	}
	out := make([]string, 0, len(r.usedImports))
	for _, spec := range r.usedImports {
		out = append(out, spec)
	}
	slices.Sort(out)
	return out
}

func loadTypesPackage(dir, pkgPath string) *types.Package {
	key := dir + "\x00" + pkgPath
	extScalarMu.Lock()
	if cached, found := extScalarCache[key]; found {
		extScalarMu.Unlock()
		return cached
	}
	extScalarMu.Unlock()

	pkgs, err := packages.Load(&packages.Config{
		Dir:  dir,
		Mode: packages.NeedName | packages.NeedTypes,
	}, pkgPath)
	var loaded *types.Package
	if err == nil && len(pkgs) == 1 && pkgs[0].Types != nil {
		loaded = pkgs[0].Types
	}

	extScalarMu.Lock()
	extScalarCache[key] = loaded
	extScalarMu.Unlock()
	return loaded
}

func underlyingScalarGoType(u types.Type) (base string, ok bool) {
	switch t := u.(type) {
	case *types.Basic:
		switch t.Kind() {
		case types.Uint8:
			return "uint8", true
		case types.Uint16:
			return "uint16", true
		case types.Uint32:
			return "uint32", true
		case types.Uint64:
			return "uint64", true
		case types.Int8:
			return "int8", true
		case types.Int16:
			return "int16", true
		case types.Int32:
			return "int32", true
		case types.Int64:
			return "int64", true
		case types.Float32:
			return "float32", true
		case types.Float64:
			return "float64", true
		case types.Bool:
			return "bool", true
		case types.String:
			return "string", true
		}
	case *types.Array:
		if b, isBasic := t.Elem().Underlying().(*types.Basic); isBasic && b.Kind() == types.Uint8 && t.Len() > 0 {
			return fmt.Sprintf("[%d]byte", t.Len()), true
		}
	}
	return "", false
}
