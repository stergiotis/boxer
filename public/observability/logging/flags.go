package logging

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/mattn/go-isatty"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/config/env/envcli"
	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/observability/vcs"
	"github.com/urfave/cli/v3"
)

type cborConsolePrinter struct {
	decMode   cbor.DecMode
	diagMode  cbor.DiagMode
	threshold int
}

func newCborConsolePrinter(threshold int) (inst *cborConsolePrinter, err error) {
	var diagMode cbor.DiagMode
	var decMode cbor.DecMode
	decMode, err = cbor.DecOptions{}.DecMode()
	if err != nil {
		err = eh.Errorf("unable to create cbor decoding mode: %w", err)
		return
	}
	diagMode, err = cbor.DiagOptions{
		ByteStringEncoding:      0,
		ByteStringHexWhitespace: false,
		ByteStringText:          false,
		ByteStringEmbeddedCBOR:  false,
		CBORSequence:            false,
		FloatPrecisionIndicator: false,
		MaxNestedLevels:         0,
		MaxArrayElements:        0,
		MaxMapPairs:             0,
	}.DiagMode()
	if err != nil {
		err = eh.Errorf("unable to create cbor diag mode: %w", err)
		return
	}
	inst = &cborConsolePrinter{
		decMode:   decMode,
		diagMode:  diagMode,
		threshold: threshold,
	}
	return
}

func (inst *cborConsolePrinter) prettyPrintToString(cbor []byte) (s string, err error) {
	s, err = inst.diagMode.Diagnose(cbor)
	if err != nil {
		return
	}
	if inst.threshold > 0 && len(s) > inst.threshold {
		var a any
		err = inst.decMode.Unmarshal(cbor, &a)
		if err != nil {
			return
		}
		b, jerr := json.Marshal(a,
			json.DefaultOptionsV2(),
			jsontext.Multiline(true),
			jsontext.WithIndent("  "),
			jsontext.EscapeForHTML(false),
			jsontext.EscapeForJS(false),
		)
		if jerr == nil {
			s = string(b)
		} else {
			s = fmt.Sprintf("%#v", a)
		}
		return
	}
	return
}

func formatFieldValue(i any, pp *cborConsolePrinter) (s string) {
	var err error
	switch it := i.(type) {
	case []byte:
		ss := string(it)
		if containsEmbeddedCborJson(ss) {
			var b []byte
			b, err = unpackEmbeddedCborJson(ss)
			if err != nil {
				return ss
			}
			s, err = pp.prettyPrintToString(b)
			if err != nil {
				return ss
			}
			return s
		}
		return ss
	case string:
		if containsEmbeddedCbor(it) {
			var b []byte
			b, err = unpackEmbeddedCbor(it)
			if err != nil {
				return it
			}
			s, err = pp.prettyPrintToString(b)
			if err != nil {
				return it
			}
			return s
		}
		return it
	}

	return fmt.Sprintf("%v", i)
}

// consoleCborThreshold bounds the CBOR-diagnostic pretty-printer used by
// the console writer: a diagnosis shorter than this prints inline, a
// longer one falls back to indented JSON (see cborConsolePrinter).
const consoleCborThreshold = 70

// NewConsoleWriter builds the human-readable zerolog ConsoleWriter used
// for --logFormat=console. Under binary_log the writer decodes each CBOR
// event itself via zerologCborToJson before zerolog sees it, and expands
// embedded `data:application/cbor;base64,…` blobs (from RawCBOR fields)
// back into readable diagnostic or indented JSON text.
func NewConsoleWriter(out io.Writer, noColor bool) (cw ConsoleWriter, err error) {
	var pp *cborConsolePrinter
	pp, err = newCborConsolePrinter(consoleCborThreshold)
	if err != nil {
		err = eh.Errorf("unable to create cbor console printer: %w", err)
		return
	}
	fv := func(i any) string {
		return formatFieldValue(i, pp)
	}
	cw = ConsoleWriter{ConsoleWriter: zerolog.ConsoleWriter{
		Out:                 out,
		NoColor:             noColor,
		FormatFieldValue:    fv,
		FormatErrFieldValue: fv,
		FieldsExclude:       []string{zerolog.ErrorFieldName},
		FormatExtra:         eh.ConsoleFormatErrorExtra(!noColor),
		TimeFormat:          time.RFC3339,
	}}
	return
}

