// Package hostfonts says which font files the host's client was launched
// with, and reads them as faces a page can embed (ADR-0417 §SD6).
//
// An SVG the client writes without embedding fonts names each face by the
// family in its name table. [Faces] reads the same name from the same
// file, so a page that declares the faces it returns shows the SVG's text
// in them.
package hostfonts

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/image/font/sfnt"
)

// Files are the font files of a host, by what its client uses each for;
// "" is a face the host named no file for.
type Files struct {
	Main     string
	Bold     string
	Mono     string
	Phosphor string
	// Fallback is the face behind the others. [Faces] leaves it out: it is
	// whatever the system has for the glyphs the others lack, of any size,
	// and a reader's own fallback draws those.
	Fallback string
}

var (
	mu      sync.Mutex
	current Files
)

// Set records the files of this process's host. The launcher calls it once
// it knows them.
func Set(f Files) {
	mu.Lock()
	current = f
	mu.Unlock()
}

// Get returns the files [Set] recorded; the zero value on a host that
// launched no client.
func Get() (f Files) {
	mu.Lock()
	f = current
	mu.Unlock()
	return
}

// RoleE is what a host uses a face for.
type RoleE uint8

const (
	RoleMain RoleE = iota
	RoleBold
	RoleMono
	RolePhosphor
)

// Face is one font file, read.
type Face struct {
	// Family is the name the client's SVG refers to the face by: its
	// typographic family, or its family where it names none.
	Family string
	Role   RoleE
	// Data is the face: the WOFF2 file beside the TTF where there is one,
	// the TTF otherwise. Woff2 says which.
	Data  []byte
	Woff2 bool
}

// Woff2Path is where the WOFF2 form of a TTF is looked for: beside it,
// under the same name.
func Woff2Path(ttf string) string {
	return strings.TrimSuffix(ttf, filepath.Ext(ttf)) + ".woff2"
}

// Faces reads the files' faces, in the order main, bold, mono, phosphor. A
// file that cannot be read or holds no family name is left out, with a
// note saying so.
func Faces(f Files) (faces []Face, notes []string) {
	for _, file := range []struct {
		path string
		role RoleE
	}{{f.Main, RoleMain}, {f.Bold, RoleBold}, {f.Mono, RoleMono}, {f.Phosphor, RolePhosphor}} {
		if file.path == "" {
			continue
		}
		ttf, err := os.ReadFile(file.path)
		if err != nil {
			notes = append(notes, "the font "+filepath.Base(file.path)+" could not be read")
			continue
		}
		family := familyOf(ttf)
		if family == "" {
			notes = append(notes, "the font "+filepath.Base(file.path)+" names no family")
			continue
		}
		face := Face{Family: family, Role: file.role, Data: ttf}
		if w, wErr := os.ReadFile(Woff2Path(file.path)); wErr == nil && len(w) > 0 {
			face.Data, face.Woff2 = w, true
		}
		faces = append(faces, face)
	}
	return
}

// familyOf is the family name of a TTF/OTF or TTC collection's first face
// as the client's SVG exporter reads it: the typographic family first, then the family.
func familyOf(ttf []byte) (family string) {
	f, err := sfnt.Parse(ttf)
	if err != nil {
		col, colErr := sfnt.ParseCollection(ttf)
		if colErr != nil || col.NumFonts() == 0 {
			return ""
		}
		f, err = col.Font(0)
		if err != nil {
			return ""
		}
	}
	if family, err = f.Name(nil, sfnt.NameIDTypographicFamily); err == nil && family != "" {
		return family
	}
	family, _ = f.Name(nil, sfnt.NameIDFamily)
	return family
}
