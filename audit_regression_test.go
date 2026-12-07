package avatar

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The tests in this file are the regressions for what the release audits found.

func TestPNGCompressionLevels(t *testing.T) {
	a := phpRaster(t, "Jane Doe", Dimension(16, 16), FontSize(7))
	for _, level := range []png.CompressionLevel{png.DefaultCompression, png.NoCompression, png.BestSpeed, png.BestCompression} {
		data, err := a.Encode(PNGFormat, PNGCompression(level))
		if err != nil {
			t.Errorf("level %d: %v", level, err)
			continue
		}
		if cfg, format, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || format != "png" || cfg.Width != 16 {
			t.Errorf("level %d: not a 16 pixel PNG: %v", level, err)
		}
	}
	for _, level := range []png.CompressionLevel{-4, 1, 3, 10, 99} {
		if _, err := a.Encode(PNGFormat, PNGCompression(level)); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("level %d: %v, want an error that wraps ErrInvalidOption", level, err)
		}
	}
}

func TestEncodeImageBounds(t *testing.T) {
	plain := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	if err := EncodeImage(io.Discard, plain, PNGFormat); err != nil {
		t.Errorf("an 8 pixel image: %v", err)
	}
	if err := EncodeImage(io.Discard, plain.SubImage(image.Rect(2, 2, 6, 6)), WebPFormat); err != nil {
		t.Errorf("an image whose bounds do not start at zero: %v", err)
	}
	for _, bounds := range []image.Rectangle{
		image.Rect(0, 0, MaxDimension+1, 1),
		image.Rect(0, 0, 1, MaxDimension+1),
		image.Rect(0, 0, MaxDimension, MaxDimension+1),
	} {
		err := EncodeImage(io.Discard, image.NewNRGBA(bounds), PNGFormat)
		if !errors.Is(err, ErrLimitExceeded) {
			t.Errorf("%v: %v, want an error that wraps ErrLimitExceeded", bounds, err)
		}
	}
}

func TestSpriteSheetColumnsAreBounded(t *testing.T) {
	a := phpRaster(t, "Jane Doe", Dimension(64, 64), FontSize(24))
	for _, columns := range []int{MaxSpriteVariations + 1, int(^uint(0) >> 1)} {
		if _, err := SpriteSheetWithWidth(columns, a, a); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("%d columns: %v, want an error that wraps ErrInvalidOption", columns, err)
		}
	}
	variations := make([]Avatar, MaxSpriteVariations)
	for i := range variations {
		variations[i] = a
	}
	// 64 columns of 64 pixels are 4096 pixels wide, twice the largest image.
	if _, err := SpriteSheetWithWidth(MaxSpriteVariations, variations...); err == nil {
		t.Error("a sheet wider than MaxDimension was built")
	}
	sheet, err := SpriteSheetWithWidth(2, a, a)
	if err != nil || sheet.Bounds().Dx() != 128 || sheet.Bounds().Dy() != 64 {
		t.Errorf("two columns: %v, %v", err, sheet.Bounds())
	}
}

func TestWatermarkMustFit(t *testing.T) {
	watermark, err := NewWatermark("2026")
	if err != nil {
		t.Fatal(err)
	}
	// An 8 pixel image has no room for a watermark: its font size would be 0.
	tiny := phpRaster(t, "Jane Doe", Dimension(8, 8), FontSize(4))
	if _, err := tiny.Encode(PNGFormat, WithWatermark(watermark)); !errors.Is(err, ErrLimitExceeded) {
		t.Errorf("a watermark on an 8 pixel image: %v, want an error that wraps ErrLimitExceeded", err)
	}
	a := phpRaster(t, "Jane Doe", Dimension(64, 64), FontSize(24))
	long, err := NewWatermark(strings.Repeat("2026 ", 20))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Encode(PNGFormat, WithWatermark(long)); !errors.Is(err, ErrLimitExceeded) {
		t.Errorf("a watermark wider than the image: %v, want an error that wraps ErrLimitExceeded", err)
	}
	if _, err := a.Encode(PNGFormat, WithWatermark(watermark)); err != nil {
		t.Errorf("a watermark that fits: %v", err)
	}
}

