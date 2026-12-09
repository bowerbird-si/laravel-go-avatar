package avatar

import (
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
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
		option := BorderRadius(op.member("radius").integer())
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
	id, in, expected := c.member("id").string(), c.member("input"), c.member("expected")
	a, err := publicBase(in)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	labeled := false
	for _, op := range in.member("ops").list() {
		name := op.member("op").string()
		switch name {
		case "snapshot":
			label := op.member("label").string()
			labeled = true
			assertPublicSnapshot(t, label, expected.member("value").member(label), a)
			continue
		case "check_membership", "svg_float_sweep", "svg_malformed_utf8_sweep", "toSvg":
			continue // the replay harness covers the object model and the sweeps
		}
		if name == "setFont" && !phpFontExists(phpPathFont(op.member("path").string())) {
			// The port refuses a font file that cannot be read when it is loaded.
			r, ok := refusalOf(id, name)
			if !ok {
				t.Fatalf("%s: a font file that cannot be read is not an expected difference here", name)
			}
			if _, err := LoadFont(op.member("path").string()); !errors.Is(err, ErrInvalidFont) {
				t.Errorf("%s: LoadFont gives %v, want an error that wraps ErrInvalidFont: %s", name, err, r.why)
			}
			return
		}
		a, err = publicApply(a, op)
		if err != nil {
			r, ok := refusalOf(id, name)
			if !ok || r.op != name {
				t.Fatalf("%s: %v (not an expected difference of this case)", name, err)
			}
			var want error
			if name == "setShape" {
				want = ErrInvalidShape
			} else {
				want = ErrUnknownTheme
			}
			if !errors.Is(err, want) {
				t.Fatalf("%s: %v, want an error that wraps %v: %s", name, err, want, r.why)
			}
			return
		}
	}
	if svg := a.SVG(); svg == "" {
		t.Fatal("the avatar renders no markup")
	}
	// Without a labeled snapshot, the fixture's value is the final state, unless
	// the case only checks pool membership, which the replay harness covers.
	if !labeled && expected.member("value").member("name") != nil {
		assertPublicSnapshot(t, "final", expected.member("value"), a)
	}
}

// refusalOf a fixture case is the difference the port makes there, and the
// operation that makes it. Only these cases may end early with an error.
var portRefusals = map[string]refusal{
	"svg-unknown-shape-triangle":             {op: "setShape", why: "an unknown shape is an error; PHP's SVG draws no shape"},
	"svg-cased-shape-circle":                 {op: "setShape", why: `"Circle" in another letter case is an error; PHP's raster accepts it`},
	"selection-theme-unknown-string-noop":    {op: "setTheme", why: "an unknown theme is an error; PHP ignores it"},
	"selection-theme-runtime-wildcard-noop":  {op: "setTheme", why: `a lone "*" is an error on an avatar; PHP ignores it there`},
	"selection-theme-unknown-array-fallback": {op: "setTheme", why: "an unknown name in a list is an error; PHP falls back"},
	"selection-set-font-valid-and-invalid":   {op: "setFont", why: "a font file that cannot be read is an error; PHP ignores the path"},
}

type refusal struct{ op, why string }

func refusalOf(caseID, op string) (refusal, bool) {
	r, ok := portRefusals[caseID]
	return r, ok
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
				t.Fatal(err)
			}
			for _, op := range in.member("ops").list() {
				name := op.member("op").string()
				switch name {
				case "toSvg":
					continue
				case "svg_float_sweep":
					assertPublicFontSizeSweep(t, a, op.member("values").list(), expected.member("value").list())
					return
				case "svg_malformed_utf8_sweep":
					t.Skip("the replay harness covers malformed UTF-8 bytes")
				}
				if a, err = publicApply(a, op); err != nil {
					if r, ok := refusalOf(id, name); ok && r.op == name && errors.Is(err, ErrInvalidShape) {
						return // this case's stated difference
					}
					t.Fatalf("%s: %v", name, err)
				}
			}
			assertPHPOutput(t, expected, []byte(a.SVG()))
		})
	}
}

