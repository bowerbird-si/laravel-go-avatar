package avatar

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	// Decodes the WebP files the fixtures describe.
	_ "golang.org/x/image/webp"
)

const conformanceDir = "testdata/conformance"

// upstreamVersion is the laravolt/avatar release this port follows.
const upstreamVersion = "8.0.2"

// The PHP parity fixtures live in testdata/conformance. The Rust port of
// laravolt/avatar owns them; `scripts/kit parity sync` copies them here.
func loadFixture(t *testing.T, suite string) ([]*ordered, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(conformanceDir, suite+".json"))
	if err != nil {
		t.Fatalf("read %s fixtures: %v", suite, err)
	}
	doc, err := parseOrdered(raw)
	if err != nil {
		t.Fatalf("parse %s fixtures: %v", suite, err)
	}
	format := doc.member("format_version").number()
	if format != 1 {
		t.Fatalf("%s fixtures have format_version %v, this harness reads 1; the fixture format changed", suite, format)
	}
	return doc.member("cases").list(), doc.member("generated_by").member("packages").member("laravolt/avatar").str
}

// ordered is a JSON value that remembers object key order, which PHP arrays
// rely on.
type ordered struct {
	kind byte // o, a, s, n, b, z
	str  string
	num  float64
	b    bool
	keys []string
	obj  map[string]*ordered
	arr  []*ordered
}

func parseOrdered(data []byte) (*ordered, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := parseOrderedValue(dec)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func parseOrderedValue(dec *json.Decoder) (*ordered, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			v := &ordered{kind: 'o', obj: map[string]*ordered{}}
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key := keyTok.(string)
				item, err := parseOrderedValue(dec)
				if err != nil {
					return nil, err
				}
				v.keys = append(v.keys, key)
				v.obj[key] = item
			}
			if _, err := dec.Token(); err != nil { // }
				return nil, err
			}
			return v, nil
		case '[':
			v := &ordered{kind: 'a'}
			for dec.More() {
				item, err := parseOrderedValue(dec)
				if err != nil {
					return nil, err
				}
				v.arr = append(v.arr, item)
			}
			if _, err := dec.Token(); err != nil { // ]
				return nil, err
			}
			return v, nil
		}
		return nil, fmt.Errorf("unexpected delimiter %v", t)
	case string:
		return &ordered{kind: 's', str: t}, nil
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			return nil, err
		}
		return &ordered{kind: 'n', num: f}, nil
	case bool:
		return &ordered{kind: 'b', b: t}, nil
	case nil:
		return &ordered{kind: 'z'}, nil
	}
	return nil, fmt.Errorf("unexpected token %v", tok)
}

func (v *ordered) isNull() bool { return v == nil || v.kind == 'z' }

func (v *ordered) member(key string) *ordered {
	if v == nil || v.kind != 'o' {
		return nil
	}
	return v.obj[key]
}

func (v *ordered) number() float64 {
	if v == nil || v.kind != 'n' {
		return 0
	}
	return v.num
}

func (v *ordered) integer() int { return int(v.number()) }

func (v *ordered) string() string {
	if v == nil || v.kind != 's' {
		return ""
	}
	return v.str
}

func (v *ordered) boolean() bool {
	if v == nil || v.kind != 'b' {
		return false
	}
	return v.b
}

// list returns an array's items, or an object's values in key order.
func (v *ordered) list() []*ordered {
	switch {
	case v == nil:
		return nil
	case v.kind == 'a':
		return v.arr
	case v.kind == 'o':
		out := make([]*ordered, 0, len(v.keys))
		for _, k := range v.keys {
			out = append(out, v.obj[k])
		}
		return out
	case v.kind == 's':
		return []*ordered{v}
	case v.kind == 'z':
		return nil
	}
	return []*ordered{v}
}

func (v *ordered) strings() []string {
	var out []string
	for _, item := range v.list() {
		out = append(out, item.string())
	}
	return out
}

// phpAvatar replays the fixture operations on the PHP object model: mutable
// state, lazy initials, no validation. It shares the package's resolution and
// rendering code, so the fixtures exercise the real implementation.
type phpAvatar struct {
	t       *testing.T
	base    settings
	themes  []namedTheme
	theme   []string
	builder InitialsGenerator
	st      state
}

var missingFonts = map[string]Typeface{}

// phpPathFont maps a fixture font path: "$OPENSANS" and the bundled file name
// are the real font, anything else is a file that does not exist. A missing file
// is a typeface that only carries its name, so snapshots can report the pool.
func phpPathFont(path string) Typeface {
	base := filepath.Base(path)
	if path == "$OPENSANS" || base == "OpenSans-Bold.ttf" {
		return DefaultFont()
	}
	if tf, ok := missingFonts[base]; ok {
		return tf
	}
	tf, err := parseFontWithName(base, openSansBoldTTF)
	if err != nil {
		panic(err)
	}
	missingFonts[base] = tf
	return tf
}

