package avatar

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"io"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"
)

// The fuzz targets cover every parser of untrusted input: names and email
// addresses, colors, fonts, file names, Gravatar parameters and dimensions.
// `go test` runs their seeds; run one longer with, for example,
// `go test -run='^$' -fuzz=FuzzSVG -fuzztime=60s`.

// textNode returns what lies between the SVG's text element and its end tag.
func textNode(svg string) string {
	end := strings.Index(svg, "</text>")
	if end < 0 {
		return ""
	}
	return svg[strings.LastIndex(svg[:end], ">")+1 : end]
}

// FuzzSVG checks that a name reaches the document only as escaped text, so it
// can add no element and no attribute whatever its bytes are.
func FuzzSVG(f *testing.F) {
	for _, seed := range []string{
		"Jane Doe", `<script>alert(1)</script>`, `a" onmouseover="alert(1)`, `x</text><text y="0">pwn`,
		"&amp;&#60;&#x3C;", "it's <b>bold</b>", "Ünïcödé Ŋäme", "零一二三", "a\x00b\x1bc",
		"\xff\xfe\xc0\x80\xed\xa0\x80\xf4\x90\x80\x80", "a@b.co", "\"a@b\"@c.d", "John  Doe", "0", "",
		strings.Repeat("A", 300), "\uFFFD\uFFFE",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		base, err := New(ConfigDefaults())
		if err != nil {
			t.Fatal(err)
		}
		a, err := base.Create(name)
		if err != nil {
			if !errors.Is(err, ErrLimitExceeded) {
				t.Fatalf("Create(%q): %v", name, err)
			}
			return
		}
		for _, shape := range []Shape{Circle, Square} {
			one, err := a.With(WithShape(shape))
			if err != nil {
				t.Fatal(err)
			}
			blank, err := base.With(WithShape(shape))
			if err != nil {
				t.Fatal(err)
			}
			svg, plain := one.SVG(), blank.SVG()
			if text := textNode(svg); strings.ContainsAny(text, "<>\"'") {
				t.Fatalf("shape %s, name %q: unescaped markup in the text %q", shape, name, text)
			}
			if strings.Count(svg, "<") != strings.Count(plain, "<") || strings.Count(svg, `"`) != strings.Count(plain, `"`) {
				t.Fatalf("shape %s, name %q: the name changed the markup\n%s", shape, name, svg)
			}
		}
	})
}

// latinTableOnly reports whether every character is ASCII or lies in the
// range the English transliteration table maps completely: U+0080 to U+017F.
func latinTableOnly(s string) bool {
	for _, r := range s {
		if r >= utf8.RuneSelf && r > 0x17f {
			return false
		}
	}
	return true
}

// FuzzInitials checks the initials generator and the transliteration: no input
// breaks them, a valid UTF-8 name gives valid UTF-8 initials of at most the
// requested length, and the characters the English table covers all become
// ASCII.
func FuzzInitials(f *testing.F) {
	for _, seed := range []string{
		"John Doe", "jane.doe@example.com", "\"a@b\"@c.d", "Ünïcödé", "Ærø", "£5", "零一二三", "a\x00b",
		"\xff\xfe", "  ", "0", "a b", "Juan Carlos", "İstanbul ıi",
	} {
		f.Add([]byte(seed), int32(2), uint8(0))
	}
	f.Fuzz(func(t *testing.T, data []byte, length int32, flags uint8) {
		name := string(data)
		opts := InitialsOptions{Length: int(length), Uppercase: flags&1 != 0, ASCII: flags&2 != 0, RTL: flags&4 != 0}
		got := DefaultInitials().Initials(name, opts)
		if length > 0 && utf8.ValidString(name) && (!utf8.ValidString(got) || utf8.RuneCountInString(got) > int(length)) {
			t.Fatalf("Initials(%q, %+v) = %q", name, opts, got)
		}
		ascii := ToASCII(name)
		if !utf8.ValidString(ascii) {
			t.Fatalf("ToASCII(%q) is not UTF-8: %q", name, ascii)
		}
		if latinTableOnly(name) {
			for i := 0; i < len(ascii); i++ {
				if ascii[i] >= utf8.RuneSelf {
					t.Fatalf("ToASCII(%q) = %q, which is not ASCII", name, ascii)
				}
			}
		}
	})
}

