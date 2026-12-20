package vcs

import (
	"strings"
	"testing"
)

func TestBoxerModuleVersionNamesThisModule(t *testing.T) {
	got := BoxerModuleVersion()
	if !strings.HasPrefix(got, BoxerModulePath+"@") {
		t.Fatalf("BoxerModuleVersion = %q, want %s@<version>", got, BoxerModulePath)
	}
}

func TestMainModulePathAndModuleInfo(t *testing.T) {
	if got := MainModulePath(); got != BoxerModulePath {
		t.Fatalf("MainModulePath = %q, want %q", got, BoxerModulePath)
	}
	if got := ModuleInfo(); got == "" || got == NoBuildInfo {
		t.Fatalf("ModuleInfo = %q, want non-empty package path", got)
	}
	if _, _, err := GetVcsRevision(); err != nil {
		t.Fatalf("GetVcsRevision: %v", err)
	}
	if got := BuildVersionInfo(); got == NoBuildInfo {
		t.Fatalf("BuildVersionInfo = %q, expected build info in test binary", got)
	}
}

func TestMainModuleVersion(t *testing.T) {
	for in, want := range map[string]string{
		"":                                     "(devel)",
		"(devel)":                              "(devel)",
		"v0.3.1":                               "v0.3.1",
		"v2.0.0+incompatible":                  "v2.0.0+incompatible",
		"v0.3.1+dirty":                         "(devel)",
		"v0.0.0-20261121004501-abcdef123456":   "(devel)",
		"v0.3.2-0.20261121004501-abcdef123456": "(devel)",
		"v2.0.0-20261121004501-abcdef123456+incompatible": "(devel)",
		"v1.0.0-20261121004501-nothexzzzzzz":              "v1.0.0-20261121004501-nothexzzzzzz",
		"v1.0.0-20261121004501-ABCDEF123456":              "v1.0.0-20261121004501-ABCDEF123456",
	} {
		if got := mainModuleVersion(in); got != want {
			t.Errorf("mainModuleVersion(%q) = %q, want %q", in, got, want)
		}
	}
}
