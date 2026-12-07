package avatar

import (
	"encoding/base64"
	"errors"
	"fmt"
	"testing"
)

// The replay harness in conformance_test.go drives the package's resolution
// code with PHP's own operations, on PHP's object model. This one uses the
// exported API only, as an application does: a fixture's profile becomes
// options for New, and each operation a call on the Avatar. Where the port
// deliberately differs from PHP, the case asserts that difference.

// errMissingFont marks a fixture operation that sets a font file PHP cannot
// read either: PHP keeps the path and fails when it renders, the port refuses
// the file when it is loaded.
var errMissingFont = errors.New("the fixture sets a font file that does not exist")

// publicOptions are the options for the keys partial marks as set, with their
// values taken from full: the same keys overlaid on a base configuration.
func publicOptions(partial, full settings) []Option {
	var opts []Option
	if partial.set.has(fWidth) || partial.set.has(fHeight) {
		opts = append(opts, Dimension(full.width, full.height))
	}
	if partial.set.has(fBorderSize) || partial.set.has(fBorderColor) || partial.set.has(fBorderRadius) {
		opts = append(opts, Border(full.border.Size, full.border.Color, full.border.Radius))
	}
	for _, o := range []struct {
		field fieldSet
		opt   Option
	}{
		{fShape, WithShape(full.shape)},
		{fChars, Chars(full.chars)},
		{fFontSize, FontSize(full.fontSize)},
		{fResponsive, Responsive(full.responsive)},
		{fASCII, ASCII(full.ascii)},
		{fUppercase, Uppercase(full.uppercase)},
		{fRTL, RTL(full.rtl)},
		{fFontFamily, FontFamily(full.fontFamily)},
		{fBackgrounds, Backgrounds(full.backgrounds...)},
		{fForegrounds, Foregrounds(full.foregrounds...)},
	} {
		if partial.set.has(o.field) {
			opts = append(opts, o.opt)
		}
	}
	if partial.set.has(fFonts) && len(full.fonts) > 0 {
		opts = append(opts, Fonts(full.fonts...))
	}
	return opts
}

// publicThemeOptions reads a theme's config array: its options, and the same
// keys overlaid on base.
func publicThemeOptions(theme, base settings) []Option {
	return publicOptions(theme, base.overlay(theme))
}

// publicBase builds the base avatar of a fixture profile the way an application
// would.
func publicBase(in *ordered) (Avatar, error) {
	switch in.member("profile").string() {
	case "laravel_config":
		return New(ConfigDefaults())
	case "custom":
		cfg := in.member("config")
		partial := new(phpAvatar).settingsFromConfig(cfg)
		standalone := standaloneSettings()
		base := standalone.overlay(partial)
		opts := publicOptions(partial, base)
		if themes := cfg.member("themes"); themes != nil && !themes.isNull() {
			for _, name := range themes.keys {
				opts = append(opts, AddTheme(name, publicThemeOptions(new(phpAvatar).settingsFromConfig(themes.obj[name]), base)...))
			}
		}
		if sel := cfg.member("theme"); sel != nil && !sel.isNull() {
			opts = append(opts, Theme(themeNames(sel)...))
		}
		return New(opts...)
	default:
		return New()
	}
}

func themeNames(sel *ordered) []string {
	if sel.kind == 's' {
		return []string{sel.str}
	}
	return sel.strings()
}

