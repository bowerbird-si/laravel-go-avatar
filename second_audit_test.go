package avatar

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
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
		if m := measureLine(face, "2026", 20, rasterBudgetFor(100, 100)); !m.over {
			t.Errorf("%s: a watermark over the budget was not refused", name)
		}
	}
}

// boxFace draws every glyph with the same ink box, one pixel of it, and
// counts the masks it is asked for. With missing set, it reports every glyph
// as one the font lacks, after giving its bounds.
type boxFace struct {
	box     fixed.Rectangle26_6
	adv     fixed.Int26_6
	missing bool
	masks   int
}

func (f *boxFace) GlyphBounds(r rune) (fixed.Rectangle26_6, fixed.Int26_6, bool) {
	return f.box, f.adv, !f.missing
}

func (f *boxFace) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	f.masks++
	x, y := int(dot.X>>6), int(dot.Y>>6)
	return image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x+1, y+1)}, image.NewUniform(color.Alpha{A: 255}), image.Point{}, f.adv, !f.missing
}

func (f *boxFace) Metrics() font.Metrics { return font.Metrics{Height: 1 << 6, Ascent: 1 << 6} }

func (f *boxFace) GlyphAdvance(r rune) (fixed.Int26_6, bool) { return f.adv, !f.missing }

func (f *boxFace) Close() error { return nil }

func (f *boxFace) Kern(r0, r1 rune) fixed.Int26_6 { return 0 }

func TestGlyphAreaIsBoundedByTheCanvas(t *testing.T) {
	// Ink of 600x600 pixels, within the per-side limit of a 300 pixel font
	// size, and over what any glyph may cover on a small image.
	box := fixed.Rectangle26_6{Min: fixed.Point26_6{X: -50 << 6, Y: -550 << 6}, Max: fixed.Point26_6{X: 550 << 6, Y: 50 << 6}}
	tiny := &boxFace{box: box, adv: 600 << 6}
	err := drawInitials(image.NewNRGBA(image.Rect(0, 0, 32, 32)), tiny, 300, 32, 32, "A", color.NRGBA{A: 255})
	if !errors.Is(err, ErrLimitExceeded) || tiny.masks != 0 {
		t.Errorf("a 360000 pixel glyph on a 32x32 image: err %v, %d masks; want ErrLimitExceeded before any mask", err, tiny.masks)
	}
	large := &boxFace{box: box, adv: 600 << 6}
	if err := drawInitials(image.NewNRGBA(image.Rect(0, 0, 1024, 1024)), large, 300, 1024, 1024, "A", color.NRGBA{A: 255}); err != nil || large.masks == 0 {
		t.Errorf("the same glyph on a 1024x1024 image: err %v, %d masks; want it drawn", err, large.masks)
	}
}

func TestRasterWorkIsBoundedForTheWholeText(t *testing.T) {
	// Ink of 400x400 pixels per glyph: one glyph fits every budget, and ten of
	// them together do not fit the smallest.
	big := func() *boxFace {
		return &boxFace{box: fixed.Rectangle26_6{Min: fixed.Point26_6{X: -30 << 6, Y: -370 << 6}, Max: fixed.Point26_6{X: 370 << 6, Y: 30 << 6}}, adv: 400 << 6}
	}
	text := strings.Repeat("A\n", 10)
	tiny := big()
	err := drawInitials(image.NewNRGBA(image.Rect(0, 0, 16, 16)), tiny, 300, 16, 16, text, color.NRGBA{A: 255})
	if !errors.Is(err, ErrLimitExceeded) || tiny.masks != 0 {
		t.Errorf("ten glyphs of 160000 pixels on a 16x16 image: err %v, %d masks; want ErrLimitExceeded before any mask", err, tiny.masks)
	}
	larger := big()
	if err := drawInitials(image.NewNRGBA(image.Rect(0, 0, 512, 512)), larger, 300, 512, 512, text, color.NRGBA{A: 255}); err != nil || larger.masks == 0 {
		t.Errorf("the same text on a 512x512 image: err %v, %d masks; want it drawn", err, larger.masks)
	}
}

