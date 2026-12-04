// Package appbooktest is the corpus gate of a book (ADR-0415): the test a
// package that ships documents, or one that owns a family, runs so that a
// document which would not mint does not ship.
package appbooktest

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
)

// Corpus requires that every document of every book registered under kind
// in appbook.Default mints: its family accepts it, its file name is a slug
// no other document of the kind carries, and its manifest validates. It
// answers the documents for what a family checks beyond that. The test
// binary must link the kind's family and the books: both register at
// package initialisation.
func Corpus(t testing.TB, kind app.KindE) (docs []appbook.Checked) {
	t.Helper()
	require.NotEmpty(t, appbook.Default.Books(kind), "no book of kind %s is registered", kind)
	docs, errs := appbook.Default.Check(kind, "")
	require.Empty(t, errs, "every committed document of kind %s mints", kind)
	require.NotEmpty(t, docs, "the books of kind %s hold no document", kind)
	return
}

// Book is [Corpus] for one book: what a package that ships a book calls on
// its own. It requires the book to hold a document.
func Book(t testing.TB, kind app.KindE, bookId string) (docs []appbook.Checked) {
	t.Helper()
	docs, errs := appbook.Default.Check(kind, bookId)
	require.Empty(t, errs, "every document of book %s mints", bookId)
	require.NotEmpty(t, docs, "book %s holds no document of kind %s", bookId, kind)
	return
}
