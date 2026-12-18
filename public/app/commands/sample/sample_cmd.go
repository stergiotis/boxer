package sample

import (
	"context"
	"math/rand/v2"
	"slices"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/config"
	cli2 "github.com/stergiotis/boxer/public/hmi/cli"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/sample"
	cli3 "github.com/stergiotis/boxer/public/semistructured/leeway/cli"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	commonsample "github.com/stergiotis/boxer/public/semistructured/leeway/common/sample"
	"github.com/stergiotis/boxer/public/semistructured/leeway/ddl"
	"github.com/stergiotis/boxer/public/semistructured/leeway/ddl/clickhouse"
	"github.com/stergiotis/boxer/public/semistructured/leeway/encodingaspects"
	"github.com/urfave/cli/v3"
)

func getNumber(ctx context.Context, cmd *cli.Command, randFunc func(ctx context.Context, cmd *cli.Command) *rand.Rand) (n uint64) {
	if cmd.Bool("random") {
		return randFunc(ctx, cmd).Uint64()
	}
	return cmd.Uint64("n")
}

func NewCliCommand() *cli.Command {
	rndFlags, rndFunc := cli3.BuildRndFlag()
	universal, err := cli2.NewUniversalCliFormatter(config.IdentityNameTransf)
	if err != nil {
		log.Panic().Err(err).Msg("unable to create universal formatter")
	}
	flags := slices.Concat([]cli.Flag{
		&cli.Uint64Flag{
			Name:  "n",
			Value: 0,
		},
		&cli.BoolFlag{
			Name: "random",
		},
	}, rndFlags, universal.ToCliFlags())
	return &cli.Command{
		Name:  "sample",
		Usage: "generate random samples of leeway types and tables, for testing",
		Commands: []*cli.Command{
			{
				Name:  "canonicaltype",
				Usage: "random canonical types",
				Commands: []*cli.Command{
					{
						Name:  "machineNumeric",
						Usage: "random machine-numeric canonical types",
						Flags: flags,
						Action: func(ctx context.Context, cmd *cli.Command) error {
							return universal.FormatValue(ctx, cmd, sample.GenerateSampleMachineNumericType(getNumber(ctx, cmd, rndFunc)))
						},
					},
					{
						Name:  "string",
						Usage: "random string-like canonical types",
						Flags: flags,
						Action: func(ctx context.Context, cmd *cli.Command) error {
							return universal.FormatValue(ctx, cmd, sample.GenerateSampleStringType(getNumber(ctx, cmd, rndFunc)))
						},
					},
					{
						Name:  "temporal",
						Usage: "random temporal canonical types",
						Flags: flags,
						Action: func(ctx context.Context, cmd *cli.Command) error {
							return universal.FormatValue(ctx, cmd, sample.GenerateSampleTemporalType(getNumber(ctx, cmd, rndFunc)))
						},
					},
				},
			},
			{
				Name:  "table",
				Usage: "random table descriptions",
				Flags: slices.Concat(flags, []cli.Flag{
					&cli.BoolFlag{
						Name:  "clickHouseCompatible",
						Value: false,
					},
				}),
				Action: func(ctx context.Context, cmd *cli.Command) error {
					var e error
					var acceptCanonicalType func(ct canonicaltypes.PrimitiveAstNodeI) (ok bool, msg string)
					var acceptEncodingAspect func(hint encodingaspects.AspectE) (ok bool, msg string)
					if cmd.Bool("clickHouseCompatible") {
						tech := clickhouse.NewTechnologySpecificCodeGenerator()
						acceptCanonicalType = func(ct canonicaltypes.PrimitiveAstNodeI) (ok bool, msg string) {
							ok, msg = tech.CheckTypeCompatibility(ct)
							if !ok {
								log.Debug().Stringer("canonicalType", ct).Str("msg", msg).Str("technology", tech.GetTechnology().Name).Msg("rejecting canonical type not implemented in code generator")
							}
							return
						}
						acceptEncodingAspect = ddl.EncodingAspectFilterFuncFromTechnology(tech, common.ImplementationStatusPartial)
					}
					rnd := rndFunc(ctx, cmd)
					var dto common.TableDescDto
					dto, e = commonsample.GenerateSampleTableDescDto(rnd, acceptCanonicalType, acceptEncodingAspect)
					if e != nil {
						return e
					}
					return universal.FormatValue(ctx, cmd, dto)
				},
			},
		},
	}
}
