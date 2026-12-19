package codelint_test

import (
	"path/filepath"
	"testing"

	"github.com/stergiotis/boxer/public/gov/codelint"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCS001_FlagsFmtErrorfOutsideEh(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs001/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS001())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 2, "expected two unsuppressed CS001 findings")
	lines := []int32{}
	for _, f := range findings {
		assert.Equal(t, "CS001", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityWarn, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
		lines = append(lines, f.Line)
	}
	assert.ElementsMatch(t, []int32{9, 15}, lines)
}

func TestCS002_FlagsMisplacedCtx(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs002/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS002())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 4, "expected 4 unsuppressed CS002 findings (suppressed one omitted)")
	for _, f := range findings {
		assert.Equal(t, "CS002", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS002_PassesGoodFile(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs002/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS002())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS003_FlagsPointerMutexFields(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs003/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS003())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 4, "expected 4 unsuppressed CS003 findings (one suppressed)")
	for _, f := range findings {
		assert.Equal(t, "CS003", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS003_PassesGoodFile(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs003/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS003())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS004_FlagsLegacyAtomicAPI(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs004/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS004())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 8, "expected 8 unsuppressed CS004 findings (one suppressed)")
	for _, f := range findings {
		assert.Equal(t, "CS004", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS004_PassesGoodFile(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs004/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS004())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS005_FlagsInterfaceWithoutISuffix(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs005/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS005())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 3, "expected 3 unsuppressed CS005 findings (one suppressed)")
	for _, f := range findings {
		assert.Equal(t, "CS005", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityWarn, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS005_PassesGoodFile(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs005/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS005())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS006_FlagsEnumWithoutESuffix(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs006/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS006())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 2, "expected 2 unsuppressed CS006 findings (Suppressed and SoloOK excluded)")
	names := []string{}
	for _, f := range findings {
		assert.Equal(t, "CS006", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityWarn, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
		names = append(names, f.Message)
	}
	assert.Contains(t, names[0]+names[1], `"Status"`)
	assert.Contains(t, names[0]+names[1], `"weekday"`)
}

func TestCS006_PassesGoodFile(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs006/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS006())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS007_FlagsUnprefixedEnumValues(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs007/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS007())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 7, "expected 7 unsuppressed CS007 findings (one suppressed; one override-violation)")
	for _, f := range findings {
		assert.Equal(t, "CS007", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityWarn, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS007_PassesGoodFile(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs007/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS007())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS008_FlagsTypeAliases(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs008/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS008())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 4, "expected 4 unsuppressed CS008 findings (one suppressed)")
	for _, f := range findings {
		assert.Equal(t, "CS008", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS008_PassesGoodFile(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs008/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS008())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS009_FlagsBannedImports(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs009/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS009())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 4, "expected 4 unsuppressed CS009 findings (slog suppressed)")
	for _, f := range findings {
		assert.Equal(t, "CS009", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityWarn, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS009_PassesGoodFile(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs009/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS009())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS010_FlagsIterMethodNaming(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs010/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS010())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 2, "expected 2 unsuppressed CS010 findings (sole-iterator with bad name; sole iterator not fixed by any interface; suppressed counterpart filtered)")
	for _, f := range findings {
		assert.Equal(t, "CS010", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityWarn, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS010_PassesGoodFile(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs010/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS010())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS011_FlagsStrayEnvAccess(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs011/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS011())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 4, "expected 4 unsuppressed CS011 findings (one suppressed)")
	for _, f := range findings {
		assert.Equal(t, "CS011", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS011_PassesGoodFile(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs011/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS011())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS001_PassesGoodFile(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs001/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS001())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS012_FlagsDirectOsExec(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs012/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS012())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 2, "expected 2 CS012 findings (exec.Command and exec.LookPath)")
	for _, f := range findings {
		assert.Equal(t, "CS012", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS012_PassesGoodFile(t *testing.T) {
	// A file that only references the *exec.Cmd type (not the resolving calls)
	// is allowed.
	root, err := filepath.Abs("./testdata/cs012/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS012())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS018_FlagsDirectListeners(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs018/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS018())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 4, "expected 4 CS018 findings (net.Listen, ListenConfig.Listen, http.ListenAndServe, Server.ListenAndServe)")
	for _, f := range findings {
		assert.Equal(t, "CS018", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS018_PassesServeAndDirective(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs018/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS018())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS019_FlagsInitTimeErrors(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs019/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS019())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 3, "expected 3 CS019 findings (eh.Errorf, eh.New, eb.Build)")
	for _, f := range findings {
		assert.Equal(t, "CS019", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
	}
}

func TestCS019_PassesErrorsNewAndFuncLiterals(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs019/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS019())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS013_FlagsNonWrapVerbs(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs013/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS013())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 6, "expected 6 unsuppressed CS013 findings (suppressed one omitted)")
	for _, f := range findings {
		assert.Equal(t, "CS013", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}

	// The message names the offending verbs, so a reader knows which values
	// have to move onto the builder.
	byLine := make(map[int32]string, len(findings))
	for _, f := range findings {
		byLine[f.Line] = f.Message
	}
	assert.Contains(t, byLine[11], "%q, %d")
	assert.Contains(t, byLine[11], "eh.Errorf")
	assert.Contains(t, byLine[21], "eb.Build()…Errorf")
	assert.Contains(t, byLine[35], "eh.ErrorfWithData")
	assert.Contains(t, byLine[43], "%s")
}

func TestCS013_PassesGoodFile(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs013/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS013())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestIsTestSupportPackage(t *testing.T) {
	for _, name := range []string{
		"exchangetest", "storagetest", "pcmtest", "codectest",
		"genbuildertest", "stashtest", "unittest", "test",
		"codelint_test", // external test form; only present when Tests is set
	} {
		assert.True(t, codelint.IsTestSupportPackage(name), name)
	}
	for _, name := range []string{
		"codelint", "eh", "eb", "leeway", "play", "recordstore", "", "testdata",
		"testing", "latest", "greatest", "protest", "manifest",
	} {
		assert.False(t, codelint.IsTestSupportPackage(name), name)
	}
}

func TestCS014_FlagsTheClipboardOpcodeOutsideTheBroker(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs014/bad")
	require.NoError(t, err)
	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS014())
	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}
	require.Len(t, findings, 4, "a call, a field value, a variable and a dot-import use")
	for _, f := range findings {
		assert.Equal(t, "CS014", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}

	good, err := filepath.Abs("./testdata/cs014/good")
	require.NoError(t, err)
	pkgs, err = codelint.LoadPackages(codelint.LoadConfig{}, good)
	require.NoError(t, err)
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Errorf("unexpected finding: %+v", f)
	}
}

func TestCS015_FlagsTheRawClipboardRequestAndWriteText(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs015/bad")
	require.NoError(t, err)
	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS015())
	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}
	require.Len(t, findings, 6, "the constant, the literal, a local constant, an own Request type, a WriteText call and a WriteText value")
	for _, f := range findings {
		assert.Equal(t, "CS015", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityWarn, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
		assert.Contains(t, f.Message, "clipboardbroker.Write with a Payload")
	}

	good, err := filepath.Abs("./testdata/cs015/good")
	require.NoError(t, err)
	pkgs, err = codelint.LoadPackages(codelint.LoadConfig{}, good)
	require.NoError(t, err)
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Errorf("unexpected finding: %+v", f)
	}
}

func TestCS016_FlagsNewBusApiOutsideTheRuntime(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs016/bad")
	require.NoError(t, err)
	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS016())
	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}
	require.Len(t, findings, 2, "a call and a value")
	for _, f := range findings {
		assert.Equal(t, "CS016", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityWarn, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
		assert.Contains(t, f.Message, "task.ForApp(ctx)")
	}

	good, err := filepath.Abs("./testdata/cs016/good")
	require.NoError(t, err)
	pkgs, err = codelint.LoadPackages(codelint.LoadConfig{}, good)
	require.NoError(t, err)
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Errorf("unexpected finding: %+v", f)
	}
}

func TestCS017_FlagsAGoroutineNoScopeOrTaskOwns(t *testing.T) {
	const testdataPrefix = "github.com/stergiotis/boxer/public/gov/codelint/testdata/cs017"
	root, err := filepath.Abs("./testdata/cs017/bad")
	require.NoError(t, err)
	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS017ForPrefixes(testdataPrefix))
	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}
	require.Len(t, findings, 7, "a literal, a call, a retired fallback, a go inside scope.Go, an annotation without a reason, an unrelated defer and a task call in a nested literal")
	for _, f := range findings {
		assert.Equal(t, "CS017", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityWarn, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
		assert.Contains(t, f.Message, "ctx.Lifetime().Go")
	}

	// The shipped rule covers the apps tree only.
	apps := codelint.NewLinter()
	apps.Register(codelint.NewRuleCS017())
	for f, runErr := range apps.Run(pkgs) {
		require.NoError(t, runErr)
		t.Errorf("finding outside the apps tree: %+v", f)
	}

	good, err := filepath.Abs("./testdata/cs017/good")
	require.NoError(t, err)
	pkgs, err = codelint.LoadPackages(codelint.LoadConfig{}, good+"/...")
	require.NoError(t, err)
	require.Len(t, pkgs, 2, "the package and the command below it")
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Errorf("unexpected finding: %+v", f)
	}
}

func TestCS020_FlagsRootsAndHiddenIo(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs020/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS020ForPrefixes("github.com/stergiotis/boxer/public/gov/codelint/testdata"))

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 3, "expected 3 CS020 findings (Background, a hidden storage call, TODO)")
	for _, f := range findings {
		assert.Equal(t, "CS020", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
	}
}

func TestCS020_PassesCtxTakersUnexportedAndAnnotatedRoots(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs020/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS020ForPrefixes("github.com/stergiotis/boxer/public/gov/codelint/testdata"))

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS021_FlagsClientInserts(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs021/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS021())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 4, "expected 4 CS021 findings (InsertArrow, InsertArrowSettings, InsertStream, a method value)")
	for _, f := range findings {
		assert.Equal(t, "CS021", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS021_PassesExecutorsAndDirective(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs021/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS021())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestCS022_FlagsDirectDmlControl(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs022/bad")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS022())

	var findings []codelint.Finding
	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		findings = append(findings, f)
	}

	require.Len(t, findings, 5, "expected 5 CS022 findings (BeginEntity, SetId, SetTimestamp, TransferRecords, CommitEntity)")
	for _, f := range findings {
		assert.Equal(t, "CS022", f.RuleId)
		assert.Equal(t, codelint.FindingSeverityError, f.Severity)
		assert.Contains(t, f.Path, "bad.go")
	}
}

func TestCS022_AllowsGeneratedStores(t *testing.T) {
	root, err := filepath.Abs("./testdata/cs022/good")
	require.NoError(t, err)

	pkgs, err := codelint.LoadPackages(codelint.LoadConfig{}, root)
	require.NoError(t, err)
	require.NotEmpty(t, pkgs)

	linter := codelint.NewLinter()
	linter.Register(codelint.NewRuleCS022())

	for f, runErr := range linter.Run(pkgs) {
		require.NoError(t, runErr)
		t.Fatalf("unexpected finding: %+v", f)
	}
}