// inkBox is the bounds of the pixels that differ between two images.
func inkBox(plain, marked image.Image) image.Rectangle {
	box := image.Rect(0, 0, 0, 0)
	b := plain.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if plain.At(x, y) != marked.At(x, y) {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return box
}

// TestWatermarkKernedPairStaysInsideItsMargin draws a pair Open Sans Bold
// kerns, at each corner: the ink must stay inside the margin, which only holds
// when the text is drawn where it was measured.
func TestWatermarkKernedPairStaysInsideItsMargin(t *testing.T) {
	base, err := New(Dimension(160, 160), FontSize(40), Font(DefaultFont()))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := base.Image()
	if err != nil {
		t.Fatal(err)
	}
	for _, corner := range []Position{TopLeft, TopRight, BottomLeft, BottomRight} {
		wm, err := NewWatermark("AJ", WatermarkPosition(corner), WatermarkMargin(10), WatermarkFontSize(40))
		if err != nil {
			t.Fatal(err)
		}
		data, err := base.Encode(PNGFormat, WithWatermark(wm))
		if err != nil {
			t.Fatal(err)
		}
		marked, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		box := inkBox(plain, marked)
		if box.Empty() || !box.In(image.Rect(10, 10, 150, 150)) {
			t.Errorf("%s: the ink is %v; want it inside the 10 pixel margin of a 160 pixel image", corner, box)
		}
	}
}

// TestErrorsRepeatNoRefusedValue sends a marked value, with a control byte in
// it, through every parser a request can reach: no error repeats it.
func TestErrorsRepeatNoRefusedValue(t *testing.T) {
	const marker = "M4\x01RKER"
	base, err := New(Dimension(64, 64))
	if err != nil {
		t.Fatal(err)
	}
	wm, err := NewWatermark("x", WatermarkColor(marker))
	if err != nil {
		t.Fatal(err)
	}
	paint, err := (Avatar{}).With(Background("url(" + marker + ")"))
	if err != nil {
		t.Fatal(err)
	}
	family, err := (Avatar{}).With(FontFamily(`"` + marker))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func() error{
		"named color": func() error { _, err := parseColor(marker); return err },
		"hex color":   func() error { _, err := parseColor("#" + marker); return err },
		"rgb channel": func() error { _, err := parseColor("rgb(" + marker + ",0,0)"); return err },
		"rgb parts":   func() error { _, err := parseColor("rgb(" + marker + ")"); return err },
		"alpha":       func() error { _, err := parseColor("rgba(1,2,3," + marker + ")"); return err },
		"hsl hue":     func() error { _, err := parseColor("hsl(" + marker + ",50%,50%)"); return err },
		"hsl part":    func() error { _, err := parseColor("hsl(0," + marker + ",50%)"); return err },
		"hsl parts":   func() error { _, err := parseColor("hsl(" + marker + ")"); return err },
		"raster paint": func() error {
			a, err := (Avatar{}).With(Background(marker))
			if err != nil {
				return err
			}
			_, err = a.Image()
			return err
		},
		"watermark color":    func() error { _, err := base.Encode(PNGFormat, WithWatermark(wm)); return err },
		"shape":              func() error { _, err := New(WithShape(Shape(marker))); return err },
		"theme":              func() error { _, err := New(Theme("M4RKER")); return err },
		"theme name":         func() error { _, err := New(Theme(marker)); return err },
		"theme registration": func() error { _, err := New(AddTheme(marker+"!", Background("#000000"))); return err },
		"format":             func() error { _, err := ParseFormat(marker); return err },
		"svg paint":          func() error { return paint.ValidateSafeSVG() },
		"svg font family":    func() error { return family.ValidateSafeSVG() },
		"size name": func() error {
			_, err := Avatar{}.ExportResponsive(t.TempDir(), "base", []ResponsiveSize{{Name: marker + "!", Width: 32}}, PNGFormat)
			return err
		},
		"save path": func() error { return (Avatar{}).Save(filepath.Join(t.TempDir(), marker+".preview")) },
		"font path": func() error {
			_, err := LoadFont(filepath.Join(t.TempDir(), marker+".ttf"))
			return err
		},
	}
	for name, call := range cases {
		err := call()
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if strings.Contains(err.Error(), marker) {
			t.Errorf("%s: the error repeats the refused value: %q", name, err)
		}
	}
}

func TestCacheKeyUsesTheExactFontSize(t *testing.T) {
	// Two sizes PHP's rounded formatting cannot tell apart.
	a, err := New(FontSize(6.591796710526315))
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(FontSize(6.591796710526316))
	if err != nil {
		t.Fatal(err)
	}
	if phpFloat(a.FontSize()) != phpFloat(b.FontSize()) {
		t.Skip("the two sizes format differently on this platform")
	}
	if a.CacheKey() == b.CacheKey() {
		t.Error("two font sizes that render at different scales share a cache key")
	}
	same, err := New(FontSize(6.591796710526315))
	if err != nil {
		t.Fatal(err)
	}
	if a.CacheKey() != same.CacheKey() {
		t.Error("one avatar has two cache keys")
	}
}

func TestThemeSelectionIsBounded(t *testing.T) {
	if _, err := New(Theme(make([]string, MaxThemeNames+1)...)); !errors.Is(err, ErrLimitExceeded) {
		t.Errorf("%d theme names: %v, want an error that wraps ErrLimitExceeded", MaxThemeNames+1, err)
	}
	_, err := New(Theme("colorful", "no such theme!"))
	if !errors.Is(err, ErrUnknownTheme) || strings.Contains(err.Error(), "no such theme") {
		t.Errorf("a malformed theme name: %v, want ErrUnknownTheme without the name", err)
	}
}

func TestGravatarQueryIsBounded(t *testing.T) {
	a, err := New()
	if err != nil {
		t.Fatal(err)
	}
	params := map[string]string{}
	for i := range MaxGravatarParams + 10 {
		params[strings.Repeat("p", i+1)] = "v"
	}
	if url := a.Gravatar(params); strings.Count(url, "=") != MaxGravatarParams {
		t.Errorf("%d parameters kept, want %d", strings.Count(url, "="), MaxGravatarParams)
	}
	if url := a.Gravatar(map[string]string{"a": strings.Repeat("x", MaxGravatarQueryBytes), "b": "v"}); strings.Contains(url, "?") {
		t.Error("a parameter over the byte budget was kept")
	}
	if url, want := a.Gravatar(map[string]string{"a": "v", "b": strings.Repeat("x", MaxGravatarQueryBytes)}), a.GravatarWithoutSize(map[string]string{"a": "v"}); url != want {
		t.Errorf("the parameters before an oversized one were not kept: %s", url)
	}
}

func TestSaveValidatesBeforeItCreatesAFile(t *testing.T) {
	wm, err := NewWatermark("x")
	if err != nil {
		t.Fatal(err)
	}
	// The directory does not exist: a filesystem error would show that the
	// file was created before the options were checked.
	missing := filepath.Join(t.TempDir(), "missing")
	if err := (Avatar{}).Save(filepath.Join(missing, "a.svg"), WithWatermark(wm)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("SVG with a watermark: %v, want an error that wraps ErrInvalidOption", err)
	}
	if err := (Avatar{}).Save(filepath.Join(missing, "a.png"), Quality(0)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("PNG with quality 0: %v, want an error that wraps ErrInvalidOption", err)
	}
}

func TestWatermarkPositionKeepsOnlyAKnownPosition(t *testing.T) {
	wm, err := NewWatermark("x", WatermarkPosition(Position("a long text that is not a position")))
	if err != nil {
		t.Fatal(err)
	}
	if wm.position != BottomRight {
		t.Errorf("an unknown position is kept as %q; want the default", wm.position)
	}
}

func TestSanitizeFilenameReadsABoundedPrefix(t *testing.T) {
	// The first 192 bytes hold the "a"s, the dots and two "b"s: the dots
	// collapse into one. The 48 "b"s beyond them would reach the cut at 100
	// bytes, so a reader of the whole name gives another result.
	name := strings.Repeat("a", 60) + strings.Repeat(".", 130) + strings.Repeat("b", 50)
	got, want := SanitizeFilename(name), strings.Repeat("a", 60)+".bb"
	if SanitizeFilename(name[:192]) != want || got != want {
		t.Errorf("a long name gives %q, want %q: the result must come from its first bytes", got, want)
	}
	// The first byte of a multibyte rune is just inside the budget, the
	// rest outside it. One suffix would complete it if read past the cut.
	prefix := "a" + strings.Repeat(".", 189) + "b" + "\xe2"
	for _, suffix := range []string{"\x82\xac", "zz"} {
		if got := SanitizeFilename(prefix + suffix); got != "a.b" {
			t.Errorf("a suffix beyond the byte budget changed the result: %q", got)
		}
	}
}

func TestMissingGlyphsCountForTheTextBudget(t *testing.T) {
	// A font that lacks every glyph still reports its bounds, and an engine
	// can size a mask for a missing glyph before it says so.
	huge := fixed.Rectangle26_6{Min: fixed.Point26_6{X: -30 << 6, Y: -370 << 6}, Max: fixed.Point26_6{X: 370 << 6, Y: 30 << 6}}
	face := &boxFace{box: huge, adv: 400 << 6, missing: true}
	err := drawInitials(image.NewNRGBA(image.Rect(0, 0, 16, 16)), face, 300, 16, 16, strings.Repeat("A\n", 10), color.NRGBA{A: 255})
	if !errors.Is(err, ErrLimitExceeded) || face.masks != 0 {
		t.Errorf("ten missing glyphs of 160000 pixels on a 16x16 image: err %v, %d masks; want ErrLimitExceeded before any mask", err, face.masks)
	}
}

func TestWatermarkWorkIsBoundedInSum(t *testing.T) {
	// Ink of 100x100 pixels per glyph, half a pixel apart: the glyphs overlap,
	// so the line fits the image while its ink adds up to more than the budget.
	budget := rasterBudgetFor(512, 512)
	line := func(n int) glyphMetrics {
		return measureLine(&boxFace{box: fixed.Rectangle26_6{Min: fixed.Point26_6{X: -30 << 6, Y: -80 << 6}, Max: fixed.Point26_6{X: 70 << 6, Y: 20 << 6}}, adv: 32}, strings.Repeat("A", n), 200, budget)
	}
	if err := watermarkFits(line(400), budget, 512, 512, 25); err != nil {
		t.Errorf("400 glyphs, %d pixels of ink: %v, want it to fit", line(400).area, err)
	}
	if err := watermarkFits(line(500), budget, 512, 512, 25); !errors.Is(err, ErrLimitExceeded) {
		t.Errorf("500 overlapping glyphs that fit the image: %v, want an error that wraps ErrLimitExceeded", err)
	}
}

func TestFormatNamesAreBounded(t *testing.T) {
	// Without the pre-trim limit, both strings become the same valid format.
	padded := strings.Repeat(" ", MaxFormatNameBytes-len("PnG")) + "PnG"
	if got, err := ParseFormat(padded); err != nil || got != PNGFormat {
		t.Errorf("a padded name at the byte limit: %v, %v", got, err)
	}
	if _, err := ParseFormat(padded + " "); !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("a valid format padded past the byte limit: %v, want ErrUnsupportedFormat", err)
	}
}

