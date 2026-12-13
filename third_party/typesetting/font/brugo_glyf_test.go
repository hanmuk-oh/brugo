package font

import (
	"math/rand"
	"os"
	"reflect"
	"testing"

	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
)

// brugo vendors go-text for glyphs parsed on demand (upstream PR #320). Outlines are made
// from the parsed glyph alone, so every glyph equal to the eager parser's means every
// outline is.
func TestGlyphsMatchEagerParser(t *testing.T) {
	found := false
	for _, name := range []string{"malgun.ttf", "segoeui.ttf", "segoeuib.ttf", "seguisym.ttf", "consola.ttf"} {
		var data []byte
		for _, dir := range []string{"C:/Windows/Fonts/", "/mnt/c/Windows/Fonts/"} {
			if b, err := os.ReadFile(dir + name); err == nil {
				data = b
				break
			}
		}
		if data == nil {
			continue
		}
		found = true
		ld, err := ot.NewLoader(ot.NewSlicedResource(data))
		if err != nil {
			t.Fatal(err)
		}
		f, err := NewFont(ld)
		if err != nil {
			t.Fatal(err)
		}
		glyf, _ := ld.RawTable(ot.MustNewTag("glyf"))
		loca, _ := ld.RawTable(ot.MustNewTag("loca"))
		offsets, err := tables.ParseLoca(loca, f.nGlyphs, f.head.IndexToLocFormat == 1)
		if err != nil {
			t.Fatal(err)
		}
		eager, err := tables.ParseGlyf(glyf, offsets)
		if err != nil {
			t.Fatal(err)
		}
		if len(eager) != f.glyf.len() {
			t.Fatalf("%s: %d glyphs, eager %d", name, f.glyf.len(), len(eager))
		}
		for i := range eager {
			if got := f.glyf.glyph(tables.GlyphID(i)); !reflect.DeepEqual(got, eager[i]) {
				t.Fatalf("%s: glyph %d differs", name, i)
			}
		}
	}
	if !found {
		t.Skip("no Windows fonts")
	}
}

// Font files are not to be trusted: a damaged glyph comes out empty or odd, never panics.
func TestDamagedGlyphs(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for range 20000 {
		data := make([]byte, rng.Intn(80))
		rng.Read(data)
		if len(data) > 1 && rng.Intn(2) == 0 {
			data[0], data[1] = 0, byte(rng.Intn(4)) // a simple glyph with a few contours
		}
		table, err := newGlyfTable(data, []uint32{0, uint32(len(data))})
		if err != nil {
			t.Fatal(err)
		}
		table.glyph(0)
		table.pointCount(0)
	}
	if _, err := newGlyfTable(make([]byte, 4), []uint32{0, 8}); err == nil {
		t.Error("offsets outside the table were accepted")
	}
}