// publicApply performs one fixture operation through the exported API.
func publicApply(a Avatar, op *ordered) (Avatar, error) {
	switch name := op.member("op").string(); name {
	case "create":
		return a.Create(op.member("name").string())
	case "create_bytes_base64":
		raw, err := base64.StdEncoding.DecodeString(op.member("bytes").string())
		if err != nil {
			return a, err
		}
		return a.Create(string(raw))
	case "setBackground":
		return a.With(Background(op.member("color").string()))
	case "setForeground":
		return a.With(Foreground(op.member("color").string()))
	case "setDimension":
		width := op.member("width").integer()
		height := width
		if h := op.member("height"); h != nil && !h.isNull() && h.number() != 0 {
			height = h.integer()
		}
		return a.With(Dimension(width, height))
	case "setResponsive":
		return a.With(Responsive(op.member("responsive").boolean()))
	case "setFontSize":
		return a.With(FontSize(op.member("size").number()))
	case "setFontFamily":
		return a.With(FontFamily(op.member("family").string()))
	case "setBorder":
		radius := 0
		if r := op.member("radius"); r != nil && !r.isNull() {
			radius = r.integer()
		}
		option := Border(op.member("size").integer(), op.member("color").string(), radius)
		return a.With(option)
	case "setBorderRadius":
		current := a.Border()
		option := Border(current.Size, current.Color, op.member("radius").integer())
		return a.With(option)
	case "setShape":
		return a.With(WithShape(Shape(op.member("shape").string())))
	case "setChars":
		return a.With(Chars(op.member("chars").integer()))
	case "setFont":
		font := phpPathFont(op.member("path").string())
		if !phpFontExists(font) {
			return a, errMissingFont
		}
		return a.With(Font(DefaultFont()))
	case "setTheme":
		return a.With(Theme(themeNames(op.member("theme"))...))
	case "addTheme":
		theme := new(phpAvatar).settingsFromConfig(op.member("theme"))
		return a.With(AddTheme(op.member("name").string(), publicThemeOptions(theme, a.cfg.base)...))
	case "applyTheme":
		theme := new(phpAvatar).settingsFromConfig(op.member("theme"))
		return a.ApplyTheme(publicThemeOptions(theme, a.cfg.base)...)
	default:
		return a, fmt.Errorf("no exported call for the fixture operation %q", name)
	}
}

// TestConformancePublicAPI replays the selection and SVG fixtures through the
// exported API and checks what PHP produced, or the port's stated difference.
func TestConformancePublicAPI(t *testing.T) {
	for _, suite := range []string{"selection", "svg"} {
		cases, _ := loadFixture(t, suite)
		for _, c := range cases {
			t.Run(suite+"/"+c.member("id").string(), func(t *testing.T) { runPublicCase(t, c) })
		}
	}
}

func runPublicCase(t *testing.T, c *ordered) {
	in, expected := c.member("input"), c.member("expected")
	base, err := publicBase(in)
	if err != nil {
		if assertPublicDifference(t, err) {
			return
		}
		t.Fatalf("New: %v", err)
	}
	a := base
	labeled := false
	for _, op := range in.member("ops").list() {
		switch op.member("op").string() {
		case "snapshot":
			label := op.member("label").string()
			labeled = true
			assertPublicSnapshot(t, label, expected.member("value").member(label), a)
			continue
		case "check_membership", "svg_float_sweep", "svg_malformed_utf8_sweep", "toSvg":
			continue // the replay harness covers the object model and the sweeps
		}
		if op.member("op").string() == "setFont" {
			// The port refuses a font file that cannot be read when it is loaded.
			if font := phpPathFont(op.member("path").string()); !phpFontExists(font) {
				if _, err := LoadFont(op.member("path").string()); !errors.Is(err, ErrInvalidFont) {
					t.Errorf("LoadFont(%q): %v, want an error that wraps ErrInvalidFont", op.member("path").string(), err)
				}
				return
			}
		}
		a, err = publicApply(a, op)
		if err != nil {
			if assertPublicDifference(t, err) {
				return
			}
			t.Fatalf("%s: %v", op.member("op").string(), err)
		}
	}
	// Without a labeled snapshot, the fixture's value is the final state, unless
	// the case only checks pool membership, which the replay harness covers.
	if !labeled && expected.member("value").member("name") != nil {
		assertPublicSnapshot(t, "final", expected.member("value"), a)
	}
}

