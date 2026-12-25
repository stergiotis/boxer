package textcli

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func installStubPijul(tt *testing.T, script string) {
	tt.Helper()
	if runtime.GOOS == "windows" {
		tt.Skip("POSIX shell stub test")
	}
	binDir := tt.TempDir()
	stub := filepath.Join(binDir, "pijul")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		tt.Fatal(err)
	}
	tt.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestCliRunner_AllVerbsWithStub(tt *testing.T) {
	installStubPijul(tt, `
case "$1" in
  log)
    if [ "$2" = "--output-format" ]; then
      printf '[{"hash":"AAAABBBBCCCC","authors":["alice"],"timestamp":"2026-06-12T00:00:00Z","message":"init"}]'
    else
      printf '\nAAAABBBBCCCC\n'
    fi
    ;;
  credit)
    printf 'AAAABBBBCCCC\n> k "v"\n'
    ;;
  pull)
    if [ "$3" = "CONFLICT" ]; then
      printf 'conflict\n' >&2
      exit 1
    fi
    if [ "$3" = "FAIL" ]; then
      printf 'fatal\n' >&2
      exit 2
    fi
    ;;
  *)
    printf 'ok %s\n' "$1"
    ;;
esac
`)

	ctx := context.Background()
	dir := tt.TempDir()
	r := NewCliRunner()

	if _, err := r.Init(ctx, dir); err != nil {
		tt.Fatalf("Init: %v", err)
	}
	if _, err := r.Clone(ctx, dir, dir, "cloned"); err != nil {
		tt.Fatalf("Clone: %v", err)
	}
	if _, err := r.Add(ctx, dir, "customer.txt"); err != nil {
		tt.Fatalf("Add: %v", err)
	}
	if _, err := r.Record(ctx, dir, "alice", "msg"); err != nil {
		tt.Fatalf("Record: %v", err)
	}
	if _, err := r.Push(ctx, dir, "remote"); err != nil {
		tt.Fatalf("Push: %v", err)
	}
	if _, hadConflict, err := r.Pull(ctx, dir, "clean"); err != nil || hadConflict {
		tt.Fatalf("Pull clean: hadConflict=%v err=%v", hadConflict, err)
	}
	if _, hadConflict, err := r.Pull(ctx, dir, "CONFLICT"); err != nil || !hadConflict {
		tt.Fatalf("Pull conflict: hadConflict=%v err=%v", hadConflict, err)
	}
	if _, hadConflict, err := r.Pull(ctx, dir, "FAIL"); err == nil || hadConflict {
		tt.Fatalf("Pull fatal: hadConflict=%v err=%v", hadConflict, err)
	}
	if _, err := r.ApplyPatch(ctx, dir, "patch.bin"); err != nil {
		tt.Fatalf("ApplyPatch: %v", err)
	}
	entries, _, err := r.Log(ctx, dir)
	if err != nil || len(entries) != 1 || entries[0].Hash != "AAAABBBBCCCC" {
		tt.Fatalf("Log: entries=%+v err=%v", entries, err)
	}
	h, _, err := r.LatestHash(ctx, dir)
	if err != nil || h != "AAAABBBBCCCC" {
		tt.Fatalf("LatestHash: h=%q err=%v", h, err)
	}
	credit, _, err := r.Credit(ctx, dir, "customer.txt")
	if err != nil || !strings.Contains(credit, "AAAABBBBCCCC") {
		tt.Fatalf("Credit: credit=%q err=%v", credit, err)
	}

	// LatestChangeFile picks the newest file under .pijul/changes/.
	changesDir := filepath.Join(dir, ".pijul", "changes", "AA")
	if err := os.MkdirAll(changesDir, 0o755); err != nil {
		tt.Fatal(err)
	}
	oldFile := filepath.Join(changesDir, "old.change")
	newFile := filepath.Join(changesDir, "new.change")
	if err := os.WriteFile(oldFile, []byte("old"), 0o644); err != nil {
		tt.Fatal(err)
	}
	if err := os.WriteFile(newFile, []byte("new"), 0o644); err != nil {
		tt.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(oldFile, past, past); err != nil {
		tt.Fatal(err)
	}
	gotPath, err := r.LatestChangeFile(ctx, dir)
	if err != nil || gotPath != newFile {
		tt.Fatalf("LatestChangeFile: got %q err=%v, want %q", gotPath, err, newFile)
	}
}
