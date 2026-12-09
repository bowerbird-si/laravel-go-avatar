package avatar

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixtureCase returns one case of a fixture file by its id.
func fixtureCase(t *testing.T, suite, id string) (input, expected *ordered) {
	t.Helper()
	cases, _ := loadFixture(t, suite)
	for _, c := range cases {
		if c.member("id").string() == id {
			return c.member("input"), c.member("expected")
		}
	}
	t.Fatalf("no %s case with id %s", suite, id)
	return nil, nil
}

// phpRaster builds the avatar the PHP generator built for its raster cases:
// PHP's standalone defaults with the bundled Open Sans Bold as the only font.
func phpRaster(t *testing.T, name string, opts ...Option) Avatar {
	t.Helper()
	a, err := New(append([]Option{Fonts(DefaultFont()), Font(DefaultFont())}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	a, err = a.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestConformanceExportHelpers(t *testing.T) {
	t.Run("export-sanitize-filename", func(t *testing.T) {
		_, expected := fixtureCase(t, "hd", "export-sanitize-filename")
		value := expected.member("value")
		for input, key := range map[string]string{
			`file/name\with:unsafe*chars?"<>|`:     "unsafe_chars",
			"file___with___multiple___underscores": "multiple_underscores",
			"___hello___":                          "leading_trailing_underscores",
		} {
			if got, want := SanitizeFilename(input), value.member(key).string(); got != want {
				t.Errorf("%q: %q, PHP %q", input, got, want)
			}
		}
		long := len(SanitizeFilename(strings.Repeat("a", 150)))
		if long != int(value.member("long_truncated_len").number()) {
			t.Errorf("150 letters are cut to %d bytes, PHP %v", long, value.member("long_truncated_len").number())
		}
	})

	t.Run("export-watermark-positions", func(t *testing.T) {
		// The generator asked for a 24 pixel watermark on a 256x256 avatar.
		_, expected := fixtureCase(t, "hd", "export-watermark-positions")
		value := expected.member("value")
		for _, position := range value.keys {
			want := value.obj[position].list()
			x, y := watermarkAnchor(Position(position), 256, 256, 24)
			if x != int(want[0].number()) || y != int(want[1].number()) {
				t.Errorf("%s: anchor %d,%d, PHP %v,%v", position, x, y, want[0].number(), want[1].number())
			}
		}
	})

	t.Run("export-formats-options-stats", func(t *testing.T) {
		_, expected := fixtureCase(t, "hd", "export-formats-options-stats")
		value := expected.member("value")
		for _, name := range value.member("formats").strings() {
			if _, err := ParseFormat(name); err != nil {
				t.Errorf("format %s: %v", name, err)
			}
		}
		if _, err := ParseFormat("bmp"); !errors.Is(err, ErrUnsupportedFormat) {
			t.Errorf(`"bmp": %v, want an error that wraps ErrUnsupportedFormat`, err)
		}
		if DefaultJPEGQuality != int(value.member("default_options").member("jpg").member("quality").number()) {
			t.Errorf("the JPEG default quality is %d", DefaultJPEGQuality)
		}
		dimensions := value.member("stats").member("image_dimensions")
		a, err := New(Dimension(int(dimensions.member("width").number()), int(dimensions.member("height").number())))
		if err != nil {
			t.Fatal(err)
		}
		estimates := a.EstimateFileSizes()
		sizes := value.member("stats").member("estimated_file_sizes")
		for name, got := range map[string]int{"png": estimates.PNG, "jpg": estimates.JPEG, "webp": estimates.WebP} {
			if want := fmt.Sprintf("%d bytes (estimated)", got); want != sizes.member(name).string() {
				t.Errorf("%s estimate %q, PHP %q", name, want, sizes.member(name).string())
			}
		}
	})

	t.Run("export-image-writes-then-type-error", func(t *testing.T) {
		// PHP's exportImage writes the file, then fails on its return type.
		_, expected := fixtureCase(t, "hd", "export-image-writes-then-type-error")
		sideEffects := expected.member("side_effects")
		if !sideEffects.member("file_written_before_error").boolean() {
			t.Fatal("the fixture no longer records the written file")
		}
		a := phpRaster(t, "Jane Doe", Dimension(32, 32), FontSize(14))
		got := rasterOutput(t, a, PNGFormat)
		// PHP's ink count for this avatar is degenerate: its border sample is
		// white like the initials, so only four anti-aliased pixels count.
		assertRasterMeta(t, sideEffects.member("written_image"), got, 4)
		if !got.hasInk {
			t.Error("Go drew no initials")
		}

		dir := t.TempDir()
		files, err := a.ExportFormats(dir, "written", []Format{PNGFormat})
		if err != nil || len(files) != 1 {
			t.Fatalf("ExportFormats: %v (%d files)", err, len(files))
		}
		written, err := os.ReadFile(files[0].Path)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(written))
		if err != nil || cfg.Width != 32 || cfg.Height != 32 {
			t.Errorf("the written file is a %dx%d image: %v", cfg.Width, cfg.Height, err)
		}
	})

	t.Run("export-sprite-sheet", func(t *testing.T) {
		_, expected := fixtureCase(t, "hd", "export-sprite-sheet")
		value := expected.member("value")
		base := phpRaster(t, "Sprite User", Dimension(32, 32), FontSize(14))
		red, err := base.With(Background("#ff0000"), Foreground("#ffffff"), WithShape(Circle))
		if err != nil {
			t.Fatal(err)
		}
		green, err := base.With(Background("#00ff00"), Foreground("#000000"), WithShape(Square))
		if err != nil {
			t.Fatal(err)
		}
		blue, err := base.With(Background("#0000ff"), Foreground("#000000"), WithShape(Square))
		if err != nil {
			t.Fatal(err)
		}
		sheet, err := SpriteSheetWithWidth(3, red, green, blue)
		if err != nil {
			t.Fatal(err)
		}
		if sheet.Bounds().Dx() != int(value.member("width").number()) || sheet.Bounds().Dy() != int(value.member("height").number()) {
			t.Errorf("sprite sheet is %dx%d, PHP %vx%v", sheet.Bounds().Dx(), sheet.Bounds().Dy(), value.member("width").number(), value.member("height").number())
		}
		r, g, b, a := sheet.At(64+3, 3).RGBA()
		if r != 0 || g != 0 || b != 0xffff || a != 0xffff {
			t.Errorf("the third cell is #%02x%02x%02x, PHP blue", r>>8, g>>8, b>>8)
		}
		// PHP's export leaks the last variation's style into the avatar it
		// was called on; the Go avatars keep theirs.
		if base.Shape() != Circle || base.Foreground() != "#FFFFFF" || base.Background() != "#CCCCCC" {
			t.Errorf("the base avatar changed: %s %s %s", base.Shape(), base.Foreground(), base.Background())
		}
	})

	t.Run("hd-response-content-hash-and-filename", func(t *testing.T) {
		// PHP's generateContentHash keeps eight characters of an md5 over a
		// short list. Here the hash is sixteen of a SHA-256, and covers
		// everything the avatar renders.
		_, expected := fixtureCase(t, "hd", "hd-response-content-hash-and-filename")
		value := expected.member("value")
		if !value.member("same_input_same_hash").boolean() || !value.member("different_bg_different_hash").boolean() {
			t.Fatal("the fixture changed")
		}
		a := phpRaster(t, "Test User", Background("#112233"), Foreground("#ffffff"))
		hash := a.ContentHash()
		if len(hash) != 16 || a.ContentHash() != hash {
			t.Errorf("content hash %q", hash)
		}
		for name, change := range map[string]Option{
			"background": Background("#FF0000"), "initials": Chars(1), "border radius": BorderRadius(4),
			"responsive flag": Responsive(true), "font family": FontFamily("serif"),
		} {
			other, err := a.With(change)
			if err != nil {
				t.Fatal(err)
			}
			if other.ContentHash() == hash {
				t.Errorf("the content hash ignores the %s", name)
			}
		}
	})
}

func TestConformanceRasterOutput(t *testing.T) {
	t.Run("raster-to-base64-and-to-string", func(t *testing.T) {
		in, expected := fixtureCase(t, "raster", "raster-to-base64-and-to-string")
		value := expected.member("value")
		a := phpRaster(t, in.member("name").string(),
			Dimension(in.member("width").integer(), in.member("height").integer()),
			Backgrounds("#2196F3"), Foregrounds("#FFFFFF"))
		dataURI, err := a.Base64()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(dataURI, "data:image/png;base64,") {
			t.Errorf("Base64() = %.40q", dataURI)
		}
		// PHP's __toString is toBase64(); the data URI is the string here.
		// The 48 pixel initials cover most of this 32 pixel image, so PHP's fill
		// samples hit the glyph and its ink count measures the blue area instead.
		assertRasterMeta(t, value.member("image"), rasterOutput(t, a, PNGFormat), 4)

		// Image() is the raster the PNG file holds.
		img, err := a.Image()
		if err != nil {
			t.Fatal(err)
		}
		pngData, err := a.PNG()
		if err != nil {
			t.Fatal(err)
		}
		decoded, _, err := image.Decode(bytes.NewReader(pngData))
		if err != nil {
			t.Fatal(err)
		}
		for _, pt := range [][2]int{{0, 0}, {16, 16}, {31, 31}, {20, 5}} {
			if got, want := color.NRGBAModel.Convert(decoded.At(pt[0], pt[1])), img.At(pt[0], pt[1]); got != want {
				t.Errorf("pixel %v: PNG %v, Image() %v", pt, got, want)
			}
		}
		if img.Bounds().Dx() != in.member("width").integer() {
			t.Errorf("Image() is %dx%d", img.Bounds().Dx(), img.Bounds().Dy())
		}
	})

	t.Run("raster-save-png-jpg-webp", func(t *testing.T) {
		in, expected := fixtureCase(t, "raster", "raster-save-png-jpg-webp")
		a := phpRaster(t, in.member("name").string(),
			Dimension(in.member("width").integer(), in.member("height").integer()),
			Backgrounds("#4CAF50"), Foregrounds("#FFFFFF"))
		for _, f := range in.member("formats").list() {
			name, quality := f.member("ext").string(), f.member("quality").integer()
			format, err := ParseFormat(name)
			if err != nil {
				t.Fatal(err)
			}
			// PHP's JPEG and lossy WebP shift colors; its JPEG decoder differs from Go's.
			got := rasterOutput(t, a, format, Quality(quality))
			tolerance := 4
			if format != PNGFormat {
				tolerance = 24
			}
			assertRasterMeta(t, expected.member("value").member(name), got, tolerance)
			assertGlyphBox(t, "raster-save-png-jpg-webp/"+name, expected.member("value").member(name), got)

			// Save takes the format from the file extension and writes what Encode returns.
			path := filepath.Join(t.TempDir(), "out."+name)
			if err := a.Save(path, Quality(quality)); err != nil {
				t.Fatal(err)
			}
			written, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := a.Encode(format, Quality(quality))
			if err != nil || !bytes.Equal(written, encoded) {
				t.Errorf("%s: Save wrote %d bytes, Encode %d: %v", name, len(written), len(encoded), err)
			}
		}
		if err := a.Save(filepath.Join(t.TempDir(), "out.bmp")); !errors.Is(err, ErrUnsupportedFormat) {
			t.Errorf("a file without a known extension: %v", err)
		}
	})
}

func TestExportFiles(t *testing.T) {
	a := phpRaster(t, "Jane Doe", Dimension(32, 32), FontSize(14))
	sizes := []ResponsiveSize{
		{Name: "small", Width: 16, Height: 16, FontSize: 7},
		{Name: "large", Width: 48, Height: 48, FontSize: 21},
	}
	dir := t.TempDir()

	responsive, err := a.ExportResponsive(dir, "jane doe", sizes, PNGFormat)
	if err != nil || len(responsive) != 2 {
		t.Fatalf("ExportResponsive: %v (%d files)", err, len(responsive))
	}
	wantSizes := map[string]int{"jane doe_small.png": 16, "jane doe_large.png": 48}
	for _, file := range responsive {
		data, err := os.ReadFile(file.Path)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != wantSizes[filepath.Base(file.Path)] || cfg.Height != cfg.Width {
			t.Errorf("%s is a %dx%d image: %v", file.Path, cfg.Width, cfg.Height, err)
		}
	}

	formats, err := a.ExportFormats(dir, "jane doe", []Format{PNGFormat, JPEGFormat, WebPFormat})
	if err != nil || len(formats) != 3 {
		t.Fatalf("ExportFormats: %v (%d files)", err, len(formats))
	}
	for i, name := range []string{"jane doe.png", "jane doe.jpg", "jane doe.webp"} {
		if filepath.Base(formats[i].Path) != name {
			t.Errorf("file %d is %s, want %s", i, formats[i].Path, name)
		}
	}

	bulk, err := a.BulkExport(dir, []string{"Jane Doe", "Ann Lee"}, PNGFormat)
	if err != nil || len(bulk) != 2 {
		t.Fatalf("BulkExport: %v (%d files)", err, len(bulk))
	}
	jane, _ := a.Create("Jane Doe")
	ann, _ := a.Create("Ann Lee")
	if filepath.Base(bulk[0].Path) != "Jane Doe_"+jane.ContentHash()+".png" || filepath.Base(bulk[1].Path) != "Ann Lee_"+ann.ContentHash()+".png" {
		t.Errorf("bulk export wrote %s and %s", bulk[0].Path, bulk[1].Path)
	}
	for _, file := range append(append([]ExportedFile{}, responsive...), append(formats, bulk...)...) {
		if _, err := os.Stat(file.Path); err != nil {
			t.Errorf("%s was not written: %v", file.Path, err)
		}
	}

	// A watermark changes the picture, and the options that encode it.
	watermark, err := NewWatermark("©", WatermarkPosition(TopLeft))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := a.PNG()
	if err != nil {
		t.Fatal(err)
	}
	marked, err := a.Encode(PNGFormat, WithWatermark(watermark))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(plain, marked) {
		t.Error("the watermark changed nothing")
	}
	plainKey, err := EncodeFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	markedKey, err := EncodeFingerprint(WithWatermark(watermark))
	if err != nil || plainKey == markedKey {
		t.Errorf("encode option keys %q and %q: %v", plainKey, markedKey, err)
	}
	if _, err := a.Encode(SVGFormat, WithWatermark(watermark)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("a watermark on SVG output: %v", err)
	}
	for _, bad := range []EncodeOption{WithWatermark(Watermark{})} {
		if _, err := a.Encode(PNGFormat, bad); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("a watermark that was not built: %v", err)
		}
	}
	if _, err := NewWatermark("x", WatermarkOpacity(0)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("opacity 0: %v", err)
	}
	// The margin is 5% of the width unless it is set, PHP's default.
	edge := &state{width: 200}
	if _, margin := watermark.resolve(edge); margin != 10 {
		t.Errorf("the default margin on a 200 pixel avatar is %d, want 10", margin)
	}
	flush, err := NewWatermark("x", WatermarkMargin(0))
	if err != nil {
		t.Fatal(err)
	}
	if _, margin := flush.resolve(edge); margin != 0 {
		t.Errorf("margin 0 resolved to %d", margin)
	}
	if _, err := NewWatermark("x", WatermarkMargin(-1)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("a negative margin: %v", err)
	}
	// PHP's default `opacity` 0.3 sets alpha directly, so its watermark is 30% opaque.
	if watermark.opacity != 0.3 {
		t.Errorf("the default opacity is %v", watermark.opacity)
	}
	defaultKey, err := EncodeFingerprint(WithWatermark(watermark))
	if err != nil {
		t.Fatal(err)
	}
	flushKey, err := EncodeFingerprint(WithWatermark(flush))
	if err != nil || flushKey == defaultKey {
		t.Errorf("a 5%% margin and no margin share the key %q: %v", flushKey, err)
	}
}

func TestWatermarkAlpha(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []WatermarkOption
		want byte
	}{
		{name: "default opaque color", want: 77},
		{name: "translucent color with default opacity", opts: []WatermarkOption{WatermarkColor("#ffffff80")}, want: 77},
		{name: "translucent color with explicit opacity", opts: []WatermarkOption{WatermarkColor("#ffffff80"), WatermarkOpacity(0.5)}, want: 128},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := append([]WatermarkOption{WatermarkFontSize(32)}, tc.opts...)
			watermark, err := NewWatermark("H", opts...)
			if err != nil {
				t.Fatal(err)
			}
			const size = 128
			img := image.NewNRGBA(image.Rect(0, 0, size, size))
			if err := drawWatermark(img, watermark, &state{width: size, height: size, font: DefaultFont()}); err != nil {
				t.Fatal(err)
			}
			var alpha byte
			for i := 3; i < len(img.Pix); i += 4 {
				alpha = max(alpha, img.Pix[i])
			}
			if alpha != tc.want {
				t.Errorf("maximum watermark alpha = %d, want %d", alpha, tc.want)
			}
		})
	}
	if _, err := NewWatermark("H", WatermarkOpacity(0)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("zero opacity = %v, want ErrInvalidOption", err)
	}
}