// assertPublicDifference reports whether err is one of the port's stated
// differences from PHP, after checking that it is.
func assertPublicDifference(t *testing.T, err error) bool {
	t.Helper()
	switch {
	case errors.Is(err, ErrInvalidShape):
		// Shapes are a closed set: PHP's SVG draws no shape for an unknown
		// one, and its raster accepts "Circle".
		return true
	case errors.Is(err, ErrUnknownTheme):
		// PHP ignores a theme it does not know; the port refuses it.
		return true
	default:
		return false
	}
}

// assertPublicSnapshot compares what the getters return with PHP's snapshot of
// the same state.
func assertPublicSnapshot(t *testing.T, label string, want *ordered, a Avatar) {
	t.Helper()
	if want == nil || want.kind != 'o' {
		t.Fatalf("%s: the fixture has no snapshot here", label)
	}
	border := a.Border()
	values := []struct {
		key  string
		have any
	}{
		{"name", a.Name()},
		{"shape", string(a.Shape())},
		{"chars", a.Chars()},
		{"width", a.Width()},
		{"height", a.Height()},
		{"responsive", a.Responsive()},
		{"fontSize", a.FontSize()},
		{"background", a.Background()},
		{"foreground", a.Foreground()},
		{"borderSize", border.Size},
		{"borderColor", border.Color},
		{"borderRadius", border.Radius},
		{"font_basename", a.Font().Name()},
	}
	for _, v := range values {
		php := want.member(v.key)
		var same bool
		switch have := v.have.(type) {
		case string:
			same = php.kind == 's' && php.str == have
		case bool:
			same = php.kind == 'b' && php.b == have
		case int:
			same = php.kind == 'n' && php.num == float64(have)
		case float64:
			same = php.kind == 'n' && php.num == have
		}
		if !same {
			t.Errorf("%s: %s = %v, PHP %v", label, v.key, v.have, php.value())
		}
	}
	// PHP builds the initials lazily; once it has, they are the port's.
	if php := want.member("initials"); php.string() != "" && php.str != a.Initials() {
		t.Errorf("%s: initials = %q, PHP %q", label, a.Initials(), php.str)
	}
	family := a.FontFamily()
	if php := want.member("fontFamily"); php.isNull() && family != "" || !php.isNull() && php.string() != family {
		t.Errorf("%s: fontFamily = %q, PHP %v", label, family, php.value())
	}
}

// value is the node as a printable value.
func (v *ordered) value() any {
	switch {
	case v == nil:
		return nil
	case v.kind == 'z':
		return nil
	case v.kind == 's':
		return v.str
	case v.kind == 'n':
		return v.num
	case v.kind == 'b':
		return v.b
	}
	return "…"
}

// TestSVGThroughTheExportedAPI renders every SVG fixture from an avatar built
// with the exported calls and compares the markup with PHP's byte for byte.
func TestSVGThroughTheExportedAPI(t *testing.T) {
	cases, _ := loadFixture(t, "svg")
	for _, c := range cases {
		id := c.member("id").string()
		t.Run(id, func(t *testing.T) {
			in, expected := c.member("input"), c.member("expected")
			a, err := publicBase(in)
			if err != nil {
				if assertPublicDifference(t, err) {
					return
				}
				t.Fatal(err)
			}
			for _, op := range in.member("ops").list() {
				if name := op.member("op").string(); name == "svg_float_sweep" || name == "svg_malformed_utf8_sweep" {
					t.Skip("the sweeps have their own tests")
				}
			}
			for _, op := range in.member("ops").list() {
				switch op.member("op").string() {
				case "svg_float_sweep", "svg_malformed_utf8_sweep", "toSvg":
					continue
				}
				if a, err = publicApply(a, op); err != nil {
					if assertPublicDifference(t, err) {
						return
					}
					t.Fatalf("%s: %v", op.member("op").string(), err)
				}
			}
			assertPHPOutput(t, expected, []byte(a.SVG()))
		})
	}
}
