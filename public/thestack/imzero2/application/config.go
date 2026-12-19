package application

import (
	"context"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/config"
	"github.com/stergiotis/boxer/public/config/env/envcli"
	"github.com/stergiotis/boxer/public/thestack/imzero2/imzero2env"
)

type ImZeroClientConfig struct {
	AppTitle                string `json:"appTitle"`
	Fullscreen              string `json:"fullscreen"`
	Monitor                 string `json:"monitor"`
	InitialMainWindowWidth  string `json:"initialMainWindowWidth"`
	InitialMainWindowHeight string `json:"initialMainWindowHeight"`
	Vsync                   string `json:"vsync"`
	BackgroundColorRGBA     string `json:"backgroundColorRGBA"`
}

func (inst *ImZeroClientConfig) PassthroughArgs(args []string) (argsOut []string) {
	argsOut = args
	add := func(name string, val string) {
		if val != "" {
			argsOut = append(argsOut, "-"+name, val)
		}
	}
	// general
	add("appTitle", inst.AppTitle)
	// "on" or "off"; the client reads anything but "on" as off.
	add("fullscreen", inst.Fullscreen)
	// An index into the windowing system's monitor list. It opens borderless
	// fullscreen on that monitor whatever fullscreen says.
	add("monitor", inst.Monitor)
	add("initialMainWindowWidth", inst.InitialMainWindowWidth)
	add("initialMainWindowHeight", inst.InitialMainWindowHeight)
	// graphics
	add("vsync", inst.Vsync)
	// Hex RRGGBB or RRGGBBAA, no leading '#'. The client clears its root
	// viewport to this; unset, it follows the active theme's panel fill.
	// An alpha below ff also makes the client ask for a transparent
	// window. The client aborts on an argument it does not consume
	// (flags::validate_all_args_used), so this passthrough and the
	// client-side -backgroundColorRGBA flag have to move together.
	add("backgroundColorRGBA", inst.BackgroundColorRGBA)
	return
}

func (inst *ImZeroClientConfig) ToCliFlags(nameTransf config.NameTransformFunc, envVarNameTransf config.NameTransformFunc) []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Category: "general",
			Name:     nameTransf("appTitle"),
			Value:    inst.AppTitle,
		},
		&cli.StringFlag{
			Category: "general",
			Name:     nameTransf("fullscreen"),
			Value:    inst.Fullscreen,
			Usage:    "open fullscreen: on or off",
		},
		&cli.StringFlag{
			Category: "general",
			Name:     nameTransf("monitor"),
			Value:    inst.Monitor,
			Usage:    "open fullscreen on this monitor, an index into the windowing system's list",
		},
		&cli.StringFlag{
			Category: "general",
			Name:     nameTransf("initialMainWindowWidth"),
			Value:    inst.InitialMainWindowWidth,
		},
		&cli.StringFlag{
			Category: "general",
			Name:     nameTransf("initialMainWindowHeight"),
			Value:    inst.InitialMainWindowHeight,
		},
		&cli.StringFlag{
			Category: "graphics",
			Name:     nameTransf("vsync"),
			Value:    inst.Vsync,
			Usage:    "vertical sync: on or off",
		},
		&cli.StringFlag{
			Category: "graphics",
			Name:     nameTransf("backgroundColorRGBA"),
			Value:    inst.BackgroundColorRGBA,
		},
	}
}

func (inst *ImZeroClientConfig) FromContext(ctx context.Context, nameTransf config.NameTransformFunc, cmd *cli.Command) (nMessages int) {
	inst.AppTitle = cmd.String(nameTransf("appTitle"))
	inst.Fullscreen = cmd.String(nameTransf("fullscreen"))
	inst.Monitor = cmd.String(nameTransf("monitor"))
	inst.InitialMainWindowWidth = cmd.String(nameTransf("initialMainWindowWidth"))
	inst.InitialMainWindowHeight = cmd.String(nameTransf("initialMainWindowHeight"))
	inst.Vsync = cmd.String(nameTransf("vsync"))
	inst.BackgroundColorRGBA = cmd.String(nameTransf("backgroundColorRGBA"))
	return inst.Validate(true)
}

