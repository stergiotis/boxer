package tabhost

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/browserhost"
	"github.com/stergiotis/boxer/public/thestack/imzero2/browserhost/web"
)

// The singlefile subcommand (ADR-0278 Update 2026-12-11): a bundle directory
// as one HTML file that opens from disk with no server. Every file of the
// directory is carried, so what a served tab reads beside its page — the
// modules, the fonts, an applet document — a single-file tab reads the same
// way. The page, worker and shim are this binary's, so the three come from
// one boxer version.

func singleFileCommand() (cmd *cli.Command) {
	return &cli.Command{
		Name:  "singlefile",
		Usage: "write a tab bundle as one HTML file that opens from disk (file://) with no server: the page with its worker and every file of the bundle directory inside it",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "dir", Required: true, Usage: "the bundle directory `bundle` wrote; every file in it is carried, so remove what the file should not hold"},
			&cli.StringFlag{Name: "out", Required: true, Usage: "the HTML file to write"},
			&cli.StringFlag{Name: "query", Usage: "the worker's query for a link that names none, as the worker's own parameters (app=<id>&env=NAME%3Dvalue); the module admits from it what it admits from a link"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			return packSingleFile(cmd.String("dir"), cmd.String("out"), cmd.String("query"))
		},
	}
}

// packSingleFile writes the bundle directory dir as the single file out.
func packSingleFile(dir string, out string, query string) (err error) {
	worker, err := web.Worker()
	if err != nil {
		return
	}
	assets := web.Assets()
	// Left out: the page, worker and shim a bundle written --withAssets
	// holds, which the binary's own replace; dot files; and the file being
	// written, where it lies in the directory.
	self := ""
	if absDir, errD := filepath.Abs(dir); errD == nil {
		if absOut, errO := filepath.Abs(out); errO == nil {
			if rel, relErr := filepath.Rel(absDir, absOut); relErr == nil {
				self = filepath.ToSlash(rel)
			}
		}
	}
	skip := func(p string) (skip bool) {
		if _, asset := assets[p]; asset || p == self {
			return true
		}
		for seg := range strings.SplitSeq(p, "/") {
			if strings.HasPrefix(seg, ".") {
				return true
			}
		}
		return false
	}
	// Written beside the target and renamed, so an interrupted run leaves no
	// partial file under the name.
	tmp, err := os.CreateTemp(filepath.Dir(out), "."+filepath.Base(out)+".*")
	if err != nil {
		return eb.Build().Str("out", out).Errorf("singlefile: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	carried, err := browserhost.WriteSingleFile(tmp, browserhost.SingleFile{
		Page:   web.SingleFilePage(),
		Boot:   web.SingleFileBoot(),
		Worker: worker,
		Query:  query,
		Bundle: os.DirFS(dir),
		Skip:   skip,
	})
	if err != nil {
		_ = tmp.Close()
		return
	}
	if err = tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return eb.Build().Str("out", out).Errorf("singlefile: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return eb.Build().Str("out", out).Errorf("singlefile: %w", err)
	}
	if err = os.Rename(tmp.Name(), out); err != nil {
		return eb.Build().Str("out", out).Errorf("singlefile: %w", err)
	}
	size := int64(0)
	if st, statErr := os.Stat(out); statErr == nil {
		size = st.Size()
	}
	log.Info().Str("out", out).Int64("bytes", size).Int("files", carried).Msg("singlefile: written")
	return
}