// ConsoleWriter is zerolog's ConsoleWriter with its own reading of a
// binary_log event: a CBOR event is turned into JSON by zerologCborToJson
// rather than by zerolog's decoder, which printed unsigned integers at or
// above 2⁶³ as negative numbers. JSON events pass through unchanged, and an
// event the transcoder cannot read goes to zerolog as it came.
type ConsoleWriter struct {
	zerolog.ConsoleWriter
}

func (inst ConsoleWriter) Write(p []byte) (n int, err error) {
	q := p
	if len(p) > 0 && p[0] > 0x7f { // zerolog's test for a binary event
		if j, jerr := zerologCborToJson(p); jerr == nil {
			q = j
		}
	}
	_, err = inst.ConsoleWriter.Write(q)
	if err != nil {
		return
	}
	n = len(p)
	return
}

var _ io.Writer = ConsoleWriter{}

// NewFormatWriter builds the operator-facing writer for `format`,
// wrapping `out`.
func NewFormatWriter(format string, out io.Writer, noColor bool) (w io.Writer, err error) {
	switch format {
	case "console":
		return NewConsoleWriter(out, noColor)
	case "diag":
		return NewCborDiagLogger(asStringWriter(out)), nil
	case "json":
		l := NewJsonIndentLogger(out)
		l.Indent = ""
		l.Prefix = ""
		return l, nil
	case "json-indent":
		l := NewJsonIndentLogger(out)
		l.Indent = "  "
		l.Prefix = ""
		return l, nil
	case "cbor", "default":
		return out, nil
	default:
		return nil, eb.Build().Str("format", format).Errorf("unhandled log format (Allowed/switch drift)")
	}
}

func asStringWriter(w io.Writer) io.StringWriter {
	if sw, ok := w.(io.StringWriter); ok {
		return sw
	}
	return stringWriterAdapter{w: w}
}

type stringWriterAdapter struct{ w io.Writer }

func (s stringWriterAdapter) WriteString(str string) (int, error) {
	return s.w.Write([]byte(str))
}

var operatorWriter atomic.Pointer[io.Writer]

func setOperatorWriter(w io.Writer) {
	if w == nil {
		operatorWriter.Store(nil)
		return
	}
	operatorWriter.Store(&w)
}

// OperatorWriter returns the writer Apply configured for operator-facing
// output: the same --logFormat, --logFile destination, and --logColor as
// the primary logger. Returns nil if Apply has not run.
func OperatorWriter() io.Writer {
	p := operatorWriter.Load()
	if p == nil {
		return nil
	}
	return *p
}

var (
	logFileMu   sync.Mutex
	openLogFile *os.File
)

func replaceOpenLogFile(f *os.File) {
	logFileMu.Lock()
	prev := openLogFile
	openLogFile = f
	logFileMu.Unlock()
	if prev != nil {
		_ = prev.Close()
	}
}

// Close closes the log file opened by Apply (if any) and resets the tracked
// handle. Safe to call multiple times or when logging routes to stderr.
//
// Call it after the last log line, which in a cli program is after Run
// returned and its error was logged: an After hook runs before that, and a
// file closed there loses the line that says why the program failed.
func Close() (err error) {
	logFileMu.Lock()
	f := openLogFile
	openLogFile = nil
	logFileMu.Unlock()
	if f != nil {
		err = f.Close()
	}
	return
}

func SetupConsoleLogger(w io.Writer) (err error) {
	zerolog.ErrorMarshalFunc = eh.ErrorMarshalFuncHuman
	var cw ConsoleWriter
	cw, err = NewConsoleWriter(w, false)
	if err != nil {
		return
	}
	log.Logger = log.Output(cw)
	return
}