func (inst *ImZeroClientConfig) Validate(force bool) (nMessages int) {
	return 0
}

var _ config.ConfigerI = (*ImZeroClientConfig)(nil)

type FontTweakConfig struct {
	Scale         float32
	YOffsetFactor float32
	YOffset       float32
}

type Config struct {
	ImZeroSkiaClientConfig *ImZeroClientConfig

	MainFontTTF     string
	MonoFontTTF     string
	PhosphorFontTTF string
	FallbackFontTTF string
	// BoldFontTTF is the bold face of the main family; empty shows bold
	// text at regular weight. It takes MainFontTweak.
	BoldFontTTF string
	// DiscoverFonts fills the main, bold, mono and fallback faces left empty
	// through fontconfig when the client starts.
	DiscoverFonts        bool
	MainFontTweak        FontTweakConfig
	MonoFontTweak        FontTweakConfig
	PhosphorFontTweak    FontTweakConfig
	FallbackFontTweak    FontTweakConfig
	ClientBinary         string
	ImZeroCmdOutFile     string
	ImZeroCmdInFile      string
	MainFontSizeInPixels float32
}

func fontTweakFlags(nameTransf config.NameTransformFunc, prefix string, tw FontTweakConfig) []cli.Flag {
	scale := float64(tw.Scale)
	if scale == 0 {
		scale = 1.0
	}
	return []cli.Flag{
		&cli.Float64Flag{Name: nameTransf(prefix + "Scale"), Value: scale, Category: "font tweaks"},
		&cli.Float64Flag{Name: nameTransf(prefix + "YOffsetFactor"), Value: float64(tw.YOffsetFactor), Category: "font tweaks"},
		&cli.Float64Flag{Name: nameTransf(prefix + "YOffset"), Value: float64(tw.YOffset), Category: "font tweaks"},
	}
}

func readFontTweak(nameTransf config.NameTransformFunc, cmd *cli.Command, prefix string) FontTweakConfig {
	return FontTweakConfig{
		Scale:         float32(cmd.Float64(nameTransf(prefix + "Scale"))),
		YOffsetFactor: float32(cmd.Float64(nameTransf(prefix + "YOffsetFactor"))),
		YOffset:       float32(cmd.Float64(nameTransf(prefix + "YOffset"))),
	}
}

func composeClientNameTransf(outer config.NameTransformFunc) config.NameTransformFunc {
	if outer == nil {
		return clientPrefixNameTransf
	}
	return func(name string) string {
		return outer(clientPrefixNameTransf(name))
	}
}