func TestGravatarQueryStaysWithinItsLimit(t *testing.T) {
	a, err := New()
	if err != nil {
		t.Fatal(err)
	}
	// A key as long as the whole query leaves no room for the "=".
	if url := a.GravatarWithoutSize(map[string]string{strings.Repeat("x", MaxGravatarQueryBytes): ""}); strings.Contains(url, "?") {
		t.Errorf("a query over its limit was written: %d bytes", len(url))
	}
	if url := a.GravatarWithoutSize(map[string]string{strings.Repeat("x", MaxGravatarQueryBytes-1): ""}); !strings.HasSuffix(url, "?"+strings.Repeat("x", MaxGravatarQueryBytes-1)+"=") {
		t.Error("a query of exactly the limit was refused")
	}
}

// gravatarKeys builds a parameter map of n keys in key order.
func gravatarKeys(n int) map[string]string {
	params := map[string]string{}
	for i := range n {
		params["k"+strings.Repeat("0", 3-len(strconv.Itoa(i)))+strconv.Itoa(i)] = "v"
	}
	return params
}

func TestGravatarKeepsTheFirstKeys(t *testing.T) {
	a, err := New()
	if err != nil {
		t.Fatal(err)
	}
	params := gravatarKeys(MaxGravatarInputKeys)
	if url := a.GravatarWithoutSize(params); !strings.Contains(url, "?k000=v") || !strings.Contains(url, "&k031=v") || strings.Contains(url, "k032=") {
		t.Errorf("the first 32 keys were not kept in key order: %s", url)
	}
	// A key longer than the whole query sorts first and is passed over.
	delete(params, "k000")
	params[strings.Repeat("a", MaxGravatarQueryBytes+1)] = "v"
	if url := a.GravatarWithoutSize(params); strings.Contains(url, "aaaa") || !strings.Contains(url, "?k001=v") {
		t.Errorf("a key too long for any query was not passed over: %s", url)
	}
}