// Environment variable declarations for the logging subsystem.
// Registered with the boxer-wide registry per ADR-0009.
var (
	// LogFile is the BOXER_LOG_FILE env-var spec.
	LogFile = env.NewString(env.Spec{
		Name:        "BOXER_LOG_FILE",
		Description: "path to the log file; empty or \"-\" routes to stderr",
		Category:    env.CategoryObservability,
		CliFlagName: "logFile",
	})

	// LogCaller is the BOXER_LOG_CALLER env-var spec.
	LogCaller = env.NewBool(env.Spec{
		Name:        "BOXER_LOG_CALLER",
		Description: "include caller file:line in log records",
		Category:    env.CategoryObservability,
		CliFlagName: "logCaller",
	})

	// LogOsHostOnStart is the BOXER_LOG_OS_HOST_ON_START env-var spec.
	LogOsHostOnStart = env.NewBool(env.Spec{
		Name:        "BOXER_LOG_OS_HOST_ON_START",
		Description: "log the host name on application startup",
		Category:    env.CategoryObservability,
		CliFlagName: "logOsHostOnStart",
	})

	// LogOsArgsOnStart is the BOXER_LOG_OS_ARGS_ON_START env-var spec.
	LogOsArgsOnStart = env.NewBool(env.Spec{
		Name:        "BOXER_LOG_OS_ARGS_ON_START",
		Description: "log os.Args on application startup",
		Category:    env.CategoryObservability,
		CliFlagName: "logOsArgsOnStart",
	})

	// LogOsPidOnStart is the BOXER_LOG_OS_PID_ON_START env-var spec.
	LogOsPidOnStart = env.NewBool(env.Spec{
		Name:        "BOXER_LOG_OS_PID_ON_START",
		Description: "log the OS process id on application startup",
		Category:    env.CategoryObservability,
		CliFlagName: "logOsPidOnStart",
	})

	// LogVcsRevisionOnStart is the BOXER_LOG_VCS_REVISION_ON_START env-var spec.
	LogVcsRevisionOnStart = env.NewBool(env.Spec{
		Name:        "BOXER_LOG_VCS_REVISION_ON_START",
		Description: "log the VCS revision on application startup",
		Category:    env.CategoryObservability,
		CliFlagName: "logVcsRevisionOnStart",
	})

	// LogModuleInfoOnStart is the BOXER_LOG_MODULE_INFO_ON_START env-var spec.
	LogModuleInfoOnStart = env.NewBool(env.Spec{
		Name:        "BOXER_LOG_MODULE_INFO_ON_START",
		Description: "log the Go module info on application startup",
		Category:    env.CategoryObservability,
		CliFlagName: "logModuleInfoOnStart",
	})

	// LogCorrelationId is the BOXER_LOG_CORRELATION_ID env-var spec.
	LogCorrelationId = env.NewString(env.Spec{
		Name:        "BOXER_LOG_CORRELATION_ID",
		Description: "optional external correlation id attached to log records (empty omits the field)",
		Category:    env.CategoryObservability,
		CliFlagName: "logCorrelationId",
	})

	// LogLevel is the BOXER_LOG_LEVEL env-var spec.
	LogLevel = env.NewCategorialString(env.Spec{
		Name:        "BOXER_LOG_LEVEL",
		Default:     "info",
		Description: "zerolog level",
		Category:    env.CategoryObservability,
		CliFlagName: "logLevel",
	}, []string{"trace", "debug", "info", "warn", "error", "fatal", "panic"})

	// LogFormat is the BOXER_LOG_FORMAT env-var spec.
	LogFormat = env.NewCategorialString(env.Spec{
		Name:        "BOXER_LOG_FORMAT",
		Default:     "json",
		Description: "log output format",
		Category:    env.CategoryObservability,
		CliFlagName: "logFormat",
	}, []string{"default", "console", "diag", "json", "json-indent", "cbor"})

	// LogColor is the BOXER_LOG_COLOR env-var spec.
	LogColor = env.NewBool(env.Spec{
		Name:        "BOXER_LOG_COLOR",
		Default:     "true",
		Description: "colorize console log output (auto-detects TTY when unset; off for file destinations)",
		Category:    env.CategoryObservability,
		CliFlagName: "logColor",
	})
)

// LoggingFlags is the flag set a main mounts. A urfave/cli v3 flag keeps its
// parsed state after a run, so a caller that runs a command more than once in
// one process takes a fresh set from [NewLoggingFlags] per run.
var LoggingFlags = NewLoggingFlags()

