package eh

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/rs/zerolog"
)

func TestErrorMarshalFuncHuman(t *testing.T) {
	err := New("connection refused")
	result := ErrorMarshalFuncHuman(err)

	s, ok := result.(string)
	if !ok {
		t.Fatalf("expected string, got %T", result)
	}
	if !strings.Contains(s, "connection refused") {
		t.Fatal("expected error message in output")
	}
	if !strings.Contains(s, "Error:") {
		t.Fatal("expected 'Error:' prefix")
	}
}

func TestErrorMarshalFuncHuman_InLogger(t *testing.T) {
	origMarshal := zerolog.ErrorMarshalFunc
	defer func() { zerolog.ErrorMarshalFunc = origMarshal }()

	zerolog.ErrorMarshalFunc = ErrorMarshalFuncHuman

	var buf bytes.Buffer
	logger := zerolog.New(&buf)

	inner := New("db timeout")
	outer := Errorf("query failed: %w", inner)
	logger.Error().Err(outer).Msg("request failed")

	rec := decodeZerologRecord(t, buf.Bytes())
	errStr, _ := rec["error"].(string)
	if !strings.Contains(errStr, "query failed") {
		t.Fatalf("expected error message in output: %q", errStr)
	}
	if !strings.Contains(errStr, "cause:") {
		t.Fatalf("expected 'cause:' in formatted error: %q", errStr)
	}
}

func TestConsoleFormatErrorExtra_NoError(t *testing.T) {
	fn := ConsoleFormatErrorExtra(false)
	var buf bytes.Buffer
	evt := map[string]any{
		"message": "hello",
	}
	err := fn(evt, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Fatal("expected no output when no error field")
	}
}

func TestConsoleFormatErrorExtra_SimpleString(t *testing.T) {
	fn := ConsoleFormatErrorExtra(false)
	var buf bytes.Buffer
	evt := map[string]any{
		zerolog.ErrorFieldName: "simple error",
	}
	err := fn(evt, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Error: simple error") {
		t.Fatalf("expected simple error to render in extra block, got: %q", buf.String())
	}
	if strings.Contains(buf.String(), "\033[") {
		t.Fatalf("expected no ANSI codes when useColor=false, got: %q", buf.String())
	}

	var colorBuf bytes.Buffer
	err = ConsoleFormatErrorExtra(true)(evt, &colorBuf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(colorBuf.String(), "\033[") {
		t.Fatalf("expected ANSI codes when useColor=true, got: %q", colorBuf.String())
	}
}

func TestConsoleFormatErrorExtra_FormattedString(t *testing.T) {
	fn := ConsoleFormatErrorExtra(false)
	var buf bytes.Buffer

	formatted := "Error: query failed\n└── cause: connection refused\n    at Connect (db.go:15)"
	evt := map[string]any{
		zerolog.ErrorFieldName: formatted,
	}
	err := fn(evt, &buf)
	if err != nil {
		t.Fatal(err)
	}
	output := buf.String()
	if !strings.Contains(output, "query failed") {
		t.Fatal("expected formatted error in extra block")
	}
	if !strings.Contains(output, "cause:") {
		t.Fatal("expected cause in extra block")
	}
}

func TestConsoleFormatErrorExtra_FullIntegration(t *testing.T) {
	origMarshal := zerolog.ErrorMarshalFunc
	defer func() { zerolog.ErrorMarshalFunc = origMarshal }()

	zerolog.ErrorMarshalFunc = ErrorMarshalFuncHuman

	var buf bytes.Buffer
	writer := zerolog.ConsoleWriter{
		Out:           &buf,
		NoColor:       true,
		FieldsExclude: []string{zerolog.ErrorFieldName},
		FormatExtra:   ConsoleFormatErrorExtra(false),
	}
	logger := zerolog.New(writer)

	inner := New("connection refused")
	outer := Errorf("query failed: %w", inner)
	logger.Error().Err(outer).Str("user", "alice").Msg("request failed")

	output := buf.String()
	if !strings.Contains(output, "request failed") {
		t.Fatal("expected log message")
	}
	if !strings.Contains(output, "user=alice") {
		t.Fatal("expected field in output")
	}
	if !strings.Contains(output, "cause:") {
		t.Fatal("expected formatted error block")
	}
}

func TestConsoleFormatErrorExtra_MarshaledError(t *testing.T) {
	origMarshal := zerolog.ErrorMarshalFunc
	defer func() { zerolog.ErrorMarshalFunc = origMarshal }()
	zerolog.ErrorMarshalFunc = MarshalError

	var buf bytes.Buffer
	writer := zerolog.ConsoleWriter{
		Out:           &buf,
		NoColor:       true,
		FieldsExclude: []string{zerolog.ErrorFieldName},
		FormatExtra:   ConsoleFormatErrorExtra(false),
	}
	logger := zerolog.New(writer)
	data, _ := cbor.Marshal(map[string]string{"table": "users"})
	inner := ErrorfWithData(data, "operation not supported")
	outer := Errorf("store unavailable: %w", Errorf("allocate: %w", inner))
	logger.Warn().Err(outer).Msg("service start failed")

	output := buf.String()
	for _, want := range []string{
		"service start failed",
		"Error: store unavailable",
		"cause: allocate",
		"cause: operation not supported",
		"eh_format_zerolog_test.go",
		`data: {"table": "users"}`,
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("expected %q in output:\n%s", want, output)
		}
	}
}

func TestConsoleFormatErrorExtra_MarshaledTreeAndStackDropped(t *testing.T) {
	origMarshal := zerolog.ErrorMarshalFunc
	defer func() { zerolog.ErrorMarshalFunc = origMarshal }()
	zerolog.ErrorMarshalFunc = MarshalError

	e1 := New("disk full")
	e2 := errors.New("context canceled")
	outer := Errorf("batch failed: %w", errors.Join(e1, e2))

	var buf bytes.Buffer
	writer := zerolog.ConsoleWriter{
		Out:           &buf,
		NoColor:       true,
		FieldsExclude: []string{zerolog.ErrorFieldName},
		FormatExtra:   ConsoleFormatErrorExtra(false),
	}
	logger := zerolog.New(writer)
	logger.Error().Err(outer).Msg("storage failure")
	out := buf.String()
	for _, want := range []string{"batch failed", "disk full", "context canceled"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in output:\n%s", want, out)
		}
	}

	m := map[string]any{
		StackDroppedFieldName: true,
		"streams": []any{
			map[string]any{
				"no-stack": []any{
					map[string]any{"msg": "outer", "id": float64(1_000_000)},
				},
			},
		},
	}
	rendered, ok := formatMarshaledError(m, false)
	if !ok {
		t.Fatal("expected formatMarshaledError to succeed for large float64 id")
	}
	if !strings.Contains(rendered, "outer") || !strings.Contains(rendered, "stack dropped") {
		t.Fatalf("unexpected rendering: %q", rendered)
	}
}

func TestFormatMarshaledError_OtherShapes(t *testing.T) {
	for _, m := range []map[string]any{
		{},
		{"streams": "not an array"},
		{"streams": []any{map[string]any{"s": []any{map[string]any{"func": "f"}}}}},
	} {
		if s, ok := formatMarshaledError(m, false); ok {
			t.Fatalf("expected no rendering for %v, got %q", m, s)
		}
	}
}
