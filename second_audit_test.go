package avatar

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// The tests in this file are the targeted rechecks for the second release audits.

// hugeFace is a font whose glyphs reach absurdly far from their origin. It
// counts the masks asked of it.
type hugeFace struct {
	fallback bool
	ink      int
	masks    int
}

func (f *hugeFace) GlyphBounds(r rune) (fixed.Rectangle26_6, fixed.Int26_6, bool) {
	f.ink++
	box := fixed.Rectangle26_6{Min: fixed.Point26_6{X: -1 << 20, Y: -1 << 20}, Max: fixed.Point26_6{X: 1 << 20, Y: 1 << 20}}
	return box, 1 << 6, !f.fallback
}

func (f *hugeFace) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	f.masks++
	return image.Rectangle{}, nil, image.Point{}, 1 << 6, true
}

func (f *hugeFace) Metrics() font.Metrics { return font.Metrics{Height: 1 << 6, Ascent: 1 << 6} }

func (f *hugeFace) GlyphAdvance(r rune) (fixed.Int26_6, bool) { return 1 << 6, true }

func (f *hugeFace) Close() error { return nil }

func (f *hugeFace) Kern(r0, r1 rune) fixed.Int26_6 { return 0 }

func TestGlyphBudgetIsAbsolute(t *testing.T) {
	for name, fallback := range map[string]bool{"glyph the font has": false, "fallback glyph": true} {
		face := &hugeFace{fallback: fallback}
		canvas := image.NewNRGBA(image.Rect(0, 0, 100, 100))
		err := drawInitials(canvas, face, 48, 100, 100, "JD", color.NRGBA{A: 255})
		if !errors.Is(err, ErrLimitExceeded) || face.masks != 0 || face.ink == 0 {
			t.Errorf("%s: err %v, %d masks drawn, %d bounds read; want ErrLimitExceeded before any mask", name, err, face.masks, face.ink)
		}
		// A watermark measures its text with the same function.
		if m := measureLine(face, "2026", 20); !m.over {
			t.Errorf("%s: a watermark over the budget was not refused", name)
		}
	}
}

func TestBorderRadiusOption(t *testing.T) {
	a, err := phpRaster(t, "Jane Doe", Dimension(32, 32), FontSize(14)).With(WithShape(Square))
	if err != nil {
		t.Fatal(err)
	}
	rounded, err := a.With(BorderRadius(8))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rounded.SVG(), `rx="8"`) || strings.Contains(a.SVG(), `rx="8"`) {
		t.Errorf("BorderRadius did not reach the markup: %s", rounded.SVG())
	}
	plain, _ := a.PNG()
	round, _ := rounded.PNG()
	if bytes.Equal(plain, round) {
		t.Error("BorderRadius changed no pixel")
	}
	if style := rounded.Border(); style.Radius != 8 || style.Size != 1 || style.Color != "foreground" {
		t.Errorf("BorderRadius changed more than the radius: %+v", style)
	}
}

// mustWatermark builds a watermark through the options only.
func mustWatermark(t *testing.T, text string, opts ...WatermarkOption) Watermark {
	t.Helper()
	w, err := NewWatermark(text, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestFingerprintAndHashAreExact(t *testing.T) {
	base := phpRaster(t, "Jane Doe", Dimension(32, 32), FontSize(14))
	first := mustWatermark(t, "2026", WatermarkOpacity(0.5))
	second := mustWatermark(t, "2026", WatermarkOpacity(math.Nextafter(0.5, 0)))
	fpA, _ := EncodeFingerprint(WithWatermark(first))
	fpB, _ := EncodeFingerprint(WithWatermark(second))
	pngA, _ := base.Encode(PNGFormat, WithWatermark(first))
	pngB, _ := base.Encode(PNGFormat, WithWatermark(second))
	if bytes.Equal(pngA, pngB) {
		t.Fatal("the two opacities rendered the same pixels, so the test proves nothing")
	}
	if fpA == fpB {
		t.Errorf("two opacities with different pixels share the fingerprint %q", fpA)
	}

	// A separator inside a value cannot blur the field boundaries.
	shifted, _ := base.Create("ab")
	shifted.state.initials = "c"
	other, _ := base.Create("a")
	other.state.initials = "b|c"
	if shifted.ContentHash() == other.ContentHash() {
		t.Errorf(`name "ab" with initials "c" hashes like name "a" with initials "b|c"`)
	}
}

// inkChange is where marked differs from plain, or none.
func inkChange(marked, plain image.Image) (minX, minY, maxX, maxY int) {
	minX, minY, maxX, maxY = 100, 100, -1, -1
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			r1, g1, b1, a1 := marked.At(x, y).RGBA()
			r2, g2, b2, a2 := plain.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
				minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
			}
		}
	}
	return
}

