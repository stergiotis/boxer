package extbin

import (
	"context"
	"os"
	"slices"
	"testing"
)

func TestCommandScratchGivesEachRunItsOwnDirectory(t *testing.T) {
	prog := &Program{Name: "scratch-test", Kind: Local, Argv: []string{"tool", "sub"}}
	opts := Opts{Path: "/bin/true"}
	a, cleanA, err := prog.CommandScratch(context.Background(), opts, "--path", "--rest")
	if err != nil {
		t.Fatal(err)
	}
	b, cleanB, err := prog.CommandScratch(context.Background(), opts, "--path", "--rest")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanB()
	at := slices.Index(a.Args, "--path")
	if at < 0 || at+2 >= len(a.Args) || a.Args[1] != "sub" || a.Args[at+2] != "--rest" {
		t.Fatalf("args = %q", a.Args)
	}
	dirA, dirB := a.Args[at+1], b.Args[at+1]
	if dirA == dirB {
		t.Fatalf("both runs got %s", dirA)
	}
	if _, err = os.Stat(dirA); err != nil {
		t.Fatal(err)
	}
	cleanA()
	if _, err = os.Stat(dirA); !os.IsNotExist(err) {
		t.Fatalf("the directory is left behind: %v", err)
	}
	if _, err = os.Stat(dirB); err != nil {
		t.Fatalf("the other run's directory went too: %v", err)
	}
}

func TestCommandScratchWithoutAProgram(t *testing.T) {
	prog := &Program{Name: "scratch-test-missing", Kind: Local}
	cmd, cleanup, err := prog.CommandScratch(context.Background(), Opts{}, "--path")
	if err == nil || cmd != nil || cleanup != nil {
		t.Fatalf("cmd=%v cleanup set=%v err=%v", cmd, cleanup != nil, err)
	}
}