// phpFontExists reports whether a typeface came from a file PHP could open.
func phpFontExists(tf Typeface) bool { return tf.Name() == "OpenSans-Bold.ttf" }

func newPHPAvatar(t *testing.T, cfg *ordered) *phpAvatar {
	t.Helper()
	p := &phpAvatar{t: t, base: standaloneSettings(), builder: DefaultInitials()}
	p.base = p.base.overlay(p.settingsFromConfig(cfg))

	if themes := cfg.member("themes"); themes != nil {
		for _, name := range themes.keys {
			if name == "" {
				continue
			}
			p.addTheme(name, themes.obj[name])
		}
	}
	switch sel := cfg.member("theme"); {
	case sel == nil || sel.isNull():
	case sel.kind == 's':
		p.theme = []string{sel.str}
	default:
		p.theme = sel.strings()
	}

	p.st = zeroState(p.base)
	applySettings(&p.st, &p.base, 0)
	p.initTheme()
	return p
}

// settingsFromConfig reads a PHP config array, marking the keys it has.
func (p *phpAvatar) settingsFromConfig(cfg *ordered) settings {
	s := emptySettings()
	if cfg == nil || cfg.isNull() {
		return s
	}
	set := func(f fieldSet, assign func()) { assign(); s.set |= f }
	if v := cfg.member("shape"); v != nil && !v.isNull() {
		set(fShape, func() { s.shape = Shape(v.string()) })
	}
	if v := cfg.member("chars"); v != nil && !v.isNull() {
		set(fChars, func() { s.chars = v.integer() })
	}
	if v := cfg.member("backgrounds"); v != nil && !v.isNull() {
		set(fBackgrounds, func() { s.backgrounds = v.strings() })
	}
	if v := cfg.member("foregrounds"); v != nil && !v.isNull() {
		set(fForegrounds, func() { s.foregrounds = v.strings() })
	}
	if v := cfg.member("fonts"); v != nil && !v.isNull() {
		set(fFonts, func() { s.fonts = nil })
		for _, item := range v.list() {
			if item.kind == 's' && item.str != "" {
				s.fonts = append(s.fonts, phpPathFont(item.str))
			}
		}
	}
	if v := cfg.member("fontSize"); v != nil && !v.isNull() {
		set(fFontSize, func() { s.fontSize = v.number() })
	}
	if v := cfg.member("width"); v != nil && !v.isNull() {
		set(fWidth, func() { s.width = v.integer() })
	}
	if v := cfg.member("height"); v != nil && !v.isNull() {
		set(fHeight, func() { s.height = v.integer() })
	}
	if v := cfg.member("responsive"); v != nil && !v.isNull() {
		set(fResponsive, func() { s.responsive = v.boolean() })
	}
	if v := cfg.member("ascii"); v != nil && !v.isNull() {
		set(fASCII, func() { s.ascii = v.boolean() })
	}
	if v := cfg.member("uppercase"); v != nil && !v.isNull() {
		set(fUppercase, func() { s.uppercase = v.boolean() })
	}
	if v := cfg.member("rtl"); v != nil && !v.isNull() {
		set(fRTL, func() { s.rtl = v.boolean() })
	}
	if v := cfg.member("fontFamily"); v != nil && !v.isNull() {
		set(fFontFamily, func() { s.fontFamily = v.string() })
	}
	if border := cfg.member("border"); border != nil && !border.isNull() {
		if v := border.member("size"); v != nil && !v.isNull() {
			set(fBorderSize, func() { s.border.Size = v.integer() })
		}
		if v := border.member("color"); v != nil && !v.isNull() {
			set(fBorderColor, func() { s.border.Color = v.string() })
		}
		if v := border.member("radius"); v != nil && !v.isNull() {
			set(fBorderRadius, func() { s.border.Radius = v.integer() })
		}
	}
	return s
}

func (p *phpAvatar) addTheme(name string, cfg *ordered) {
	partial := p.settingsFromConfig(cfg)
	p.themes = append(p.themes, namedTheme{name: name, s: p.base.overlay(partial)})
}

// initTheme is PHP's initTheme with no pinned fields. A font whose file does
// not exist then falls back to the default, like PHP's setFont.
func (p *phpAvatar) initTheme() {
	cfg := &config{base: p.base, themes: p.themes, theme: p.theme, generator: p.builder, random: defaultRandomLetter}
	initTheme(&p.st, cfg, 0)
	if !phpFontExists(p.st.font) {
		p.st.font = DefaultFont()
	}
}

