//go:build wasip1

package browserhost

// The tab's files (ADR-0418, proposed). The worker around the module holds a file
// tree and answers the module's file calls from it; it fills the tree from
// the browser's storage, which takes time no file call can wait for, so it
// asks the module whether it wants the tree before setting it up.

// filesWanted is what the files_wanted export answers.
var filesWanted bool

// WantFiles asks the worker for the tab's file tree as the module's file
// system, rooted at "/". Call it during package initialisation, as SetMain
// is: the worker asks before setup. A module that does not call it has no
// file system.
func WantFiles() {
	filesWanted = true
}

// filesWantedExport tells the worker whether to fill and serve the tree.
//
//go:wasmexport files_wanted
func filesWantedExport() int32 {
	if filesWanted {
		return 1
	}
	return 0
}
