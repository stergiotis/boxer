// Package gvtmpdir keeps go-graphviz's compilation cache where no other user
// of the machine can change it.
//
// go-graphviz compiles its embedded Graphviz module in a package init and
// caches the result, machine code, under os.TempDir()/go-graphviz. It runs
// what it finds there without asking who wrote it. In a shared directory such
// as /tmp another user can therefore place code that this process runs, and
// the first user's files make every other user's binary panic during init,
// before main runs, so no flag or error handling can intervene.
//
// Importing this package points TMPDIR, for the duration of process
// initialization, at a directory of the user's own under os.UserCacheDir().
// Where there is none that only this user (and root) can change, it points it
// at a path that cannot hold a directory: go-graphviz then keeps no cache and
// compiles its module at every start, which takes a fraction of a second. A
// TMPDIR from the environment is not used for the cache, as it may well name a
// shared directory. Restore puts TMPDIR back once go-graphviz has initialized.
//
// This only works if this package initializes before
// github.com/goccy/go-graphviz/internal/wasm. The Go spec initializes, at each
// step, the first package by import path whose imports are all initialized.
// This package imports only packages of the standard library which
// github.com/tetratelabs/wazero (a dependency of go-graphviz's wasm package)
// imports too, and its import path sorts before wazero's; so it is always
// eligible no later than wazero and is chosen first. Keep the import list to
// packages wazero already depends on.
package gvtmpdir

import (
	"os"
	"path/filepath"
)

const envTmpDir = "TMPDIR"

var (
	overridden bool
	before     string
	wasSet     bool
)

func init() {
	dir, ok := cacheDir()
	if !ok {
		dir = os.DevNull
	}
	before, wasSet = os.LookupEnv(envTmpDir) //boxer:lint disable=CS011 reason="TMPDIR is the OS's and os.TempDir's variable, not a boxer setting; importing the env registry would also break the init order this package depends on"
	overridden = os.Setenv(envTmpDir, dir) == nil
}

// Restore gives TMPDIR the value it had before this package changed it. Call
// it from the init of a package that imports go-graphviz, which therefore runs
// after go-graphviz's own init.
func Restore() {
	if !overridden {
		return
	}
	overridden = false
	if wasSet {
		_ = os.Setenv(envTmpDir, before)
	} else {
		_ = os.Unsetenv(envTmpDir)
	}
}

// cacheDir returns the user's own cache directory, created if need be; ok is
// false if there is none that is private and can be written to.
func cacheDir() (dir string, ok bool) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", false
	}
	dir = filepath.Join(base, "boxer", "goccyengine")
	if os.MkdirAll(dir, 0o700) != nil {
		return "", false
	}
	// The path that was checked is the one that is used.
	if dir, err = filepath.EvalSymlinks(dir); err != nil || !isPrivate(dir) {
		return "", false
	}
	// go-graphviz panics if it finds its directory but cannot write into it,
	// as on a file system mounted read-only.
	f, err := os.CreateTemp(dir, "probe")
	if err != nil {
		return "", false
	}
	_ = f.Close()
	return dir, os.Remove(f.Name()) == nil
}

// isPrivate reports whether only this user and root can change what is in dir
// or put another directory in its place. dir is absolute and free of symbolic
// links.
func isPrivate(dir string) bool {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || !ownedByMe(st) || writableByOthers(st) {
		return false
	}
	for p := filepath.Dir(dir); ; p = filepath.Dir(p) {
		st, err = os.Lstat(p)
		if err != nil || !(ownedByMe(st) || ownedByRoot(st)) {
			return false
		}
		// In a sticky directory others cannot rename or remove what is ours.
		if writableByOthers(st) && st.Mode()&os.ModeSticky == 0 {
			return false
		}
		if p == filepath.Dir(p) {
			return true
		}
	}
}
