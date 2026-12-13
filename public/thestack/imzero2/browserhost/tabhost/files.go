package tabhost

import (
	"runtime"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker/pickerbridge"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

// The tab's files (ADR-0418, proposed): the file broker and its dialogs, as on the
// native host, over the file tree the tab's worker holds and keeps in the
// browser's storage. The broker and the picker reach files through package
// os, and under wasip1 that is the tree, rooted at "/".

// FilesAppDataRoot is where the apps' data areas (runtime.fs.appdata.*) lie in
// the tab's tree. The tree has no home or configuration directory to derive
// it from.
const FilesAppDataRoot = "/.boxer/appdata"

// servesFiles reports whether the file broker answers pattern.
func servesFiles(pattern string) (yes bool) {
	return strings.HasPrefix(pattern, fsbroker.SubjectRoot)
}

// startFiles puts the file broker on bus and returns the bridge that draws
// its dialogs, to be rendered once per frame; nil when the broker did not
// start. In a tab the dialogs show the tab's tree from its root. A native
// run of the tab binary has the machine's files and the desktop's defaults.
func startFiles(bus *inprocbus.Inst) (bridge *pickerbridge.Bridge) {
	svc, err := fsbroker.NewService(bus, log.Logger)
	if err != nil {
		log.Warn().Err(err).Msg("tabhost: file broker start failed; runtime.fs.* will be unbound")
		return
	}
	cfg := pickerbridge.Config{}
	if runtime.GOOS == "wasip1" {
		svc.SetAppDataRoot(FilesAppDataRoot)
		cfg.FsRoot, cfg.StartDir = "/", "."
	}
	return pickerbridge.NewBridge(svc, log.Logger, cfg)
}