func TestGravatarDropsTheParametersOfAHugeMap(t *testing.T) {
	a, err := New()
	if err != nil {
		t.Fatal(err)
	}
	// One key more than are read: the map is not walked, none of its keys is
	// kept, and the default size still applies.
	params := gravatarKeys(MaxGravatarInputKeys + 1)
	if url := a.GravatarWithoutSize(params); strings.Contains(url, "?") {
		t.Errorf("a map with %d keys added a parameter: %s", len(params), url)
	}
	if url, want := a.Gravatar(params), a.Gravatar(nil); url != want {
		t.Errorf("Gravatar with a huge map: %s, want the default size only: %s", url, want)
	}
}

func TestFontErrorsHideThePath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "M4RKER")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// A directory opens like a file and fails only when it is read.
	for _, path := range []string{dir, filepath.Join(dir, "M4RKER.ttf")} {
		if _, err := LoadFont(path); !errors.Is(err, ErrInvalidFont) || strings.Contains(err.Error(), "M4RKER") {
			t.Errorf("a font that cannot be read: %v", err)
		}
	}
	// A filesystem that wraps its errors: the read fails with an error that
	// holds another one, with the path of the backing file.
	nested := &fs.PathError{Op: "read", Path: "M4RKER.ttf", Err: &fs.PathError{Op: "open", Path: "backing/M4RKER.ttf", Err: fs.ErrPermission}}
	if _, err := LoadFontFS(failingFS{nested}, "M4RKER.ttf"); !errors.Is(err, fs.ErrPermission) || strings.Contains(err.Error(), "M4RKER") {
		t.Errorf("a wrapped read error: %v", err)
	}
}

