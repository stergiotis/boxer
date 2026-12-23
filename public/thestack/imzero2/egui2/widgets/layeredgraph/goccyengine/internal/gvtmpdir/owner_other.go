//go:build !unix

package gvtmpdir

import "os"

// Without Unix owners and modes there is nothing to check; Windows gives each
// user a temporary directory of their own and does not read TMPDIR.

func ownedByMe(os.FileInfo) bool { return true }

func ownedByRoot(os.FileInfo) bool { return true }

func writableByOthers(os.FileInfo) bool { return false }