func (p *phpAvatar) create(name string) {
	p.st.name = name
	p.initTheme()
}

func (p *phpAvatar) setFont(path string) {
	if font := phpPathFont(path); phpFontExists(font) {
		p.st.font = font
	}
}

// buildInitial is PHP's lazy buildInitial: initials change only when something
// renders.
func (p *phpAvatar) buildInitial() {
	p.st.initials = p.builder.Initials(p.st.name, InitialsOptions{
		Length: p.st.chars, Uppercase: p.st.uppercase, ASCII: p.st.ascii, RTL: p.st.rtl,
	})
}

func (p *phpAvatar) svg() string {
	p.buildInitial()
	a := Avatar{cfg: &config{generator: p.builder}, state: p.st}
	return a.SVG()
}

func (p *phpAvatar) snapshot() *ordered {
	family := p.st.fontFamily
	v := &ordered{kind: 'o', obj: map[string]*ordered{}}
	add := func(key string, item *ordered) { v.keys = append(v.keys, key); v.obj[key] = item }
	str := func(s string) *ordered { return &ordered{kind: 's', str: s} }
	num := func(f float64) *ordered { return &ordered{kind: 'n', num: f} }
	b := func(b bool) *ordered { return &ordered{kind: 'b', b: b} }
	add("name", str(p.st.name))
	add("initials", str(p.st.initials))
	add("shape", str(string(p.st.shape)))
	add("chars", num(float64(p.st.chars)))
	add("width", num(float64(p.st.width)))
	add("height", num(float64(p.st.height)))
	add("responsive", b(p.st.responsive))
	add("fontSize", num(p.st.fontSize))
	if family == "" {
		add("fontFamily", &ordered{kind: 'z'})
	} else {
		add("fontFamily", str(family))
	}
	add("background", str(p.st.background))
	add("foreground", str(p.st.foreground))
	add("borderSize", num(float64(p.st.border.Size)))
	add("borderColor", str(p.st.border.Color))
	add("borderRadius", num(float64(p.st.border.Radius)))
	add("ascii", b(p.st.ascii))
	add("uppercase", b(p.st.uppercase))
	add("rtl", b(p.st.rtl))
	add("font_basename", str(p.st.font.Name()))
	fonts := &ordered{kind: 'a', arr: []*ordered{}}
	for _, f := range p.st.fonts {
		fonts.arr = append(fonts.arr, str(f.Name()))
	}
	add("fonts_basenames", fonts)
	return v
}

// apply runs one fixture operation and returns its direct result.
func (p *phpAvatar) apply(op *ordered) (any, bool) {
	switch op.member("op").string() {
	case "create":
		p.create(op.member("name").string())
	case "create_bytes_base64":
		raw, err := base64.StdEncoding.DecodeString(op.member("bytes").string())
		if err != nil {
			p.t.Fatalf("decode create_bytes_base64: %v", err)
		}
		p.create(string(raw))
	case "setBackground":
		p.st.background = op.member("color").string()
	case "setForeground":
		p.st.foreground = op.member("color").string()
	case "setDimension":
		width := op.member("width").integer()
		height := width
		if h := op.member("height"); h != nil && !h.isNull() {
			if h.number() != 0 {
				height = h.integer()
			}
		}
		p.st.width, p.st.height = width, height
	case "setResponsive":
		p.st.responsive = op.member("responsive").boolean()
	case "setFontSize":
		p.st.fontSize = op.member("size").number()
	case "setFontFamily":
		p.st.fontFamily = op.member("family").string()
	case "setBorder":
		p.st.border.Size = op.member("size").integer()
		p.st.border.Color = op.member("color").string()
		p.st.border.Radius = 0
		if r := op.member("radius"); r != nil && !r.isNull() {
			p.st.border.Radius = r.integer()
		}
	case "setBorderRadius":
		p.st.border.Radius = op.member("radius").integer()
	case "setShape":
		p.st.shape = Shape(op.member("shape").string())
	case "setChars":
		p.st.chars = op.member("chars").integer()
	case "setFont":
		p.setFont(op.member("path").string())
	case "setTheme":
		sel := op.member("theme")
		switch {
		case sel.kind == 's':
			if _, ok := lookupTheme(p.themes, sel.str); !ok {
				return nil, true // PHP returns before initTheme()
			}
			p.theme = []string{sel.str}
		case sel.kind == 'a' || sel.kind == 'o':
			p.theme = sel.strings()
		}
		p.initTheme()
	case "addTheme":
		p.addTheme(op.member("name").string(), op.member("theme"))
	case "applyTheme":
		full := p.base.overlay(p.settingsFromConfig(op.member("theme")))
		applySettings(&p.st, &full, 0)
	case "toSvg":
		return p.svg(), true
	default:
		p.t.Fatalf("unknown fixture op %q", op.member("op").string())
	}
	return nil, false
}