// failingFS is a filesystem whose file opens and then fails every read.
type failingFS struct{ err error }

func (f failingFS) Open(string) (fs.File, error) { return failingFile(f), nil }

type failingFile struct{ err error }

func (f failingFile) Read([]byte) (int, error)   { return 0, f.err }
func (f failingFile) Stat() (fs.FileInfo, error) { return nil, f.err }
func (f failingFile) Close() error               { return nil }

func TestValidateEncodeRefusesWhatEncodingRefuses(t *testing.T) {
	wm, err := NewWatermark("x")
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateEncode(Format(255)); !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("an unknown format: %v, want an error that wraps ErrUnsupportedFormat", err)
	}
	if err := ValidateEncode(SVGFormat, WithWatermark(wm)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("a watermark with SVG: %v, want an error that wraps ErrInvalidOption", err)
	}
	if err := ValidateEncode(PNGFormat, WithWatermark(wm)); err != nil {
		t.Errorf("a watermark with PNG: %v", err)
	}
	if _, err := (Avatar{}).Encode(Format(255)); !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("encoding an unknown format: %v, want an error that wraps ErrUnsupportedFormat", err)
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
	base, err := New(
		AddTheme("red", Backgrounds("#ff0000")),
		AddTheme("green", Backgrounds("#00ff00")),
		AddTheme("blue", Backgrounds("#0000ff")),
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		selected []string
		order    []string
	}{
		{[]string{"blue", "red", "green"}, []string{"#0000ff", "#ff0000", "#00ff00"}},
		// The first blue stays first. Each wildcard then expands in
		// registration order without duplicating an already included theme.
		{[]string{"blue", "*", "green", "*"}, []string{"#0000ff", "#ff0000", "#00ff00"}},
		{[]string{"*", "blue", "*"}, []string{"#ff0000", "#00ff00", "#0000ff"}},
	} {
		for _, name := range []string{"B", "C", "A", "E", "F", "D"} {
			a, err := base.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			themed, err := a.With(Theme(tc.selected...))
			if want := tc.order[int(name[0])%3]; err != nil || themed.Background() != want {
				t.Errorf("Theme(%q) for %q: %v, background %s, want %s", tc.selected, name, err, themed.Background(), want)
			}
		}
	}
	a, err := base.Create("A")
	if err != nil {
		t.Fatal(err)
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