func assertPublicFontSizeSweep(t *testing.T, a Avatar, inputs, expected []*ordered) {
	t.Helper()
	if len(expected) != len(inputs)+1 {
		t.Fatalf("font sweep has %d values and %d expected results", len(inputs), len(expected))
	}
	for i, entry := range expected {
		value := math.Copysign(0, -1) // the oracle records the final input as "-0.0"
		if i < len(inputs) {
			value = inputs[i].number()
		}
		sized, err := a.With(FontSize(value))
		if value <= 0 || value > MaxDimension {
			if !errors.Is(err, ErrInvalidOption) {
				t.Errorf("PHP emits font-size %v, Go should reject it: %v", value, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("FontSize(%v): %v", value, err)
		}
		if got, want := sized.SVG(), entry.member("svg").string(); got != want {
			t.Errorf("FontSize(%v) SVG differs from PHP\nGo:  %s\nPHP: %s", value, got, want)
		}
	}
}

// PHP replaces the width, height and font size with those of the selected
// theme after either setTheme or create. Go keeps explicit With settings.
func TestPublicCreateAndThemeKeepFixedAttributes(t *testing.T) {
	base, err := New(AddTheme("compact", Size(24), FontSize(9)), AddTheme("wide", Size(80), FontSize(30)), Theme("compact"))
	if err != nil {
		t.Fatal(err)
	}
	first, err := base.Create("Jane Doe")
	if err != nil {
		t.Fatal(err)
	}
	if first.Width() != 24 || first.FontSize() != 9 {
		t.Fatal("the first theme was not applied")
	}
	fixed, err := first.With(Dimension(60, 75), FontSize(21.25), Chars(1))
	if err != nil {
		t.Fatal(err)
	}
	themed, err := fixed.With(Theme("wide"))
	if err != nil {
		t.Fatal(err)
	}
	created, err := themed.Create("Alice Smith")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []Avatar{themed, created} {
		if a.Width() != 60 || a.Height() != 75 || a.FontSize() != 21.25 || a.Chars() != 1 ||
			!strings.Contains(a.SVG(), `width="60" height="75"`) ||
			!strings.Contains(a.SVG(), `font-size="21.25"`) {
			t.Errorf("a later theme or Create lost the fixed settings: %s", a.SVG())
		}
	}
	if created.Initials() != "A" || themed.Initials() != "J" {
		t.Errorf("Create selected initials %q and changed the original to %q", created.Initials(), themed.Initials())
	}
}

func TestPublicDimensionsRejectPHPOnlyValues(t *testing.T) {
	for _, size := range [][2]int{{0, 100}, {-1, 100}, {100, -1}, {MaxDimension + 1, 100}} {
		if _, err := (Avatar{}).With(Dimension(size[0], size[1])); !errors.Is(err, ErrInvalidDimension) {
			t.Errorf("Dimension(%d, %d) = %v, want ErrInvalidDimension", size[0], size[1], err)
		}
	}
	square, err := (Avatar{}).With(Dimension(31, 0))
	if err != nil || !strings.Contains(square.SVG(), `width="31" height="31"`) {
		t.Errorf("zero height must use the width: %v, %s", err, square.SVG())
	}
}

func TestPublicSetCharsFixtures(t *testing.T) {
	for _, id := range []string{
		"initials-single-word-chars-1", "initials-single-word-chars-negative",
		"initials-control-only-vertical-tab", "initials-control-only-vertical-tab-chars-1",
		"initials-control-only-vertical-tab-ascii", "initials-control-only-nul",
		"initials-control-only-nbsp", "initials-control-between-words-rtl",
		"initials-email-mixed-case-local-part",
	} {
		t.Run(id, func(t *testing.T) {
			in, expected := fixtureCase(t, "initials", id)
			a, err := (Avatar{}).Create(in.member("name").string())
			if err != nil {
				t.Fatal(err)
			}
			a, err = a.With(Chars(in.member("length").integer()), Uppercase(in.member("uppercase").boolean()),
				ASCII(in.member("ascii").boolean()), RTL(in.member("rtl").boolean()))
			if err != nil {
				t.Fatal(err)
			}
			if got, want := a.Initials(), expected.member("value").string(); got != want {
				t.Errorf("Initials() = %q, PHP %q", got, want)
			}
		})
	}
}

func TestPublicEmptyNamePicksFromThePalette(t *testing.T) {
	in, expected := fixtureCase(t, "selection", "selection-empty-name-membership")
	base, err := publicBase(in)
	if err != nil {
		t.Fatal(err)
	}
	a, err := base.Create("")
	if err != nil {
		t.Fatal(err)
	}
	palette := in.member("config")
	want := expected.member("value")
	if slices.Contains(palette.member("backgrounds").strings(), a.Background()) != want.member("background_in_palette").boolean() ||
		slices.Contains(palette.member("foregrounds").strings(), a.Foreground()) != want.member("foreground_in_palette").boolean() ||
		string(a.Shape()) != want.member("shape").string() {
		t.Errorf("empty name: got %s on %s and %s", a.Foreground(), a.Background(), a.Shape())
	}
}