// FuzzParseColor checks the color parser: it fails with [ErrInvalidColor] or
// yields a color the renderer draws with.
func FuzzParseColor(f *testing.F) {
	for _, seed := range []string{
		"#f44336", "#FFF", "rgb(1, 2, 3)", "rgba(1,2,3,.5)", "hsl(120, 50%, 50%)", "red", "transparent",
		"", "#", "rgb(", "url(javascript:alert(1))", "#gggggg",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		if _, err := parseColor(raw); err != nil {
			if !errors.Is(err, ErrInvalidColor) {
				t.Fatalf("parseColor(%q): %v", raw, err)
			}
			return
		}
		if len(raw) > MaxColorBytes {
			return // longer than any option accepts: the options bound a color before it is parsed
		}
		a, err := New(Dimension(8, 8), FontSize(4), Backgrounds(raw), Foregrounds(raw))
		if err != nil {
			t.Fatalf("color %q parses but is refused: %v", raw, err)
		}
		if _, err := a.Image(); err != nil {
			t.Fatalf("color %q parses but does not render: %v", raw, err)
		}
	})
}

// svgElements are the elements the SVG template writes, each with the
// attributes it may carry. An accepted SVG holds exactly these.
var svgElements = map[string]map[string]bool{
	"svg":    {"xmlns": true, "width": true, "height": true, "viewBox": true},
	"rect":   {"x": true, "y": true, "width": true, "height": true, "stroke": true, "stroke-width": true, "rx": true, "fill": true},
	"circle": {"cx": true, "cy": true, "r": true, "stroke": true, "stroke-width": true, "fill": true},
	"text":   {"font-size": true, "font-family": true, "fill": true, "x": true, "y": true, "dy": true, "style": true, "alignment-baseline": true, "text-anchor": true, "dominant-baseline": true},
}

// walkSVG reads an SVG's whole token stream and checks that it has the
// template's shape and nothing else: an svg root, one shape element, one text
// element that holds the only character data, and on each element only the
// attributes the template writes.
func walkSVG(svg string) error {
	dec := xml.NewDecoder(strings.NewReader(svg))
	depth, shapes, texts := 0, 0, 0
	inText := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		switch token := tok.(type) {
		case xml.StartElement:
			depth++
			allowed, ok := svgElements[token.Name.Local]
			if !ok || depth > 2 || token.Name.Space != "" && token.Name.Space != "http://www.w3.org/2000/svg" {
				return fmt.Errorf("element %s is not one the template writes there", token.Name.Local)
			}
			for _, attr := range token.Attr {
				if declares := attr.Name.Space == "xmlns" && attr.Name.Local == ""; !declares && (!allowed[attr.Name.Local] || attr.Name.Space != "") {
					return fmt.Errorf("attribute %s on %s is not one the template writes", attr.Name.Local, token.Name.Local)
				}
			}
			switch token.Name.Local {
			case "rect", "circle":
				shapes++
			case "text":
				texts++
				inText = true
			}
		case xml.EndElement:
			depth--
			if token.Name.Local == "text" {
				inText = false
			}
		case xml.CharData:
			if !inText {
				return errors.New("character data outside the text element")
			}
		}
	}
	if depth != 0 {
		return errors.New("an element is not closed")
	}
	if shapes != 1 || texts != 1 {
		return fmt.Errorf("%d shape elements and %d text elements, want one of each", shapes, texts)
	}
	return nil
}