// NewLoggingFlags returns a fresh instance of every logging flag.
func NewLoggingFlags() []cli.Flag {
	return []cli.Flag{
		envcli.Flag(LogFile),
		envcli.Flag(LogCaller),
		envcli.Flag(LogOsHostOnStart),
		envcli.Flag(LogOsArgsOnStart),
		envcli.Flag(LogOsPidOnStart),
		envcli.Flag(LogVcsRevisionOnStart),
		envcli.Flag(LogModuleInfoOnStart),
		envcli.Flag(LogCorrelationId),
		envcli.Flag(LogLevel),
		envcli.Flag(LogFormat),
		envcli.Flag(LogColor),
	}
}

func resolveBoolFlag(cmd *cli.Command, name string, v *env.BoolVar) bool {
	if cmd != nil && cmd.IsSet(name) {
		return cmd.Bool(name)
	}
	return v.Get()
}

func resolveStringFlag(cmd *cli.Command, name string, v *env.StringVar) string {
	if cmd != nil && cmd.IsSet(name) {
		return cmd.String(name)
	}
	return v.Get()
}

// Apply configures zerolog from the parsed command line. Wire it as the
// root cli.Command's Before so it runs for every invocation regardless of which
// flags the user supplied.
//
// Order of effects: writer → global level → caller frame → correlation
// id → "application startup" record. The startup record is emitted
// only when at least one of the host/pid/args/vcs/module flags is set.
//
// The returned context is ctx itself, so a caller may pass it on.
func Apply(ctx context.Context, cmd *cli.Command) (ctxOut context.Context, err error) {
	ctxOut = ctx
	if err = applyWriter(ctx, cmd); err != nil {
		return
	}
	if err = applyLevel(ctx, cmd); err != nil {
		return
	}
	if resolveBoolFlag(cmd, "logCaller", LogCaller) {
		log.Logger = log.Logger.With().Caller().Logger()
	}
	applyCorrelationId(ctx, cmd)
	if err = emitStartupRecord(ctx, cmd); err != nil {
		return
	}
	err = checkEnviron()
	return
}

var registrationOnce sync.Once

// checkEnviron warns of environment variables nothing reads. It fails for a
// retired one that cannot be ignored without harm.
func checkEnviron() (err error) {
	registrationOnce.Do(func() {
		if regErr := env.RegistrationErrors(); regErr != nil {
			log.Error().Err(regErr).Msg("environment variables declared twice with different specs; the first declaration of each is in effect")
		}
		if declErr := extbin.DeclarationErrors(); declErr != nil {
			log.Error().Err(declErr).Msg("external programs name environment variables no package declares; resolving such a program fails")
		}
	})
	for _, f := range env.CheckProcessEnvironOnce() {
		switch f.Kind {
		case env.EnvFindingRetired:
			if f.Stops {
				if err == nil {
					err = eb.Build().Str("variable", f.Name).Str("replacedBy", f.Retired.ReplacedBy).Str("since", f.Retired.Since).
						Errorf("a retired environment variable is set and cannot be ignored; set its replacement instead")
				}
				continue
			}
			ev := log.Warn().Str("variable", f.Name).Str("since", f.Retired.Since)
			if f.Retired.ReplacedBy != "" {
				ev.Str("replacedBy", f.Retired.ReplacedBy).Msg("a retired environment variable is set and is ignored; set its replacement instead")
			} else {
				ev.Msg("a retired environment variable is set and is ignored; nothing replaces it")
			}
		case env.EnvFindingUnregistered:
			log.Warn().Str("variable", f.Name).Msg("an environment variable in a boxer namespace is set that no package declares; it is ignored (doc/env-vars.md lists the declared ones)")
		}
	}
	return
}

func applyWriter(ctx context.Context, cmd *cli.Command) (err error) {
	format := ""
	if cmd != nil {
		format = cmd.String("logFormat")
	}
	if format == "" {
		format = LogFormat.Get()
	} else if !LogFormat.IsAllowed(format) {
		return eb.Build().Str("format", format).Strs("allowed", LogFormat.Allowed()).
			Errorf("invalid --logFormat value")
	}

	if format == "cbor" && !hasBinaryLog {
		return eb.Build().Str("format", format).Errorf("cbor logging unavailable: build did not include the binary_log build tag")
	}

	logFile := resolveStringFlag(cmd, "logFile", LogFile)
	var dest io.Writer
	var openedFile *os.File
	destIsFile := false
	if logFile == "" || logFile == "-" {
		dest = os.Stderr
	} else {
		var f *os.File
		f, err = os.OpenFile(logFile, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o666)
		if err != nil {
			return eb.Build().Str("logFile", logFile).Errorf("unable to open log file: %w", err)
		}
		dest = f
		openedFile = f
		destIsFile = true
	}

	noColor := resolveNoColor(ctx, cmd, destIsFile)

	var w io.Writer
	w, err = NewFormatWriter(format, dest, noColor)
	if err != nil {
		if openedFile != nil {
			_ = openedFile.Close()
		}
		return eb.Build().Str("logger", format).Errorf("unable to setup logger: %w", err)
	}
	if format == "console" {
		zerolog.ErrorMarshalFunc = eh.ErrorMarshalFuncHuman
	}
	replaceOpenLogFile(openedFile)
	log.Logger = log.Output(w)
	setOperatorWriter(w)
	return
}