func TestExportsBoundTheirWork(t *testing.T) {
	a := phpRaster(t, "Jane Doe", Dimension(32, 32), FontSize(14))
	dir := t.TempDir()

	// More sizes or formats than a batch may hold fail before anything is encoded.
	tooMany := make([]ResponsiveSize, MaxBatchSize+1)
	for i := range tooMany {
		tooMany[i] = ResponsiveSize{Name: "s" + strconv.Itoa(i), Width: 8, Height: 8, FontSize: 4}
	}
	if _, err := a.ExportResponsive(dir, "jane", tooMany, PNGFormat); !errors.Is(err, ErrLimitExceeded) {
		t.Errorf("%d sizes: %v, want an error that wraps ErrLimitExceeded", len(tooMany), err)
	}
	formats := make([]Format, MaxBatchSize+1)
	for i := range formats {
		formats[i] = PNGFormat
	}
	if _, err := a.ExportFormats(dir, "jane", formats); !errors.Is(err, ErrLimitExceeded) {
		t.Errorf("%d formats: %v, want an error that wraps ErrLimitExceeded", len(formats), err)
	}

	// An invalid option fails before the directory exists.
	nested := filepath.Join(dir, "not", "created")
	if _, err := a.ExportFormats(nested, "jane", []Format{PNGFormat}, Quality(0)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("quality 0: %v, want an error that wraps ErrInvalidOption", err)
	}
	if _, err := os.Stat(nested); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the directory %s was created for an invalid option", nested)
	}

	// A name that cannot be an avatar fails the batch before any file is written.
	empty := filepath.Join(dir, "empty")
	if _, err := a.BulkExport(empty, []string{"Jane Doe", strings.Repeat("a", MaxNameBytes+1)}, PNGFormat); !errors.Is(err, ErrLimitExceeded) {
		t.Errorf("a name over the limit: %v, want an error that wraps ErrLimitExceeded", err)
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Errorf("the batch wrote %d files before failing", len(entries))
	}

	// A file that fails to encode leaves the files before it, and only those.
	unsafe, err := a.With(FontFamily(`x"y`))
	if err != nil {
		t.Fatal(err)
	}
	files, err := unsafe.ExportFormats(dir, "jane", []Format{PNGFormat, SVGFormat, JPEGFormat})
	if !errors.Is(err, ErrUnsafeSVG) || len(files) != 1 {
		t.Fatalf("an SVG that fails its check: %v, %d files before it", err, len(files))
	}
	for path, want := range map[string]bool{"jane.png": true, "jane.svg": false, "jane.jpg": false} {
		if _, err := os.Stat(filepath.Join(dir, path)); (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", path, err == nil, want)
		}
	}
}

func TestEmailWorkIsBounded(t *testing.T) {
	// Every address of the fixture is decided in well under a thousand steps.
	cases, _ := loadFixture(t, "initials")
	maxSteps := 0
	for _, c := range cases {
		if c.member("input").member("op").string() != "email_sweep" {
			continue
		}
		for _, input := range c.member("expected").member("value").keys {
			if steps, _ := matchEmail(input); steps > maxSteps {
				maxSteps = steps
			}
		}
	}
	if maxSteps == 0 || maxSteps > emailStepLimit/4 {
		t.Errorf("the most work an address of the fixture took was %d steps", maxSteps)
	}

	// Inputs built to make the pattern backtrack end well inside the budget.
	for _, heavy := range []string{
		strings.Repeat("a-", 100) + "a@b.c",
		"a@" + strings.Repeat("a-", 100) + "aa",
		"a@[IPv6:" + strings.Repeat("a:", 40) + "::",
		"a@" + strings.Repeat("xn--a-", 30) + "a",
	} {
		if steps, ok := matchEmail(heavy); ok || steps > emailStepLimit {
			t.Errorf("%d bytes: accepted %v after %d steps", len(heavy), ok, steps)
		}
	}
}

func TestColorGrammarIsCSS(t *testing.T) {
	for raw, want := range map[string]color.NRGBA{
		"rebeccapurple":     {R: 0x66, G: 0x33, B: 0x99, A: 255},
		"rgb(1, 2, 3)":      {R: 1, G: 2, B: 3, A: 255},
		"rgb(100%, 0%, 0%)": {R: 255, A: 255},
		"rgba(1,2,3,.5)":    {R: 1, G: 2, B: 3, A: 128},
		"#AbC":              {R: 170, G: 187, B: 204, A: 255},
	} {
		got, err := parseColor(raw)
		if err != nil || got != want {
			t.Errorf("parseColor(%q) = %+v, %v; want %+v", raw, got, err, want)
		}
	}
	red, green, blue := hslToRGB(-120, 0.5, 0.5)
	negative := color.NRGBA{R: red, G: green, B: blue, A: 255}
	if got, err := parseColor("hsl(-120, 50%, 50%)"); err != nil || got != negative {
		t.Errorf("a negative hue: %+v %v, want %+v", got, err, negative)
	}
	for _, bad := range []string{
		"rgb(0x1p0,2,3)", "rgb(1_0,2,3)", "rgb(1e2,2,3)", "rgb(Inf,2,3)", "rgb(NaN,2,3)", "rgb(-1,2,3)",
		"rgba(1,2,3,-0.5)", "hsl(120deg, 50%, 50%, 10%)", "hsl(120, -5%, 50%)", "#12345", "notacolor",
	} {
		if _, err := parseColor(bad); !errors.Is(err, ErrInvalidColor) {
			t.Errorf("parseColor(%q): %v, want an error that wraps ErrInvalidColor", bad, err)
		}
	}
}

