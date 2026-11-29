package chclient

import (
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The request is multipart: the statement and the table are parts of the
// body, the table's structure and format and the settings ride the URL, and
// the value is in the file part only.
func TestQueryExternal_SendsTheTableAsAFilePart(t *testing.T) {
	const marker = "marker-7f3a"
	var gotURL string
	parts := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURL = r.URL.String()
		mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mt != "multipart/form-data" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			p, perr := mr.NextPart()
			if perr != nil {
				break
			}
			b, _ := io.ReadAll(p)
			parts[p.FormName()] = string(b)
		}
		_, _ = w.Write([]byte("1\n"))
	}))
	defer srv.Close()
	c := New(Config{URL: srv.URL + "/"}, nil)
	body, err := c.QueryExternal(context.Background(), "SELECT count() FROM words", []ExternalTable{
		{Name: "words", Structure: "w String", Format: "TSV", Body: strings.NewReader(marker + "\n")},
	}, map[string]string{"max_threads": "1"})
	require.NoError(t, err)
	_ = body.Close()
	assert.Equal(t, "SELECT count() FROM words", parts["query"])
	assert.Equal(t, marker+"\n", parts["words"])
	assert.Contains(t, gotURL, "words_structure=w+String")
	assert.Contains(t, gotURL, "words_format=TSV")
	assert.Contains(t, gotURL, "max_threads=1")
	assert.NotContains(t, gotURL, marker)
}

// A refusal that quotes the input reaches the caller as the code and the
// exception name only.
func TestQueryExternal_ErrorWithholdsTheExcerpt(t *testing.T) {
	const marker = "SECRET_NAME"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-ClickHouse-Exception-Code", "27")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("Code: 27. DB::Exception: Cannot parse input: expected '\\t' before: '(" + marker + ") x': (at row 1)\n: (CANNOT_PARSE_INPUT_ASSERTION_FAILED) (version 26.8.1.1)"))
	}))
	defer srv.Close()
	c := New(Config{URL: srv.URL + "/"}, nil)
	_, err := c.QueryExternal(context.Background(), "SELECT n FROM t", []ExternalTable{
		{Name: "t", Structure: "n UInt64", Format: "TSV", Body: strings.NewReader("(" + marker + ") x\n")},
	}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Code: 27 (CANNOT_PARSE_INPUT_ASSERTION_FAILED)")
	assert.NotContains(t, err.Error(), marker)
	assert.NotContains(t, strings.ToLower(err.Error()), strings.ToLower(marker))
}

// A table name that is not an identifier, a name given twice, and a setting
// that would name a table's parameter are refused before anything is sent.
func TestQueryExternal_RefusesBadNames(t *testing.T) {
	c := New(Config{URL: "http://127.0.0.1:1/"}, &http.Client{})
	for _, tc := range []struct {
		tables   []ExternalTable
		settings map[string]string
	}{
		{tables: []ExternalTable{{Name: "a b", Structure: "x String", Format: "TSV", Body: strings.NewReader("")}}},
		{tables: []ExternalTable{
			{Name: "t", Structure: "x String", Format: "TSV", Body: strings.NewReader("")},
			{Name: "t", Structure: "x String", Format: "TSV", Body: strings.NewReader("")},
		}},
		{tables: []ExternalTable{{Name: "t", Structure: "x String", Format: "TSV", Body: strings.NewReader("")}}, settings: map[string]string{"t_format": "CSV"}},
	} {
		_, err := c.QueryExternal(context.Background(), "SELECT 1", tc.tables, tc.settings)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "do:", "refused before the request")
	}
}

func TestExceptionCode(t *testing.T) {
	assert.Equal(t, "Code: 62", exceptionCode("", []byte("Code: 62. DB::Exception: Syntax error")))
	assert.Equal(t, "Code: 47 (UNKNOWN_IDENTIFIER)", exceptionCode("47", []byte("Code: 47. DB::Exception: (DECOY) ... (UNKNOWN_IDENTIFIER) (version 26.8.1.1)")))
	assert.NotContains(t, exceptionCode("", []byte("garbage")), "garbage")
}