func TestConformanceConfigDefaults(t *testing.T) {
	_, expected := fixtureCase(t, "config", "config-base-defaults")
	value := expected.member("value")

	a, err := New(ConfigDefaults())
	if err != nil {
		t.Fatal(err)
	}
	if string(a.Shape()) != value.member("shape").string() {
		t.Errorf("shape %q, PHP %q", a.Shape(), value.member("shape").string())
	}
	if a.Width() != int(value.member("width").number()) || a.Height() != int(value.member("height").number()) {
		t.Errorf("size %dx%d", a.Width(), a.Height())
	}
	if a.Chars() != int(value.member("chars").number()) || a.FontSize() != value.member("fontSize").number() {
		t.Errorf("chars %d, font size %v", a.Chars(), a.FontSize())
	}
	if a.Responsive() != value.member("responsive").boolean() {
		t.Errorf("responsive %v", a.Responsive())
	}
	if got, want := strings.Join(a.Backgrounds(), " "), strings.Join(value.member("backgrounds").strings(), " "); got != want {
		t.Errorf("backgrounds %s, PHP %s", got, want)
	}
	if got, want := strings.Join(a.Foregrounds(), " "), strings.Join(value.member("foregrounds").strings(), " "); got != want {
		t.Errorf("foregrounds %s, PHP %s", got, want)
	}
	border := value.member("border")
	style := a.Border()
	if style.Size != int(border.member("size").number()) || style.Color != border.member("color").string() || style.Radius != int(border.member("radius").number()) {
		t.Errorf("border %+v", style)
	}
	// PHP's font pool also lists Rockwell, which is proprietary; this port
	// bundles Open Sans Bold only.
	if a.Font().Name() != "OpenSans-Bold.ttf" {
		t.Errorf("font %q", a.Font().Name())
	}
	for _, name := range value.member("themes").keys {
		php := value.member("themes").obj[name]
		themed, err := New(ConfigDefaults(), Theme(name))
		if err != nil {
			t.Fatalf("theme %s: %v", name, err)
		}
		if got, want := strings.Join(themed.Backgrounds(), " "), strings.Join(php.member("backgrounds").strings(), " "); got != want {
			t.Errorf("theme %s backgrounds %s, PHP %s", name, got, want)
		}
		if got, want := strings.Join(themed.Foregrounds(), " "), strings.Join(php.member("foregrounds").strings(), " "); got != want {
			t.Errorf("theme %s foregrounds %s, PHP %s", name, got, want)
		}
	}

	// config-hd-defaults: the HD dimensions and the responsive sizes.
	_, hd := fixtureCase(t, "config", "config-hd-defaults")
	hdValue := hd.member("value")
	hdAvatar, err := New(ConfigDefaults(), HDDefaults())
	if err != nil {
		t.Fatal(err)
	}
	phpHD := hdValue.member("hd")
	if hdAvatar.Width() != int(phpHD.member("width").number()) || hdAvatar.FontSize() != phpHD.member("fontSize").number() {
		t.Errorf("HD defaults %dx%d font %v", hdAvatar.Width(), hdAvatar.Height(), hdAvatar.FontSize())
	}
	phpSizes := hdValue.member("responsive_sizes")
	sizes := DefaultResponsiveSizes()
	if len(sizes) != len(phpSizes.keys) {
		t.Fatalf("%d responsive sizes, PHP %d", len(sizes), len(phpSizes.keys))
	}
	for i, name := range phpSizes.keys {
		php := phpSizes.obj[name]
		got := sizes[i]
		if got.Name != name || got.Width != int(php.member("width").number()) || got.FontSize != php.member("fontSize").number() {
			t.Errorf("responsive size %d = %+v, PHP %s", i, got, name)
		}
	}
	phpThemes := hdValue.member("hd_themes")
	for _, name := range phpThemes.keys {
		php := phpThemes.obj[name]
		themed, err := New(ConfigDefaults(), HDThemes(), Theme(name))
		if err != nil {
			t.Fatalf("HD theme %s: %v", name, err)
		}
		if themed.Width() != int(php.member("width").number()) || themed.FontSize() != php.member("fontSize").number() ||
			strings.Join(themed.Backgrounds(), " ") != strings.Join(php.member("backgrounds").strings(), " ") {
			t.Errorf("HD theme %s: %dx%d font %v %s", name, themed.Width(), themed.Height(), themed.FontSize(), themed.Backgrounds())
		}
	}
}