func TestWatermarkInkStaysInsideItsMargin(t *testing.T) {
	plain, err := phpRaster(t, "Jane Doe", Dimension(100, 100), FontSize(48)).Image()
	if err != nil {
		t.Fatal(err)
	}
	for position, inside := range map[string]func(minX, minY, maxX, maxY int) bool{
		"top-left":     func(minX, minY, _, _ int) bool { return minX >= 10 && minY >= 10 },
		"top-right":    func(minX, minY, maxX, _ int) bool { return maxX <= 89 && minY >= 10 },
		"bottom-left":  func(minX, _, _, maxY int) bool { return minX >= 10 && maxY <= 89 },
		"bottom-right": func(_, _, maxX, maxY int) bool { return maxX <= 89 && maxY <= 89 },
	} {
		a := phpRaster(t, "Jane Doe", Dimension(100, 100), FontSize(48))
		w := mustWatermark(t, "2026", WatermarkPosition(Position(position)), WatermarkFontSize(11), WatermarkMargin(10))
		marked, _, err := a.rendered([]EncodeOption{WithWatermark(w)})
		if err != nil {
			t.Fatal(err)
		}
		minX, minY, maxX, maxY := inkChange(marked, plain)
		if maxX < minX || !inside(minX, minY, maxX, maxY) {
			t.Errorf("%s: the watermark's ink covers x %d..%d, y %d..%d on a 100 pixel image with a 10 pixel margin", position, minX, maxX, minY, maxY)
		}
	}
}

func TestThemeListMayHoldTheWildcard(t *testing.T) {
	base, err := New(Backgrounds("#123456"), AddTheme("dark", Backgrounds("#000000")))
	if err != nil {
		t.Fatal(err)
	}
	a, err := base.Create("A")
	if err != nil {
		t.Fatal(err)
	}
	expanded, err := a.With(Theme("*", "dark"))
	if err != nil || expanded.Background() != "#000000" {
		t.Errorf(`With(Theme("*", "dark")): %v, background %s; want the registered theme`, err, expanded.Background())
	}
	if _, err := a.With(Theme("*")); !errors.Is(err, ErrUnknownTheme) {
		t.Errorf(`With(Theme("*")): %v, want an error that wraps ErrUnknownTheme`, err)
	}
}

func TestCSSNumbersAndBoundedErrors(t *testing.T) {
	for _, bad := range []string{"rgb(1.,2,3)", "rgb(.,2,3)", "hsl(1., 50%, 50%)"} {
		if _, err := parseColor(bad); !errors.Is(err, ErrInvalidColor) {
			t.Errorf("parseColor(%q): %v, want an error that wraps ErrInvalidColor", bad, err)
		}
	}
	if got, err := parseColor("rgb(.5, 0, 0)"); err != nil || got.R != 1 {
		t.Errorf("a leading decimal point is CSS: %+v %v", got, err)
	}

	// No error repeats a value that can come from a request.
	_, err := New(Background(strings.Repeat("Zq", 100)))
	if err == nil || strings.Contains(err.Error(), "Zq") {
		t.Errorf("an oversized color is repeated in its error: %v", err)
	}
	base := phpRaster(t, "Jane Doe", Dimension(16, 16), FontSize(7))
	_, err = base.BulkExport(t.TempDir(), []string{"Ann Lee", "Wade Winston Wilson", strings.Repeat("Wq", MaxNameBytes/2+1)}, PNGFormat)
	if err == nil || strings.Contains(err.Error(), "Wade") || strings.Contains(err.Error(), "Wq") {
		t.Errorf("a failing export repeats a name: %v", err)
	}
	long := mustWatermark(t, strings.Repeat("Wm", 40), WatermarkFontSize(20))
	_, err = base.Encode(PNGFormat, WithWatermark(long))
	if err == nil || strings.Contains(err.Error(), "Wm") {
		t.Errorf("a watermark that does not fit is repeated in its error: %v", err)
	}
}

func TestEncodeImageAndSaveCheckFirst(t *testing.T) {
	empty := image.NewNRGBA(image.Rect(0, 0, 0, 0))
	for _, format := range []Format{PNGFormat, JPEGFormat, WebPFormat} {
		if err := EncodeImage(io.Discard, empty, format); !errors.Is(err, ErrInvalidDimension) {
			t.Errorf("an empty image in %s: %v, want an error that wraps ErrInvalidDimension", format, err)
		}
	}
	// Save refuses an invalid option before it creates anything.
	dir := t.TempDir()
	if err := phpRaster(t, "Jane Doe", Dimension(16, 16), FontSize(7)).Save(filepath.Join(dir, "jane.png"), Quality(0)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Save with quality 0: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("Save left %d files behind for an invalid option", len(entries))
	}
}
