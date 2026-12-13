package ui

import (
	"github.com/hanmuk-oh/brugo/internal/desktop"
	"os"
	"runtime"

	"gioui.org/font"
	"gioui.org/font/opentype"
	fontapi "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
)

// loadedFace is a parsed font, as opentype.Face is.
type loadedFace struct{ font *fontapi.Font }

func (f loadedFace) Face() *fontapi.Face { return fontapi.NewFace(f.font) }

// loadFonts parses a font file in place: the file is mapped and its tables are not copied, and
// glyphs are parsed when they are first drawn.
func loadFonts(path string) ([]font.FontFace, error) {
	b, err := mapFile(path)
	if err != nil {
		return nil, err
	}
	loaders, err := ot.NewLoaders(ot.NewSlicedResource(b))
	if err != nil {
		return nil, err
	}
	var out []font.FontFace
	for _, ld := range loaders {
		f, err := fontapi.NewFont(ld)
		if err != nil {
			return nil, err
		}
		out = append(out, font.FontFace{Font: opentype.DescriptionToFont(f.Describe()), Face: loadedFace{f}})
	}
	return out, nil
}

// Windows' own UI and code fonts, also used under WSL; the Go fonts stand in elsewhere. Each
// list is tried in order, glyph by glyph.
const (
	uiFaces   font.Typeface = "Segoe UI, Go, Malgun Gothic, Segoe UI Symbol, Noto Sans KR, Noto Sans CJK KR, NanumGothic"
	codeFaces font.Typeface = "Cascadia Mono, Consolas, Go Mono, Malgun Gothic, Segoe UI Symbol, Noto Sans KR, Noto Sans CJK KR, NanumGothic"
)

func windowsFonts() []font.FontFace {
	// Tests place the pointer by coordinates, so they keep to the fonts built in.
	if os.Getenv("BRUGO_GO_FONTS") != "" {
		return nil
	}
	dir := "C:/Windows/Fonts/"
	if runtime.GOOS != "windows" {
		if !desktop.OnWSL() {
			return nil
		}
		dir = "/mnt/c/Windows/Fonts/"
	}
	var out []font.FontFace
	for _, name := range []string{
		"segoeui.ttf", "segoeuii.ttf", "seguisb.ttf", "segoeuib.ttf",
		"CascadiaMono.ttf", "consola.ttf", "consolab.ttf",
		"malgun.ttf", "seguisym.ttf",
	} {
		if faces, err := loadFonts(dir + name); err == nil {
			out = append(out, faces...)
		}
	}
	return out
}
