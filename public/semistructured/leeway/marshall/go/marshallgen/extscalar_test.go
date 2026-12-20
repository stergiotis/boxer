package marshallgen_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/go/marshallgen"
)

func TestParseAndEmit_CrossPackageNamedScalar(t *testing.T) {
	// Place the synthetic DTO inside the repository module so go/packages can
	// resolve imported module packages from its directory.
	wd, err := os.Getwd()
	require.NoError(t, err)
	tmpDir, err := os.MkdirTemp(wd, "extscalar_test_*")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(tmpDir) })

	src := `package sample

import (
	nm "github.com/stergiotis/boxer/public/semistructured/leeway/naming"
)

type LocalAlias nm.StylableName

type CrossPkgDoc struct {
	_     struct{}        ` + "`kind:\"crossPkgDoc\"`" + `
	Id    uint64          ` + "`lw:\",id\"`" + `
	Name  nm.StylableName ` + "`lw:\"docName,string\"`" + `
	Alias LocalAlias      ` + "`lw:\"docAlias,string\"`" + `
}
`
	in := filepath.Join(tmpDir, "doc.go")
	require.NoError(t, os.WriteFile(in, []byte(src), 0o644))

	plan, err := marshallgen.ParsePlan(in)
	require.NoError(t, err)
	require.Len(t, plan.Fields, 2)
	require.Equal(t, "string", plan.Fields[0].GoType())
	require.Equal(t, "nm.StylableName", plan.Fields[0].GoMarkerType)
	require.Equal(t, "string", plan.Fields[1].GoType())
	require.Equal(t, "LocalAlias", plan.Fields[1].GoMarkerType)
	require.Contains(t, plan.ExtraImports, `nm "github.com/stergiotis/boxer/public/semistructured/leeway/naming"`)

	out, err := marshallgen.EmitPlan(plan, marshallgen.NoOpWrapper{}, marshallgen.EmitOpts{})
	require.NoError(t, err)
	code := string(out)
	require.True(t, strings.Contains(code, `nm "github.com/stergiotis/boxer/public/semistructured/leeway/naming"`))
	require.True(t, strings.Contains(code, "nm.StylableName("))
	require.True(t, strings.Contains(code, "LocalAlias("))
}

func TestParse_CrossPackageNamedByteSliceRejected(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)
	tmpDir, err := os.MkdirTemp(wd, "extscalar_reject_*")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(tmpDir) })

	src := `package sample

import "encoding/json"

type BadDoc struct {
	_   struct{}        ` + "`kind:\"badDoc\"`" + `
	Id  uint64          ` + "`lw:\",id\"`" + `
	Raw json.RawMessage ` + "`lw:\"docRaw,bytes\"`" + `
}
`
	in := filepath.Join(tmpDir, "bad.go")
	require.NoError(t, os.WriteFile(in, []byte(src), 0o644))

	_, err = marshallgen.ParsePlan(in)
	require.Error(t, err)
}