func runSelectionCase(t *testing.T, c *ordered) {
	p := newPHPAvatar(t, c.member("input").member("profile").profileConfig(c.member("input")))
	labeled := false
	for _, op := range c.member("input").member("ops").list() {
		switch op.member("op").string() {
		case "snapshot":
			label := op.member("label").string()
			labeled = true
			assertDeepEqual(t, c.member("expected").member("value").member(label), p.snapshot(), label)
		case "check_membership":
			expected := c.member("expected").member("value")
			if got := containsString(p.st.backgrounds, p.st.background); got != expected.member("background_in_palette").boolean() {
				t.Errorf("background_in_palette = %v, PHP %v", got, !got)
			}
			if got := containsString(p.st.foregrounds, p.st.foreground); got != expected.member("foreground_in_palette").boolean() {
				t.Errorf("foreground_in_palette = %v, PHP %v", got, !got)
			}
			if got := string(p.st.shape); got != expected.member("shape").string() {
				t.Errorf("shape = %q, PHP %q", got, expected.member("shape").string())
			}
			return
		default:
			p.apply(op)
		}
	}
	if !labeled {
		assertDeepEqual(t, c.member("expected").member("value"), p.snapshot(), "snapshot")
	}
}

// profileConfig returns the PHP config array for a fixture profile.
func (v *ordered) profileConfig(input *ordered) *ordered {
	switch v.string() {
	case "laravel_config":
		return laravelConfigFixture()
	case "custom":
		return input.member("config")
	default:
		return nil
	}
}