func resolveNoColor(ctx context.Context, cmd *cli.Command, destIsFile bool) bool {
	if destIsFile {
		return true
	}
	if cmd != nil && cmd.IsSet("logColor") {
		return !cmd.Bool("logColor")
	}
	if _, set := LogColor.Lookup(); set {
		return !LogColor.Get()
	}
	return !isatty.IsTerminal(os.Stderr.Fd())
}

func applyLevel(ctx context.Context, cmd *cli.Command) (err error) {
	level := ""
	if cmd != nil {
		level = cmd.String("logLevel")
	}
	if level == "" {
		level = LogLevel.Get()
	} else if !LogLevel.IsAllowed(level) {
		return eb.Build().Str("level", level).Strs("allowed", LogLevel.Allowed()).
			Errorf("invalid --logLevel value")
	}
	var lvl zerolog.Level
	switch level {
	case "trace":
		lvl = zerolog.TraceLevel
	case "debug":
		lvl = zerolog.DebugLevel
	case "info":
		lvl = zerolog.InfoLevel
	case "warn":
		lvl = zerolog.WarnLevel
	case "error":
		lvl = zerolog.ErrorLevel
	case "fatal":
		lvl = zerolog.FatalLevel
	case "panic":
		lvl = zerolog.PanicLevel
	default:
		return eb.Build().Str("level", level).Errorf("unhandled log level (Allowed/switch drift)")
	}
	zerolog.SetGlobalLevel(lvl)
	return
}

func applyCorrelationId(ctx context.Context, cmd *cli.Command) {
	id := resolveStringFlag(cmd, "logCorrelationId", LogCorrelationId)
	if id == "" {
		return
	}
	log.Logger = log.Logger.With().Str("correlationId", id).Logger()
}

func emitStartupRecord(ctx context.Context, cmd *cli.Command) (err error) {
	o := zerolog.Dict()
	any := false
	if resolveBoolFlag(cmd, "logOsHostOnStart", LogOsHostOnStart) {
		var host string
		host, err = os.Hostname()
		if err != nil {
			return eb.Build().Errorf("unable to use -logOsHostOnStart: %w", err)
		}
		o = o.Str("host", host)
		any = true
	}
	if resolveBoolFlag(cmd, "logOsPidOnStart", LogOsPidOnStart) {
		o = o.Int("pid", os.Getpid())
		any = true
	}
	if resolveBoolFlag(cmd, "logOsArgsOnStart", LogOsArgsOnStart) {
		o = o.Strs("args", os.Args)
		any = true
	}
	if resolveBoolFlag(cmd, "logVcsRevisionOnStart", LogVcsRevisionOnStart) {
		var rev string
		var mod bool
		rev, mod, err = vcs.GetVcsRevision()
		if err != nil {
			return eb.Build().Errorf("unable to use -logVcsRevisionOnStart: %w", err)
		}
		o = o.Str("vcsRevision", rev).Bool("vcsModified", mod)
		any = true
	}
	if resolveBoolFlag(cmd, "logModuleInfoOnStart", LogModuleInfoOnStart) {
		mod := vcs.ModuleInfo()
		if mod == vcs.NoBuildInfo {
			return eb.Build().Errorf("unable to use -logModuleInfoOnStart: no build information available")
		}
		o = o.Str("moduleInfo", mod)
		any = true
	}
	if any {
		log.Info().Dict("boxer", zerolog.Dict().Dict("startup", o)).Msg("application startup")
	}
	return
}
