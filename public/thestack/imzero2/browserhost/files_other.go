//go:build !wasip1

package browserhost

// WantFiles has no worker to ask natively, where the binary has the
// machine's file system; see files_wasip1.go for the tab.
func WantFiles() {}
