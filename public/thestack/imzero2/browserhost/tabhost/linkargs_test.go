package tabhost

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAdmitLinkArgsRejectsLogFileAndSubcommands(t *testing.T) {
	keep, refused := admitLinkArgs([]string{
		"-app", "play",
		"--logFile", "/userfile",
		"--logFile=/other",
		"tabreport",
		"--app=fibscope",
		"-app",
	})
	wantKeep := []string{"-app", "play", "--app=fibscope"}
	if !slices.Equal(keep, wantKeep) {
		t.Fatalf("keep = %v, want %v", keep, wantKeep)
	}
	wantRefused := []string{"--logFile", "/userfile", "--logFile=/other", "tabreport", "-app"}
	if !slices.Equal(refused, wantRefused) {
		t.Fatalf("refused = %v, want %v", refused, wantRefused)
	}
}

func TestPackSingleFileSkipsHiddenDirsAndSelfWithRelativePaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: refs/heads/main"), 0o644); err != nil {
		t.Fatal(err)
	}
	outAbs := filepath.Join(dir, "bundle.html")
	if err := os.WriteFile(outAbs, []byte("old-output"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Pass relative dir with absolute out to verify filepath.Abs self-exclusion.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relDir, err := filepath.Rel(wd, dir)
	if err != nil {
		t.Skipf("cannot form relative path: %v", err)
	}
	if err := packSingleFile(relDir, outAbs, ""); err != nil {
		t.Fatalf("packSingleFile: %v", err)
	}
	got, err := os.ReadFile(outAbs)
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	if !strings.Contains(s, `data-imzero2-file="app.txt"`) {
		t.Fatalf("expected app.txt to be packed")
	}
	if strings.Contains(s, `.git/HEAD`) {
		t.Fatalf("hidden directory .git/HEAD was packed into singlefile")
	}
	if strings.Contains(s, `data-imzero2-file="bundle.html"`) {
		t.Fatalf("output file bundle.html was self-included into singlefile")
	}
}

func TestPlaceFontsErrorsOnMissingExplicitDir(t *testing.T) {
	err := placeFonts(t.Context(), filepath.Join(t.TempDir(), "does-not-exist"), t.TempDir(), t.TempDir())
	if err == nil {
		t.Fatal("expected error when explicit --fonts directory does not exist")
	}
}