// FuzzSafeSVG checks the safety check itself: an SVG it accepts is well-formed
// XML with the template's exact shape, and one it refuses is reported as
// [ErrUnsafeSVG]. The styles are fixed on the avatar after its creation, the
// way an application fixes them, and the test checks they reached it.
func FuzzSafeSVG(f *testing.F) {
	for _, seed := range [][5]string{
		{"Jane Doe", "#2196F3", "#fff", "foreground", ""},
		{"a\x00b", "#2196F3", "#fff", "background", ""},
		{"x", "url(javascript:alert(1))", "#fff", "background", ""},
		{"x", "#2196F3", "#fff", "background", "Arial, sans-serif"},
		{"x", "#2196F3", "#fff", "background", "x\" onload=\"alert(1)"},
		{"\uFFFD\uFFFE", "#2196F3", "#fff", "background", ""},
		{"\xff", "#2196F3", "#fff", "background", ""},
		{"x", "rebeccapurple", "rgb(1, 2, 3)", "#123456", "'Times New Roman', serif"},
		{"x", "<rect onload=alert(1)>", "#fff", "expression(alert(1))", ""},
	} {
		f.Add(seed[0], seed[1], seed[2], seed[3], seed[4])
	}
	f.Fuzz(func(t *testing.T, name, background, foreground, border, family string) {
		base, err := New(ConfigDefaults())
		if err != nil {
			t.Fatal(err)
		}
		a, err := base.Create(name)
		if err != nil {
			if !errors.Is(err, ErrLimitExceeded) {
				t.Fatalf("Create(%q): %v", name, err)
			}
			return
		}
		a, err = a.With(Background(background), Foreground(foreground), BorderColor(border), FontFamily(family))
		if err != nil {
			if !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("With: %v", err)
			}
			return
		}
		if a.Background() != background || a.Foreground() != foreground || a.FontFamily() != family || a.Border().Color != border {
			t.Fatalf("the styles did not reach the avatar: %q %q %q %q", a.Background(), a.Foreground(), a.FontFamily(), a.Border().Color)
		}
		svg, err := a.SafeSVG()
		if err != nil {
			if !errors.Is(err, ErrUnsafeSVG) {
				t.Fatalf("SafeSVG: %v", err)
			}
			return
		}
		if err := walkSVG(svg); err != nil {
			t.Fatalf("an accepted SVG does not have the template's shape: %v\n%s", err, svg)
		}
	})
}

// FuzzIsEmail checks the email address check the initials generator relies on:
// it never panics, its work stays within the budget, and what it accepts is
// ASCII with an "@" after a local part.
func FuzzIsEmail(f *testing.F) {
	for _, seed := range []string{
		"jane.doe@example.com", "a@b", "\"a@b\"@c.d", "DANI@example.com", "a..b@example.com", "", "@",
		"a@-b.com", "a b@example.com", "\xff@b.c", "x@1y.2a", strings.Repeat("a", 400) + "@b.c",
		strings.Repeat("a-", 100) + "a@b.c", "a@[IPv6:" + strings.Repeat("a:", 40) + "::",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		steps, ok := matchEmail(s)
		if steps > emailStepLimit {
			t.Fatalf("isEmail(%q) took %d steps, over the budget of %d", s, steps, emailStepLimit)
		}
		if !ok {
			return
		}
		if strings.IndexByte(s, '@') < 1 {
			t.Fatalf("isEmail(%q) with no local part", s)
		}
		for i := 0; i < len(s); i++ {
			if s[i] >= utf8.RuneSelf {
				t.Fatalf("isEmail(%q) accepts a byte above ASCII", s)
			}
		}
	})
}

// FuzzParseFont checks the font parser: arbitrary bytes either fail with
// [ErrInvalidFont] or give a typeface that renders.
func FuzzParseFont(f *testing.F) {
	f.Add([]byte("not a font"))
	f.Add([]byte{0, 1, 0, 0})
	f.Add([]byte("OTTO"))
	f.Add(openSansBoldTTF[:1024])
	f.Add(openSansBoldTTF)
	f.Fuzz(func(t *testing.T, data []byte) {
		tf, err := ParseFont(data)
		if err != nil {
			if !errors.Is(err, ErrInvalidFont) && !errors.Is(err, ErrLimitExceeded) {
				t.Fatalf("ParseFont: %v", err)
			}
			return
		}
		a, err := New(Dimension(32, 32), FontSize(14), Fonts(tf), Font(tf))
		if err != nil {
			t.Fatalf("a parsed font is refused: %v", err)
		}
		if a, err = a.Create("JD"); err != nil {
			t.Fatal(err)
		}
		png, err := a.PNG()
		if err != nil {
			t.Fatalf("a parsed font does not render: %v", err)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(png))
		if err != nil || cfg.Width != 32 {
			t.Fatalf("a parsed font rendered %dx%d: %v", cfg.Width, cfg.Height, err)
		}
	})
}

// FuzzSanitizeFilename checks that a name never leaves the export directory and
// never produces an empty file name.
func FuzzSanitizeFilename(f *testing.F) {
	for _, seed := range []string{
		"file.png", "../../etc/passwd", "..", ".", "", "a/b\\c:d*e?f\"g<h>i|j", "___", "a\x00b", "\xff",
		strings.Repeat("é", 80), "CON", " spaced ",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		got := SanitizeFilename(name)
		if got == "" || len(got) > 100 || strings.ContainsAny(got, "/\\:\x00") || strings.Contains(got, "..") ||
			!utf8.ValidString(got) || strings.HasPrefix(got, ".") || strings.Trim(got, "_. ") != got {
			t.Fatalf("SanitizeFilename(%q) = %q", name, got)
		}
	})
}

