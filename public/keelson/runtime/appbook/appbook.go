// Package appbook holds the books whose documents mint launcher entries, and
// the families that mint them (ADR-0415).
//
// A book is a file system of markdown documents on one subject. A family is
// the minter of one manifest kind: it reads a document and answers the
// manifest and the constructor of the app the document becomes. The two
// meet here and nowhere else: a package that ships documents registers a
// book under a kind and imports no app, and a package that owns a kind
// registers its family and knows no book.
//
// [MintDefault] mints every registered book once per process. What it
// minted is the catalog: [Lookup] and [Find] answer where a launcher entry
// came from without parsing a book, and [Resolve] reads a document and the
// files beside it back from a [Ref].
package appbook

import (
	"context"
	"errors"
	"io/fs"
	"regexp"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// SlugPattern is the shape of a document's slug in every family: the file's
// name in its book without the suffix, the key of a stored document, and the
// tail of the minted app id. A slug is public once it ships.
var SlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// DocSuffix is what a document's file name ends in.
const DocSuffix = ".md"

// ErrNotADocument is a minter's answer for a file of a book that is not one
// of its documents: a prose page, a markdown file that holds no record. The
// file is passed over and nothing is reported.
var ErrNotADocument = errors.New("the file is not a document of this family")

// ErrNoDocument is [Registry.Resolve]'s answer for a reference no registered
// book holds.
var ErrNoDocument = errors.New("no registered book holds this document")

// OriginE says where a minted document came from.
type OriginE uint8

const (
	// OriginBook is a document of a registered book: committed, reviewed.
	OriginBook OriginE = 1
	// OriginStored is a document a store keeps: written while the host ran.
	OriginStored OriginE = 2
)

// AllOrigins lists every origin.
var AllOrigins = []OriginE{OriginBook, OriginStored}

// String is the origin as a table over the catalog spells it.
func (inst OriginE) String() (s string) {
	switch inst {
	case OriginBook:
		s = "book"
	case OriginStored:
		s = "stored"
	default:
		s = "unknown"
	}
	return
}

// Ref names a committed document: the kind its family mints, the id of its
// book and its path in the book. The zero value names nothing.
type Ref struct {
	Kind app.KindE `json:"kind,omitempty"`
	Book string    `json:"book,omitempty"`
	Path string    `json:"path,omitempty"`
}

// Provenance is the reference as a window's header words it: the book and
// the path.
func (inst Ref) Provenance() (s string) { return inst.Book + " · " + inst.Path }

// IsZero reports whether the reference names nothing.
func (inst Ref) IsZero() (zero bool) { return inst.Book == "" && inst.Path == "" }

// Document is one markdown file of a book, as a minter reads it.
type Document struct {
	Ref
	// Slug is the file's name without [DocSuffix]. It is checked against
	// [SlugPattern] after the minter accepted the file, so a prose page may
	// carry any name.
	Slug string
	// Text is the file's bytes.
	Text []byte
	// Files is the document's directory in the book: what a document names
	// beside itself is read from here.
	Files fs.FS
	// Root is the book's root, for a family that addresses from it.
	Root fs.FS
	// Topics is the book's classification, for a document that names none.
	Topics []app.TopicT
}

// Minted is what a minter makes of a document.
type Minted struct {
	// Manifest is the launcher entry. The registry validates it.
	Manifest app.Manifest
	// Ctor builds the app the entry opens.
	Ctor app.AppCtor
	// Registered, when set, runs after the app registry accepted the
	// manifest: where a family records what it needs to open the entry.
	Registered func()
}

// MinterI is what a family supplies: how one document becomes an app.
type MinterI interface {
	// Mint reads doc. It answers [ErrNotADocument], wrapped or bare, for a
	// file that is not one of the family's documents, and any other error
	// for a document it refuses.
	Mint(doc Document) (m Minted, err error)
}

// BaseTextI is a minter whose documents wrap a text the family's base tool
// works on: an applet's buffer. [Registry.BaseText] reads it, so the base
// tool opens a document of the family without importing the family.
type BaseTextI interface {
	// BaseText is the text of doc the base tool opens.
	BaseText(doc Document) (text string, err error)
}

// StoredI is the read side of a family's store, as the catalog needs it to
// read a stored entry back: the documents the store minted, and each as it
// was saved.
type StoredI interface {
	Slugs() (slugs []string)
	Read(ctx context.Context, slug string) (doc []byte, found bool, err error)
}

// ErrNoBaseText is [Registry.BaseText]'s answer for an entry whose family
// names no text for a base tool.
var ErrNoBaseText = errors.New("the family names no text a base tool opens")

// BookObserverI is a minter that is told of each book of its kind before
// the book's documents are minted, once per book.
type BookObserverI interface {
	BookRegistered(id string, fsys fs.FS) (err error)
}

// MinterFunc adapts a function to [MinterI].
type MinterFunc func(doc Document) (m Minted, err error)

// Mint implements [MinterI].
func (inst MinterFunc) Mint(doc Document) (m Minted, err error) { return inst(doc) }

// Family is the minter of one manifest kind.
type Family struct {
	// Kind is the kind every manifest of the family carries, and the key
	// books are registered under.
	Kind app.KindE
	// Minter reads the family's documents.
	Minter MinterI
}

// Entry is one minted document in the catalog.
type Entry struct {
	AppId  app.AppIdT
	Kind   app.KindE
	Origin OriginE
	// Book and Path name the document in its book; both are empty for a
	// stored one.
	Book string
	Path string
	Slug string
}

// Ref is the reference of a committed entry, zero for a stored one.
func (inst Entry) Ref() (ref Ref) {
	if inst.Origin != OriginBook {
		return
	}
	return Ref{Kind: inst.Kind, Book: inst.Book, Path: inst.Path}
}

// Provenance is the entry's origin as a window's header words it: the book
// and the path of a committed document, "stored" for a stored one.
func (inst Entry) Provenance() (s string) {
	if inst.Origin != OriginBook {
		return inst.Origin.String()
	}
	return inst.Ref().Provenance()
}
