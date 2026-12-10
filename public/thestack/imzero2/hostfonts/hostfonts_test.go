package hostfonts

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// fontsDir is the vendored faces, from this package's directory.
const fontsDir = "../../../../rust/imzero2/assets/fonts"

func TestFacesReadsTheFamilyTheSvgNames(t *testing.T) {
	files := Files{
		Main:     filepath.Join(fontsDir, "iosevka-aile", "IosevkaAile-Regular.ttf"),
		Mono:     filepath.Join(fontsDir, "ids-mono", "IDSMono-Regular.ttf"),
		Phosphor: filepath.Join(fontsDir, "phosphor", "Phosphor.ttf"),
		Bold:     filepath.Join(t.TempDir(), "gone.ttf"),
		Fallback: filepath.Join(fontsDir, "phosphor", "Phosphor.ttf"),
	}
	faces, notes := Faces(files)
	require.Len(t, faces, 3)
	require.Equal(t, []string{"the font gone.ttf could not be read"}, notes)
	require.Equal(t, "Iosevka Aile", faces[0].Family)
	require.Equal(t, RoleMain, faces[0].Role)
	require.Equal(t, "IDS Mono", faces[1].Family)
	// A face without a typographic family is named by its family.
	require.Equal(t, "Phosphor", faces[2].Family)
	require.Equal(t, RolePhosphor, faces[2].Role)
}

func TestFacesPrefersTheWoff2BesideATtf(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(fontsDir, "phosphor", "Phosphor.ttf"))
	require.NoError(t, err)
	dir := t.TempDir()
	ttf := filepath.Join(dir, "Icons.ttf")
	require.NoError(t, os.WriteFile(ttf, src, 0o644))
	faces, _ := Faces(Files{Phosphor: ttf})
	require.Len(t, faces, 1)
	require.False(t, faces[0].Woff2)

	require.NoError(t, os.WriteFile(Woff2Path(ttf), []byte("wOF2"), 0o644))
	faces, _ = Faces(Files{Phosphor: ttf})
	require.Len(t, faces, 1)
	require.True(t, faces[0].Woff2)
	require.Equal(t, "wOF2", string(faces[0].Data))
	require.Equal(t, "Phosphor", faces[0].Family)
}

func TestSetAndGet(t *testing.T) {
	was := Get()
	t.Cleanup(func() { Set(was) })
	Set(Files{Main: "a.ttf"})
	require.Equal(t, "a.ttf", Get().Main)
}