func (inst *Config) ToCliFlags(nameTransf config.NameTransformFunc, envVarNameTransf config.NameTransformFunc) []cli.Flag {
	flags := []cli.Flag{
		&cli.StringFlag{
			Name:     nameTransf("mainFontTTF"),
			Value:    inst.MainFontTTF,
			Category: "fonts",
		},
		&cli.StringFlag{
			Name:     nameTransf("monoFontTTF"),
			Value:    inst.MonoFontTTF,
			Category: "fonts",
		},
		&cli.StringFlag{
			Name:     nameTransf("phosphorFontTTF"),
			Value:    inst.PhosphorFontTTF,
			Category: "fonts",
		},
		&cli.StringFlag{
			Name:     nameTransf("fallbackFontTTF"),
			Value:    inst.FallbackFontTTF,
			Category: "fonts",
		},
		&cli.StringFlag{
			Name:     nameTransf("boldFontTTF"),
			Value:    inst.BoldFontTTF,
			Usage:    "bold proportional face; empty shows bold text at regular weight",
			Category: "fonts",
		},
		&cli.BoolFlag{
			Name:     nameTransf("discoverFonts"),
			Value:    true,
			Usage:    "find the main (Noto Sans), bold, mono (a face covering the box-drawing block) and fallback (Noto Sans CJK) faces not named by their flags through fontconfig",
			Category: "fonts",
		},
		&cli.Float64Flag{
			Name:     nameTransf("mainFontSizeInPixels"),
			Value:    float64(inst.MainFontSizeInPixels),
			Category: "fonts",
		},
	}
	flags = slices.Concat(flags,
		fontTweakFlags(nameTransf, "mainFont", inst.MainFontTweak),
		fontTweakFlags(nameTransf, "monoFont", inst.MonoFontTweak),
		fontTweakFlags(nameTransf, "phosphorFont", inst.PhosphorFontTweak),
		fontTweakFlags(nameTransf, "fallbackFont", inst.FallbackFontTweak),
		[]cli.Flag{
			// Derived from the env spec rather than declared here, so the flag
			// carries IMZERO2_CLIENT_BINARY and the two cannot drift (ADR-0009).
			envcli.Flag(imzero2env.ClientBinary, envcli.WithFlagName(nameTransf("clientBinary"))),
			&cli.StringFlag{
				Name:     nameTransf("imZeroCmdOutFile"),
				Value:    inst.ImZeroCmdOutFile,
				Required: false,
			},
			&cli.StringFlag{
				Name:     nameTransf("imZeroCmdInFile"),
				Value:    inst.ImZeroCmdInFile,
				Required: false,
			},
			// Kept hidden so existing scripts passing --clientType egui keep working.
			&cli.StringFlag{
				Name:   nameTransf("clientType"),
				Value:  "egui",
				Hidden: true,
			},
		},
	)
	if inst.ImZeroSkiaClientConfig != nil {
		flags = slices.Concat(flags, inst.ImZeroSkiaClientConfig.ToCliFlags(
			composeClientNameTransf(nameTransf),
			composeClientNameTransf(envVarNameTransf),
		))
	}
	return flags
}

func clientPrefixNameTransf(name string) (newName string) {
	if name == "" {
		return "client"
	}
	return "client" + strings.ToUpper(string(name[0])) + name[1:]
}

func (inst *Config) FromContext(ctx context.Context, nameTransf config.NameTransformFunc, cmd *cli.Command) (nMessages int) {
	inst.MainFontTTF = cmd.String(nameTransf("mainFontTTF"))
	inst.MonoFontTTF = cmd.String(nameTransf("monoFontTTF"))
	inst.PhosphorFontTTF = cmd.String(nameTransf("phosphorFontTTF"))
	inst.FallbackFontTTF = cmd.String(nameTransf("fallbackFontTTF"))
	inst.BoldFontTTF = cmd.String(nameTransf("boldFontTTF"))
	inst.DiscoverFonts = cmd.Bool(nameTransf("discoverFonts"))
	inst.MainFontSizeInPixels = float32(cmd.Float64(nameTransf("mainFontSizeInPixels")))
	inst.MainFontTweak = readFontTweak(nameTransf, cmd, "mainFont")
	inst.MonoFontTweak = readFontTweak(nameTransf, cmd, "monoFont")
	inst.PhosphorFontTweak = readFontTweak(nameTransf, cmd, "phosphorFont")
	inst.FallbackFontTweak = readFontTweak(nameTransf, cmd, "fallbackFont")
	inst.ClientBinary = cmd.String(nameTransf("clientBinary"))
	inst.ImZeroCmdInFile = cmd.String(nameTransf("imZeroCmdInFile"))
	inst.ImZeroCmdOutFile = cmd.String(nameTransf("imZeroCmdOutFile"))
	if inst.ImZeroSkiaClientConfig != nil {
		nMessages = inst.ImZeroSkiaClientConfig.FromContext(ctx, composeClientNameTransf(nameTransf), cmd)
	}
	nMessages += inst.Validate(true)
	return
}

func (inst *Config) Validate(force bool) (nMessages int) {
	if inst.ImZeroSkiaClientConfig != nil {
		nMessages += inst.ImZeroSkiaClientConfig.Validate(force)
	}
	return
}

var _ config.ConfigerI = (*Config)(nil)