func TestValidSizeName(t *testing.T) {
	for name, want := range map[string]bool{
		"a": true, "thumbnail": true, "xl-2x": true, "a_b": true, "A1": true,
		"": false, "two words": false, "a/b": false, "../a": false, "a.b": false, strings.Repeat("a", 65): false,
	} {
		if got := ValidSizeName(name); got != want {
			t.Errorf("ValidSizeName(%q) = %v", name, got)
		}
	}
}

func TestThemeWildcardBelongsToTheConfiguration(t *testing.T) {
	base, err := New(Backgrounds("#123456"), AddTheme("dark", Backgrounds("#000000")), Theme("*"))
	if err != nil {
		t.Fatalf(`Theme("*") in the configuration: %v`, err)
	}
	a, err := base.Create("A")
	if err != nil {
		t.Fatal(err)
	}
	if a.Background() != "#000000" {
		t.Errorf("the only registered theme was not selected: %s", a.Background())
	}
	for _, name := range []string{"*", "zombie"} {
		if _, err := a.With(Theme(name)); !errors.Is(err, ErrUnknownTheme) {
			t.Errorf(`With(Theme(%q)): %v, want an error that wraps ErrUnknownTheme`, name, err)
		}
	}
	if kept, err := a.With(Theme("dark")); err != nil || kept.Background() != "#000000" {
		t.Errorf(`With(Theme("dark")): %v, %s`, err, kept.Background())
	}
}

// TestSafeSVGPolicy pins the safety check with cases it must accept and cases
// it must refuse, so that a check which refused everything would fail too.
func TestSafeSVGPolicy(t *testing.T) {
	base, err := New(ConfigDefaults())
	if err != nil {
		t.Fatal(err)
	}
	accepted, refused := 0, 0
	for _, tc := range []struct {
		name, background, foreground, border, family string
		safe                                         bool
	}{
		{"Jane Doe", "#2196F3", "#fff", "foreground", "", true},
		{"Jane Doe", "rebeccapurple", "rgb(1, 2, 3)", "#123456", "Arial, sans-serif", true},
		{"Jane Doe", "transparent", "hsl(120deg, 50%, 50%)", "background", "'Times New Roman', serif", true},
		{"Jane Doe", "#fff", "#000", "none", "0", true},
		{"a\x00b", "#2196F3", "#fff", "foreground", "", false},
		{"a\uFFFEb", "#2196F3", "#fff", "foreground", "", false},
		{"Jane Doe", "url(https://example.invalid/a)", "#fff", "foreground", "", false},
		{"Jane Doe", "#fff", "javascript:alert(1)", "foreground", "", false},
		{"Jane Doe", "#fff", "#fff", "expression(alert(1))", "", false},
		{"Jane Doe", "#fff", "#fff", "background", "Arial; fill:red", false},
		{"Jane Doe", "#fff", "#fff", "background", "<b>", false},
		{"Jane Doe", "#fff", "#fff", "background", "x(y)", false},
		{"Jane Doe", "#fff", "#fff", "background", "x\"y", false},
		{"Jane Doe", "\xff", "#fff", "foreground", "", false},
	} {
		a, err := base.Create(tc.name)
		if err != nil {
			t.Fatal(err)
		}
		a, err = a.With(Background(tc.background), Foreground(tc.foreground), BorderColor(tc.border), FontFamily(tc.family))
		var svg string
		if err == nil {
			svg, err = a.SafeSVG()
			if err != nil && !errors.Is(err, ErrUnsafeSVG) {
				t.Errorf("%q %q %q %q: %v, want an error that wraps ErrUnsafeSVG", tc.background, tc.foreground, tc.border, tc.family, err)
				continue
			}
		}
		if (err == nil) != tc.safe {
			t.Errorf("background %q, foreground %q, border %q, family %q: safe = %v", tc.background, tc.foreground, tc.border, tc.family, err == nil)
			continue
		}
		if err != nil {
			refused++
			continue
		}
		accepted++
		if err := walkSVG(svg); err != nil {
			t.Errorf("%q: an accepted SVG is not the template's shape: %v\n%s", tc.background, err, svg)
		}
	}
	if accepted == 0 || refused == 0 {
		t.Fatalf("%d accepted and %d refused", accepted, refused)
	}
}
