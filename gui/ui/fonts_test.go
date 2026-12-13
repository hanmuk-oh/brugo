package ui

import (
	"os"
	"runtime"
	"testing"

	fontapi "github.com/go-text/typesetting/font"
	"golang.org/x/image/font/gofont/goregular"
)

func drawn(t *testing.T, face *fontapi.Face, r rune) {
	t.Helper()
	gid, ok := face.NominalGlyph(r)
	if !ok {
		t.Fatalf("no glyph for %q", r)
	}
	if o, ok := face.GlyphData(gid).(fontapi.GlyphOutline); !ok || len(o.Segments) == 0 {
		t.Errorf("%q has no outline", r)
	}
}

// Fonts are read where they are mapped and glyphs parsed when drawn; copied and parsed up front,
// Malgun Gothic alone took 27 MB.
func TestFontsKeepOutlinesInTheFile(t *testing.T) {
	path := t.TempDir() + "/go.ttf"
	if err := os.WriteFile(path, goregular.TTF, 0o600); err != nil {
		t.Fatal(err)
	}
	faces, err := loadFonts(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range "Agé@" {
		drawn(t, faces[0].Face.Face(), r)
	}
	// Windows' Korean and symbol fonts, where they are to be had.
	for _, f := range []struct {
		name  string
		runes string
		limit int
	}{{"malgun.ttf", "한글안녕", 2 << 20}, {"seguisym.ttf", "✓►", 1 << 20}} {
		path := "C:/Windows/Fonts/" + f.name
		if runtime.GOOS != "windows" {
			path = "/mnt/c/Windows/Fonts/" + f.name
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		before := liveHeap()
		faces, err := loadFonts(path)
		if err != nil {
			t.Fatal(err)
		}
		face := faces[0].Face.Face()
		for _, r := range f.runes {
			drawn(t, face, r)
		}
		used := int(liveHeap() - before)
		t.Logf("%s keeps %d KB", f.name, used>>10)
		if used > f.limit {
			t.Errorf("%s keeps %d KB on the heap, want at most %d KB", f.name, used>>10, f.limit>>10)
		}
		runtime.KeepAlive(faces)
	}
}
