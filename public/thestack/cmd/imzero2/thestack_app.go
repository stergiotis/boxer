package main

import (
	"github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/observability/logging"
	"github.com/stergiotis/boxer/public/observability/vcs"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/codegen"
	"github.com/stergiotis/boxer/public/thestack/imzero2/hostmain"
	"github.com/stergiotis/boxer/showcase/deploy"
)

// The stock host links the apps the carousel imports and no others; hostmain
// is the rest, with boxer's own codegen and showcase deploy subcommands added.
var host = hostmain.New(hostmain.Options{
	ExtraImzero2Commands: []*cli.Command{
		codegen.NewCliCommand(),
		deploy.NewCommand(),
	},
}, &cli.Command{
	Name:      vcs.ModuleInfo(),
	Copyright: vcs.CopyrightInfo(),
	Version:   vcs.BuildVersionInfo(),
	Before:    logging.Apply,
})

func main() {
	host.Main()
}