// FuzzGravatar exercises key selection, sorting and escaping across maps.
func FuzzGravatar(f *testing.F) {
	var many strings.Builder
	for i := range MaxGravatarInputKeys + 1 {
		fmt.Fprintf(&many, "%03d=v\n", i)
	}
	for _, seed := range [][2]string{
		{"jane@example.com", "d=404\nr=g"}, {"a b", "s=99999"}, {"", ""},
		{"x", "d=https://a.example/x?a=1&b=2"}, {"\xff", "\x00"},
		{"x", "10=a\n1a=b\n9=c\n+5=d\n05=e\n1.0=f\n1.00=g"},
		{"x", "1e309=a\n-1e309=b\n9223372036854775808=c\n 9223372036854775807=d"},
		{"x", strings.Repeat("x", MaxGravatarQueryBytes)}, {"x", strings.Repeat("x", MaxGravatarQueryBytes-2) + "=v"},
		{"x", many.String()},
	} {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, name, input string) {
		params := make(map[string]string)
		count := 0
		for entry := range strings.SplitSeq(input, "\n") {
			key, value, _ := strings.Cut(entry, "=")
			params[key] = value
			count++
			if count > MaxGravatarInputKeys {
				break
			}
		}
		a, err := (Avatar{}).Create(name)
		if err != nil {
			if !errors.Is(err, ErrLimitExceeded) {
				t.Fatalf("Create(%q): %v", name, err)
			}
			return
		}
		for _, build := range []func(map[string]string) string{a.Gravatar, a.GravatarWithoutSize} {
			link := build(params)
			if second := build(params); link != second {
				t.Fatalf("map iteration changed the URL: %q, %q", link, second)
			}
			parsed, err := url.Parse(link)
			if err != nil || parsed.Scheme != "https" || parsed.Host != "www.gravatar.com" ||
				parsed.Fragment != "" || !strings.HasPrefix(parsed.Path, "/avatar/") ||
				len(parsed.Path) != len("/avatar/")+64 || len(parsed.RawQuery) > MaxGravatarQueryBytes {
				t.Fatalf("URL outside the expected shape: %q, %v", link, err)
			}
			if parsed.RawQuery == "" {
				continue
			}
			seen := map[string]bool{}
			for pair := range strings.SplitSeq(parsed.RawQuery, "&") {
				keyRaw, valueRaw, ok := strings.Cut(pair, "=")
				key, keyErr := url.PathUnescape(keyRaw)
				value, valErr := url.PathUnescape(valueRaw)
				if !ok || keyErr != nil || valErr != nil || seen[key] || len(seen) == MaxGravatarParams {
					t.Fatalf("invalid or duplicate parameter in %q", link)
				}
				seen[key] = true
				want, supplied := params[key]
				if len(params) > MaxGravatarInputKeys {
					supplied = false
				}
				if supplied && value != want || !supplied && (key != "s" || value != fmt.Sprint(a.Width())) {
					t.Fatalf("unexpected parameter %q=%q in %q", key, value, link)
				}
			}
		}
	})
}

// FuzzRaster checks the renderer and the PNG encoder for every size and name.
func FuzzRaster(f *testing.F) {
	f.Add("Jane Doe", uint16(64), uint16(28))
	f.Add("", uint16(1), uint16(1))
	f.Add("零一二三", uint16(300), uint16(0))
	f.Add("a\x00b", uint16(7), uint16(65535))
	f.Fuzz(func(t *testing.T, name string, width, fontSize uint16) {
		if width == 0 {
			width = 1
		}
		a, err := New(Dimension(int(width), int(width)), FontSize(float64(fontSize)))
		if err != nil {
			if !errors.Is(err, ErrInvalidOption) && !errors.Is(err, ErrInvalidDimension) {
				t.Fatalf("%dx%d font %d: %v", width, width, fontSize, err)
			}
			return
		}
		if a, err = a.Create(name); err != nil {
			if !errors.Is(err, ErrLimitExceeded) {
				t.Fatalf("Create(%q): %v", name, err)
			}
			return
		}
		png, err := a.PNG()
		if err != nil {
			t.Fatalf("%dpx: %v", width, err)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(png))
		if err != nil || format != "png" || cfg.Width != int(width) {
			t.Fatalf("a %dpx avatar encoded as %s %dx%d: %v", width, format, cfg.Width, cfg.Height, err)
		}
	})
}
