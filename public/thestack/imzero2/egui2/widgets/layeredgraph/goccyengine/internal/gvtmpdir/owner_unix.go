//go:build unix

package gvtmpdir

import (
	"os"
	"syscall"
)

func ownedBy(st os.FileInfo, uid int) bool {
	s, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(s.Uid) == uid
}

func ownedByMe(st os.FileInfo) bool { return ownedBy(st, os.Geteuid()) }

func ownedByRoot(st os.FileInfo) bool { return ownedBy(st, 0) }

func writableByOthers(st os.FileInfo) bool { return st.Mode().Perm()&0o022 != 0 }
