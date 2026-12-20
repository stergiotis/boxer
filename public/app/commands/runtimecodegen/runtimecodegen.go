// Package runtimecodegen is the CLI wiring for the runtime/factsschema
// code generator. Mirrors the pattern established by designsystem and
// envgen: a thin urfave/cli v2 surface that bridges to the existing
// implementation at
// [github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/codegen]
// without changing the library.
//
// [Subcommands] is the raw subcommand list, for a caller that wants
// `runtimecodegen dml` without the `runtimecodegen` prefix; [NewCliCommand]
// wraps it as the top-level `runtimecodegen` command registered in
// public/app/main.go, the aggregated ./boxer.sh app:
//
//	./boxer.sh runtimecodegen <subcmd>
//
// Subcommands (each accepts `--out` to override the default path):
//
//	runtimecodegen dml         — Arrow record builders (chstore ingest)
//	runtimecodegen dml-cbor    — same DML against arrowrowcbor shim
//	runtimecodegen readaccess  — alias: ra — typed read helpers
//	runtimecodegen canonwire   — alias: cw — the canonical wire encoder over them
//	runtimecodegen ddl         — CH CREATE TABLE wrapper
//	runtimecodegen all         — regenerate everything (default)
package runtimecodegen

import (
	"context"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/codegen"
)

// NewCliCommand returns the top-level `runtimecodegen` command for the
// boxer.sh-aggregated app. Use [Subcommands] when wiring a caller that
// wants the subcommands directly, without the `runtimecodegen` prefix.
func NewCliCommand() (cmd *cli.Command) {
	cmd = &cli.Command{
		Name:        "runtimecodegen",
		Usage:       "regenerate runtime/factsschema artefacts from the leeway schema",
		Description: "Default action (no subcommand) regenerates every artefact (dml/, dml_cbor/, ra/, ddl/).",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return runAll()
		},
		Commands: Subcommands(),
	}
	return
}

// Subcommands returns the full subcommand set, suitable for the
// standalone binary's top-level App.Commands list.
func Subcommands() (cmds []*cli.Command) {
	cmds = []*cli.Command{
		newDMLCommand(),
		newDMLCBORCommand(),
		newReadAccessCommand(),
		newCanonWireCommand(),
		newDDLCommand(),
		newAllCommand(),
	}
	return
}

func newCanonWireCommand() (cmd *cli.Command) {
	cmd = &cli.Command{
		Name:    "canonwire",
		Aliases: []string{"cw"},
		Usage:   "regenerate " + codegen.DefaultCanonWireOutputPath,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "out",
				Value: codegen.DefaultCanonWireOutputPath,
				Usage: "output path for the generated canonical wire encoder",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			err = codegen.GenerateCanonWire(cmd.String("out"))
			if err != nil {
				err = eh.Errorf("runtimecodegen canonwire: %w", err)
			}
			return
		},
	}
	return
}

func newDMLCommand() (cmd *cli.Command) {
	cmd = &cli.Command{
		Name:  "dml",
		Usage: "regenerate " + codegen.DefaultDMLOutputPath,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "out",
				Value: codegen.DefaultDMLOutputPath,
				Usage: "output path for the generated DML file",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			err = codegen.GenerateDML(cmd.String("out"))
			if err != nil {
				err = eh.Errorf("runtimecodegen dml: %w", err)
			}
			return
		},
	}
	return
}

func newDMLCBORCommand() (cmd *cli.Command) {
	cmd = &cli.Command{
		Name:  "dml-cbor",
		Usage: "regenerate " + codegen.DefaultDMLCBOROutputPath,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "out",
				Value: codegen.DefaultDMLCBOROutputPath,
				Usage: "output path for the generated DML (sparse CBOR backend) file",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			err = codegen.GenerateDMLCBOR(cmd.String("out"))
			if err != nil {
				err = eh.Errorf("runtimecodegen dml-cbor: %w", err)
			}
			return
		},
	}
	return
}

func newReadAccessCommand() (cmd *cli.Command) {
	cmd = &cli.Command{
		Name:    "readaccess",
		Aliases: []string{"ra"},
		Usage:   "regenerate " + codegen.DefaultReadAccessOutputPath,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "out",
				Value: codegen.DefaultReadAccessOutputPath,
				Usage: "output path for the generated readaccess file",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			err = codegen.GenerateReadAccess(cmd.String("out"))
			if err != nil {
				err = eh.Errorf("runtimecodegen readaccess: %w", err)
			}
			return
		},
	}
	return
}

func newDDLCommand() (cmd *cli.Command) {
	cmd = &cli.Command{
		Name:  "ddl",
		Usage: "regenerate " + codegen.DefaultDDLOutputPath,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "out",
				Value: codegen.DefaultDDLOutputPath,
				Usage: "output path for the generated DDL file",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			err = codegen.GenerateDDL(cmd.String("out"))
			if err != nil {
				err = eh.Errorf("runtimecodegen ddl: %w", err)
			}
			return
		},
	}
	return
}

func newAllCommand() (cmd *cli.Command) {
	cmd = &cli.Command{
		Name:  "all",
		Usage: "regenerate every runtime/factsschema artefact",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return runAll()
		},
	}
	return
}

func runAll() (err error) {
	err = codegen.GenerateDML(codegen.DefaultDMLOutputPath)
	if err != nil {
		err = eh.Errorf("runtimecodegen all: dml: %w", err)
		return
	}
	err = codegen.GenerateDMLCBOR(codegen.DefaultDMLCBOROutputPath)
	if err != nil {
		err = eh.Errorf("runtimecodegen all: dml-cbor: %w", err)
		return
	}
	err = codegen.GenerateReadAccess(codegen.DefaultReadAccessOutputPath)
	if err != nil {
		err = eh.Errorf("runtimecodegen all: readaccess: %w", err)
		return
	}
	err = codegen.GenerateCanonWire(codegen.DefaultCanonWireOutputPath)
	if err != nil {
		err = eh.Errorf("runtimecodegen all: canonwire: %w", err)
		return
	}
	err = codegen.GenerateCanonWireDecoder(codegen.DefaultCanonWireDecoderOutputPath)
	if err != nil {
		err = eh.Errorf("runtimecodegen all: canonwire-decoder: %w", err)
		return
	}
	err = codegen.GenerateDDL(codegen.DefaultDDLOutputPath)
	if err != nil {
		err = eh.Errorf("runtimecodegen all: ddl: %w", err)
		return
	}
	return
}
