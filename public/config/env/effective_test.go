package env

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEffective(t *testing.T) {
	resetRegistryForTest()
	check := func(v VarI, wantValue string, wantSrc ValueSourceE) {
		t.Helper()
		if value, src := Effective(v); value != wantValue || src != wantSrc {
			t.Errorf("Effective(%s) = %q, %s, want %q, %s", v.Spec().Name, value, src, wantValue, wantSrc)
		}
	}
	i := NewInt(Spec{Name: "BOXER_TEST_EFFECTIVE_INT", Default: "7", Description: "f", Category: CategoryDev})
	check(i, "7", ValueSourceDefault)
	t.Setenv("BOXER_TEST_EFFECTIVE_INT", "many")
	check(i, "7", ValueSourceDefault)
	// Looking did not resolve: the first Get still reads the environment.
	t.Setenv("BOXER_TEST_EFFECTIVE_INT", "12")
	check(i, "12", ValueSourceEnv)
	if i.Get() != 12 {
		t.Errorf("Get = %d after Effective, want 12", i.Get())
	}

	// urfave/cli hands a flag the value of its environment variable, so the
	// same value from both is the environment's.
	i.RecordFlag(12)
	check(i, "12", ValueSourceEnv)
	i.RecordFlag(40)
	check(i, "40", ValueSourceFlag)
	i.Override(3)
	check(i, "3", ValueSourceOverride)

	b := NewBool(Spec{Name: "BOXER_TEST_EFFECTIVE_BOOL", Description: "f", Category: CategoryDev})
	check(b, "false", ValueSourceDefault)
	t.Setenv("BOXER_TEST_EFFECTIVE_BOOL", "1")
	check(b, "true", ValueSourceEnv)
	f := NewFloat(Spec{Name: "BOXER_TEST_EFFECTIVE_FLOAT", Default: "1.50", Description: "f", Category: CategoryDev})
	check(f, "1.5", ValueSourceDefault)
	d := NewDuration(Spec{Name: "BOXER_TEST_EFFECTIVE_DUR", Default: "90s", Description: "f", Category: CategoryDev})
	check(d, "1m30s", ValueSourceDefault)
	c := NewCategorialString(Spec{Name: "BOXER_TEST_EFFECTIVE_CAT", Description: "f", Category: CategoryDev}, []string{"a", "b"})
	t.Setenv("BOXER_TEST_EFFECTIVE_CAT", "z")
	check(c, "", ValueSourceDefault)

	s := NewString(Spec{Name: "BOXER_TEST_EFFECTIVE_SECRET", Description: "f", Category: CategoryDev, Sensitive: true})
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte("hunter2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOXER_TEST_EFFECTIVE_SECRET_FILE", path)
	check(s, "hunter2", ValueSourceFile)
}