func containsString(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// laravelConfigFixture is config/config.php as the config.json fixture recorded it.
func laravelConfigFixture() *ordered {
	return laravelConfig
}

var laravelConfig = func() *ordered {
	raw, err := os.ReadFile(filepath.Join(conformanceDir, "config.json"))
	if err != nil {
		return &ordered{kind: 'z'}
	}
	doc, err := parseOrdered(raw)
	if err != nil {
		return &ordered{kind: 'z'}
	}
	for _, c := range doc.member("cases").list() {
		if c.member("id").string() == "config-base-defaults" {
			cfg := c.member("expected").member("value")
			// The PHP class cast every value; the fixture arrays are the config verbatim.
			return cfg
		}
	}
	return &ordered{kind: 'z'}
}()

func assertDeepEqual(t *testing.T, expected, got *ordered, what string) {
	t.Helper()
	if diff := orderedDiff("", expected, got); diff != "" {
		t.Errorf("%s differs from PHP:\n%s", what, diff)
	}
}

// orderedDiff describes the first differences between two ordered values.
func orderedDiff(path string, expected, got *ordered) string {
	if expected == nil || got == nil {
		if expected != got {
			return fmt.Sprintf("%s: PHP %s, Go %s", path, describe(expected), describe(got))
		}
		return ""
	}
	switch expected.kind {
	case 'o':
		if got.kind != 'o' {
			return fmt.Sprintf("%s: PHP object, Go %s", path, describe(got))
		}
		var diff string
		for _, key := range expected.keys {
			diff += orderedDiff(path+"."+key, expected.obj[key], got.obj[key])
			if len(diff) > 1500 {
				return diff
			}
		}
		for _, key := range got.keys {
			if _, ok := expected.obj[key]; !ok {
				diff += fmt.Sprintf("%s.%s: Go has it, PHP does not (%s)\n", path, key, describe(got.obj[key]))
			}
		}
		return diff
	case 'a':
		if got.kind != 'a' || len(got.arr) != len(expected.arr) {
			return fmt.Sprintf("%s: PHP %s, Go %s\n", path, describe(expected), describe(got))
		}
		var diff string
		for i := range expected.arr {
			diff += orderedDiff(fmt.Sprintf("%s[%d]", path, i), expected.arr[i], got.arr[i])
		}
		return diff
	case 'n':
		if got.kind != 'n' || got.num != expected.num {
			return fmt.Sprintf("%s: PHP %s, Go %s\n", path, describe(expected), describe(got))
		}
	case 's':
		if got.kind != 's' || got.str != expected.str {
			return fmt.Sprintf("%s: PHP %q, Go %q\n", path, expected.str, describe(got))
		}
	case 'b':
		if got.kind != 'b' || got.b != expected.b {
			return fmt.Sprintf("%s: PHP %s, Go %s\n", path, describe(expected), describe(got))
		}
	case 'z':
		if got.kind != 'z' {
			return fmt.Sprintf("%s: PHP null, Go %s\n", path, describe(got))
		}
	}
	return ""
}

func describe(v *ordered) string {
	if v == nil {
		return "<missing>"
	}
	switch v.kind {
	case 's':
		return fmt.Sprintf("%q", v.str)
	case 'n':
		return phpTestNumber(v.num)
	case 'b':
		return fmt.Sprintf("%v", v.b)
	case 'z':
		return "null"
	}
	out, _ := json.Marshal(v.toAny())
	return string(out)
}

func (v *ordered) toAny() any {
	switch v.kind {
	case 'o':
		out := map[string]any{}
		for _, k := range v.keys {
			out[k] = v.obj[k].toAny()
		}
		return out
	case 'a':
		var out []any
		for _, item := range v.arr {
			out = append(out, item.toAny())
		}
		return out
	case 's':
		return v.str
	case 'n':
		return v.num
	case 'b':
		return v.b
	}
	return nil
}

func phpTestNumber(f float64) string {
	return phpFloat(f)
}

func TestConformanceInitials(t *testing.T) {
	cases, pkg := loadFixture(t, "initials")
	if pkg != upstreamVersion {
		t.Fatalf("fixtures were generated with laravolt/avatar %s, this port follows %s", pkg, upstreamVersion)
	}
	for _, c := range cases {
		id := c.member("id").string()
		in := c.member("input")
		expected := c.member("expected")
		t.Run(id, func(t *testing.T) {
			switch in.member("op").string() {
			case "email_sweep":
				runInitialsSweep(t, expected, func(input string) string {
					return DefaultInitials().Initials(input, InitialsOptions{Length: 2})
				})
				return
			case "ascii_sweep":
				runInitialsSweep(t, expected, ToASCII)
				return
			}
			if in.member("op").string() == "custom_generator" {
				var captured InitialsOptions
				var capturedName string
				gen := InitialsFunc(func(name string, opts InitialsOptions) string {
					capturedName, captured = name, opts
					return "CUST"
				})
				a, err := New(Generator(gen),
					Chars(in.member("length").integer()),
					ASCII(in.member("ascii").boolean()),
					Uppercase(in.member("uppercase").boolean()),
					RTL(in.member("rtl").boolean()))
				if err != nil {
					t.Fatal(err)
				}
				a, err = a.Create(in.member("name").string())
				if err != nil {
					t.Fatal(err)
				}
				value := expected.member("value")
				want := InitialsOptions{
					Length:    in.member("length").integer(),
					Uppercase: in.member("uppercase").boolean(),
					ASCII:     in.member("ascii").boolean(),
					RTL:       in.member("rtl").boolean(),
				}
				if captured != want || capturedName != in.member("name").string() {
					t.Errorf("generator arguments = %+v %q, PHP %+v %q", captured, capturedName, want, in.member("name").string())
				}
				if got := a.Initials(); got != value.member("initials").string() {
					t.Errorf("Initials() = %q, PHP %q", got, value.member("initials").string())
				}
				if got := strings.Contains(a.SVG(), ">CUST</text>"); got != value.member("svg_contains_cust").boolean() {
					t.Errorf("SVG contains the custom initials = %v, PHP %v", got, !got)
				}
				return
			}
			got := DefaultInitials().Initials(in.member("name").string(), InitialsOptions{
				Length:    in.member("length").integer(),
				Uppercase: in.member("uppercase").boolean(),
				ASCII:     in.member("ascii").boolean(),
				RTL:       in.member("rtl").boolean(),
			})
			if expected.member("status").string() == "error" {
				t.Fatalf("PHP threw %s, Go returned %q", expected.member("class").string(), got)
			}
			if want := expected.member("value").string(); got != want {
				t.Errorf("initials = %q, PHP %q", got, want)
			}
		})
	}
}

// runInitialsSweep compares PHP's output for a list of inputs, keyed by the
// input, and reports at most ten differences.
func runInitialsSweep(t *testing.T, expected *ordered, got func(string) string) {
	t.Helper()
	entries := expected.member("value").list()
	failures := 0
	for _, entry := range entries {
		input, want := entry.member("key").string(), entry.member("value").string()
		if have := got(input); have != want {
			if failures < 10 {
				t.Errorf("%q: got %q, PHP %q", input, have, want)
			}
			failures++
		}
	}
	if failures > 0 {
		t.Errorf("%d of %d inputs differ", failures, len(entries))
	}
}

func TestConformanceSelection(t *testing.T) {
	cases, _ := loadFixture(t, "selection")
	for _, c := range cases {
		t.Run(c.member("id").string(), func(t *testing.T) { runSelectionCase(t, c) })
	}
}

func TestConformanceSVG(t *testing.T) {
	cases, _ := loadFixture(t, "svg")
	for _, c := range cases {
		id := c.member("id").string()
		t.Run(id, func(t *testing.T) {
			in := c.member("input")
			expected := c.member("expected")
			p := newPHPAvatar(t, in.member("profile").profileConfig(in))
			for _, op := range in.member("ops").list() {
				switch op.member("op").string() {
				case "svg_float_sweep":
					values := op.member("values").list()
					runFloatSweep(t, p, values, expected.member("value"))
					return
				case "svg_malformed_utf8_sweep":
					runMalformedSweep(t, op.member("hex_inputs").strings(), expected.member("value"))
					return
				default:
					p.apply(op)
				}
			}
			got := p.svg()
			assertPHPOutput(t, expected, []byte(got))
		})
	}
}

func runFloatSweep(t *testing.T, p *phpAvatar, values []*ordered, expected *ordered) {
	t.Helper()
	// The results are a list of {font_size, svg}; the last font size is IEEE -0.0,
	// which JSON writes as the string "-0.0".
	for i, entry := range expected.list() {
		value := math.Copysign(0, -1)
		if i < len(values) {
			value = values[i].number()
		}
		p.st.fontSize = value
		want := entry.member("svg").string()
		if got := p.svg(); got != want {
			t.Errorf("font size %v: SVG = %s, PHP %s", value, got, want)
		}
	}
}

func runMalformedSweep(t *testing.T, hexInputs []string, expected *ordered) {
	t.Helper()
	for _, hex := range hexInputs {
		raw, err := hexDecode(hex)
		if err != nil {
			t.Fatalf("decode %s: %v", hex, err)
		}
		p := newPHPAvatar(t, nil)
		p.builder = InitialsFunc(func(string, InitialsOptions) string { return string(raw) })
		p.create("x")
		p.st.background, p.st.foreground = "#111111", "#ffffff"
		got := p.svg()
		want := expected.obj[hex]
		if got != want.member("svg").string() {
			t.Errorf("%s: SVG = %q, PHP %q", hex, got, want.member("svg").string())
		}
		if n := strings.Count(got, "\uFFFD"); n != int(want.member("fffd_count").number()) {
			t.Errorf("%s: U+FFFD count = %d, PHP %d", hex, n, int(want.member("fffd_count").number()))
		}
	}
}

// assertPHPOutput compares Go output with a tagged PHP value, which is base64
// when it is not valid UTF-8.
func assertPHPOutput(t *testing.T, expected *ordered, got []byte) {
	t.Helper()
	if expected.member("status").string() == "error" {
		t.Fatalf("PHP threw %s: %s, Go produced %q", expected.member("class").string(), expected.member("message").string(), got)
	}
	value := expected.member("value")
	var want []byte
	if value.member("encoding").string() == "base64" {
		var err error
		want, err = base64.StdEncoding.DecodeString(value.member("bytes").string())
		if err != nil {
			t.Fatalf("decode expected bytes: %v", err)
		}
	} else {
		want = []byte(value.string())
	}
	if !bytes.Equal(got, want) {
		t.Errorf("output differs from PHP\nGo:  %s\nPHP: %s", got, want)
	}
}

func hexDecode(s string) ([]byte, error) {
	if len(s)%2 != 0 {
		return nil, fmt.Errorf("odd hex length")
	}
	out := make([]byte, len(s)/2)
	for i := range out {
		_, err := fmt.Sscanf(s[i*2:], "%2x", &out[i])
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func TestConformanceGravatar(t *testing.T) {
	cases, _ := loadFixture(t, "gravatar")
	for _, c := range cases {
		id := c.member("id").string()
		t.Run(id, func(t *testing.T) {
			in := c.member("input")
			want := c.member("expected").member("value").string()
			a, err := New()
			if err != nil {
				t.Fatal(err)
			}
			a, err = a.Create(in.member("name").string())
			if err != nil {
				t.Fatal(err)
			}
			// The fixture set the width through reflection; the option API bounds it.
			a.state.width = in.member("width").integer()
			var params map[string]string
			if p := in.member("params"); p != nil && !p.isNull() {
				params = map[string]string{}
				for _, k := range p.keys {
					params[k] = p.obj[k].string()
				}
			}
			got := a.Gravatar(params)
			if id == "gravatar-param-reserved-url-raw" {
				// Documented difference: query values are percent-encoded.
				const encoded = "https://www.gravatar.com/avatar/db6f5ab11fb203026beb0e298930cc5a07080022e7cbb4c597b97321585df61b?d=https%3A%2F%2Fexample.com%2Ffallback.png%3Fa%3D1%26b%3D2&s=100"
				if got != encoded {
					t.Errorf("Gravatar() = %q, want %q", got, encoded)
				}
				return
			}
			if got != want {
				t.Errorf("Gravatar() = %q, PHP %q", got, want)
			}
		})
	}
}

// rasterMeta is what the PHP generator measured on its own output. The ink
// fields are filled by [rasterMeta.measureGlyph].
type rasterMeta struct {
	mime          string
	width, height int
	samples       map[string][4]int
	hasInk        bool
	ink           int
	bounds        *[4]int
}

// inspectRaster decodes an image and takes the PHP generator's samples.
func inspectRaster(t *testing.T, data []byte, borderSize int) rasterMeta {
	t.Helper()
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode image: %v", err)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	meta := rasterMeta{mime: "image/" + format, width: w, height: h, samples: map[string][4]int{}}
	pixel := func(x, y int) [4]int {
		r, g, bb, a := img.At(x, y).RGBA()
		return [4]int{int(r >> 8), int(g >> 8), int(bb >> 8), int(a >> 8)}
	}
	clampY := func(y int) int { return min(max(y, 0), h-1) }
	cx, cy := w/2, h/2
	meta.samples["corner"] = pixel(0, 0)
	meta.samples["corner_opposite"] = pixel(w-1, h-1)
	meta.samples["center"] = pixel(cx, cy)
	if borderSize > 0 {
		meta.samples["border"] = pixel(cx, clampY(borderSize/2))
	}
	meta.samples["fill"] = pixel(cx, clampY(borderSize+2))
	meta.samples["fill_left"] = pixel(w/4, clampY(borderSize+2))
	return meta
}

// measureGlyph sets the ink count and the glyph box: the opaque pixels of data,
// inside the generator's middle band, that differ from ref, the same avatar
// without initials. PHP's generator counts pixels far from the fill and border
// colours, which GD's hard edges keep exact; this renderer's anti-aliased edges
// need the direct comparison.
func (m *rasterMeta) measureGlyph(t *testing.T, data []byte, ref image.Image) {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode image: %v", err)
	}
	w, h := m.width, m.height
	if ref.Bounds().Dx() != w || ref.Bounds().Dy() != h {
		t.Fatalf("reference is %dx%d, the image %dx%d", ref.Bounds().Dx(), ref.Bounds().Dy(), w, h)
	}
	channel := func(c color.Color) [4]int {
		v := color.NRGBAModel.Convert(c).(color.NRGBA)
		return [4]int{int(v.R), int(v.G), int(v.B), int(v.A)}
	}
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := int(math.Floor(float64(h) * 0.12)); y < int(math.Ceil(float64(h)*0.88)); y++ {
		for x := int(math.Floor(float64(w) * 0.12)); x < int(math.Ceil(float64(w)*0.88)); x++ {
			p, q := channel(img.At(x, y)), channel(ref.At(x, y))
			if p[3] < 128 {
				continue
			}
			delta := 0
			for i := range 4 {
				delta = max(delta, p[i]-q[i], q[i]-p[i])
			}
			if delta <= 24 {
				continue
			}
			m.ink++
			minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
		}
	}
	m.hasInk = m.ink > 0
	if m.hasInk {
		m.bounds = &[4]int{minX, minY, maxX, maxY}
	}
}

// rasterOutput encodes an avatar and measures the file like the PHP generator.
// The glyph is measured against the same avatar without initials, encoded the
// same way, so lossy formats compare like with like.
func rasterOutput(t *testing.T, a Avatar, format Format, opts ...EncodeOption) rasterMeta {
	t.Helper()
	data, err := a.Encode(format, opts...)
	if err != nil {
		t.Fatal(err)
	}
	blank := a
	blank.state.initials = ""
	blankData, err := blank.Encode(format, opts...)
	if err != nil {
		t.Fatal(err)
	}
	ref, _, err := image.Decode(bytes.NewReader(blankData))
	if err != nil {
		t.Fatalf("decode the avatar without initials: %v", err)
	}
	meta := inspectRaster(t, data, a.Border().Size)
	meta.measureGlyph(t, data, ref)
	return meta
}

func TestConformanceRasterRender(t *testing.T) {
	cases, _ := loadFixture(t, "raster")
	for _, c := range cases {
		in := c.member("input")
		if in.member("op").string() != "render" {
			continue
		}
		id := c.member("id").string()
		t.Run(id, func(t *testing.T) {
			expected := c.member("expected")
			shape := in.member("shape").string()
			a, err := New(
				Dimension(in.member("width").integer(), in.member("height").integer()),
				FontSize(in.member("fontSize").number()),
				WithShape(Shape(shape)),
				Backgrounds(in.member("background").string()),
				Foregrounds(in.member("foreground").string()),
				Border(in.member("border").member("size").integer(), in.member("border").member("color").string(), 0),
				Fonts(DefaultFont()), Font(DefaultFont()),
			)
			if err != nil {
				// PHP throws for an unknown shape at render time, and accepts
				// "Circle" because its method lookup ignores case; Go rejects both
				// when the shape is set.
				if (expected.member("status").string() == "error" || id == "raster-cased-shape-circle") && errors.Is(err, ErrInvalidShape) {
					return
				}
				t.Fatal(err)
			}
			a, err = a.Create(in.member("name").string())
			if err != nil {
				t.Fatal(err)
			}
			got := rasterOutput(t, a, PNGFormat)
			assertRasterMeta(t, expected.member("value"), got, 4)
			assertGlyphBox(t, id, expected.member("value"), got)
		})
	}
}

// assertRasterMeta checks a file against the PHP generator's measurements:
// the format and dimensions exactly, the sampled colors within tolerance.
func assertRasterMeta(t *testing.T, expected *ordered, got rasterMeta, tolerance int) {
	t.Helper()
	if expected.member("status").string() == "error" {
		t.Fatalf("PHP threw, Go rendered")
	}
	if got.mime != expected.member("mime").string() {
		t.Errorf("mime = %s, PHP %s", got.mime, expected.member("mime").string())
	}
	if got.width != int(expected.member("width").number()) || got.height != int(expected.member("height").number()) {
		t.Errorf("size = %dx%d, PHP %dx%d", got.width, got.height, int(expected.member("width").number()), int(expected.member("height").number()))
	}

	samples := expected.member("samples")
	for _, key := range samples.keys {
		want := samples.obj[key].list()
		have := got.samples[key]
		php := [4]int{int(want[0].number()), int(want[1].number()), int(want[2].number()), int(want[3].number())}
		// GD has hard edges and keeps white under transparent pixels, so alpha must
		// agree and colors count only where PHP is opaque. A sample on one of this
		// renderer's anti-aliased edges is partly transparent where GD's edge is
		// solid; it is compared over white.
		if php[3] == 255 && have[3] > 0 && have[3] < 255 {
			for i := range 3 {
				over := have[i] + 255 - have[3]
				if d := max(over-php[i], php[i]-over); d > tolerance {
					t.Errorf("%s over white = %d,%d,%d, PHP %v (tolerance %d)", key, have[0]+255-have[3], have[1]+255-have[3], have[2]+255-have[3], php, tolerance)
					break
				}
			}
			continue
		}
		if d := max(have[3]-php[3], php[3]-have[3]); d > tolerance {
			t.Errorf("%s alpha = %d, PHP %d", key, have[3], php[3])
		} else if php[3] == 255 {
			for i := range 3 {
				if d := max(have[i]-php[i], php[i]-have[i]); d > tolerance {
					t.Errorf("%s = %v, PHP %v (tolerance %d)", key, have, php, tolerance)
					break
				}
			}
		}
	}
}

// assertGlyphBox checks that Go drew initials where PHP did: its box lies
// within 15% of the image's width and height of PHP's.
func assertGlyphBox(t *testing.T, id string, expected *ordered, got rasterMeta) {
	t.Helper()
	wantInk := expected.member("has_glyph_ink").boolean()
	bounds := expected.member("glyph_bounds")
	if id == "raster-zero-initials-php-empty-quirk" {
		// Documented difference: PHP skips the initials "0" because empty("0") is true.
		if !got.hasInk {
			t.Errorf(`Go did not draw the initials "0"; PHP's empty("0") quirk is not reproduced`)
		}
		return
	}
	if got.hasInk != wantInk {
		t.Errorf("has_glyph_ink = %v, PHP %v", got.hasInk, wantInk)
	}
	if wantInk && got.bounds != nil {
		limitX := int(math.Floor(float64(got.width) * 0.15))
		limitY := int(math.Floor(float64(got.height) * 0.15))
		for i, name := range []string{"min_x", "min_y", "max_x", "max_y"} {
			want := int(bounds.member(name).number())
			limit := limitX
			if i%2 == 1 {
				limit = limitY
			}
			if d := max(got.bounds[i]-want, want-got.bounds[i]); d > limit {
				t.Errorf("glyph %s = %d, PHP %d (tolerance %d)", name, got.bounds[i], want, limit)
			}
		}
	}
}

func decodePNG(t *testing.T, data []byte) *image.NRGBA {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode PNG: %v", err)
	}
	if nrgba, ok := img.(*image.NRGBA); ok {
		return nrgba
	}
	out := image.NewNRGBA(img.Bounds())
	for y := out.Bounds().Min.Y; y < out.Bounds().Max.Y; y++ {
		for x := out.Bounds().Min.X; x < out.Bounds().Max.X; x++ {
			out.Set(x, y, img.At(x, y))
		}
	}
	return out
}
