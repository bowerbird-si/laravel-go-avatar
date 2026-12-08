package avatar

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SVG renders the avatar as an SVG document, matching PHP's Avatar::toSvg() byte for byte.
//
// For inline HTML embedding (such as html/template template.HTML), HTTP responses, or
// published storage objects, call [Avatar.SafeSVG] or [Avatar.ValidateSafeSVG] first.
func (a Avatar) SVG() string {
	resolved := a.resolved()
	initials := resolved.initials

	x := float64(resolved.border.Size) / 2.0
	rectSize := resolved.width - resolved.border.Size
	radius := float64(resolved.width-resolved.border.Size) / 2.0
	center := float64(resolved.width) / 2.0

	var b strings.Builder
	b.Grow(320)
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg"`)
	if !resolved.responsive {
		b.WriteString(` width="`)
		b.WriteString(strconv.Itoa(resolved.width))
		b.WriteString(`" height="`)
		b.WriteString(strconv.Itoa(resolved.height))
		b.WriteByte('"')
	}
	b.WriteString(` viewBox="0 0 `)
	b.WriteString(strconv.Itoa(resolved.width))
	b.WriteByte(' ')
	b.WriteString(strconv.Itoa(resolved.height))
	b.WriteString(`">`)

	switch resolved.shape {
	case Square:
		xs := phpFloat(x)
		ws := strconv.Itoa(rectSize)
		b.WriteString(`<rect x="`)
		b.WriteString(xs)
		b.WriteString(`" y="`)
		b.WriteString(xs)
		b.WriteString(`" width="`)
		b.WriteString(ws)
		b.WriteString(`" height="`)
		b.WriteString(ws)
		b.WriteString(`" stroke="`)
		b.WriteString(escapeXMLPHP(resolved.resolvedBorderColor()))
		b.WriteString(`" stroke-width="`)
		b.WriteString(strconv.Itoa(resolved.border.Size))
		b.WriteString(`" rx="`)
		b.WriteString(strconv.Itoa(resolved.border.Radius))
		b.WriteString(`" fill="`)
		b.WriteString(escapeXMLPHP(resolved.background))
		b.WriteString(`" />`)
	case Circle:
		cs := phpFloat(center)
		b.WriteString(`<circle cx="`)
		b.WriteString(cs)
		b.WriteString(`" cy="`)
		b.WriteString(cs)
		b.WriteString(`" r="`)
		b.WriteString(phpFloat(radius))
		b.WriteString(`" stroke="`)
		b.WriteString(escapeXMLPHP(resolved.resolvedBorderColor()))
		b.WriteString(`" stroke-width="`)
		b.WriteString(strconv.Itoa(resolved.border.Size))
		b.WriteString(`" fill="`)
		b.WriteString(escapeXMLPHP(resolved.background))
		b.WriteString(`" />`)
	}

	b.WriteString(`<text font-size="`)
	b.WriteString(phpFloat(resolved.fontSize))
	// Match PHP truthiness: "" and "0" omit font-family.
	if resolved.fontFamily != "" && resolved.fontFamily != "0" {
		b.WriteString(`" font-family="`)
		b.WriteString(escapeXMLPHP(resolved.fontFamily))
	}
	b.WriteString(`" fill="`)
	b.WriteString(escapeXMLPHP(resolved.foreground))
	b.WriteString(`" x="50%" y="50%" dy=".1em" style="line-height:1" alignment-baseline="middle" text-anchor="middle" dominant-baseline="central">`)
	b.WriteString(escapeXMLPHP(initials))
	b.WriteString(`</text></svg>`)

	return b.String()
}

// ValidateSafeSVG verifies that all SVG attributes and text are safe for inline HTML
// embedding, HTTP image/svg+xml responses, or published storage. It enforces a strict
// CSS/SVG paint allowlist (rejecting url(...), quotes, semicolons, angle brackets, and
// control bytes), a safe font-family allowlist, and rejects the characters XML forbids,
// so an SVG that passes is well-formed XML.
func (a Avatar) ValidateSafeSVG() error {
	resolved := a.resolved()
	if hasForbiddenXMLControl(resolved.initials) || hasXMLIllegalRune(resolved.initials) {
		return fmt.Errorf("%w: initials contain a character XML forbids", ErrUnsafeSVG)
	}
	// The refused value is not repeated: a color or a font family can come from
	// a request.
	if !isSafeSVGPaint(resolved.background) {
		return fmt.Errorf("%w: the background is not a color the SVG allowlist accepts", ErrUnsafeSVG)
	}
	if !isSafeSVGPaint(resolved.foreground) {
		return fmt.Errorf("%w: the foreground is not a color the SVG allowlist accepts", ErrUnsafeSVG)
	}
	if bc := resolved.resolvedBorderColor(); !isSafeSVGPaint(bc) {
		return fmt.Errorf("%w: the border color is not a color the SVG allowlist accepts", ErrUnsafeSVG)
	}
	if resolved.fontFamily != "" && resolved.fontFamily != "0" {
		if !isSafeFontFamily(resolved.fontFamily) {
			return fmt.Errorf("%w: the font family is not on the SVG allowlist", ErrUnsafeSVG)
		}
	}
	return nil
}

// SafeSVG validates all SVG attributes and text with [Avatar.ValidateSafeSVG] before
// returning [Avatar.SVG].
func (a Avatar) SafeSVG() (string, error) {
	if err := a.ValidateSafeSVG(); err != nil {
		return "", err
	}
	return a.SVG(), nil
}

func hasForbiddenXMLControl(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0x7f || (c < 0x20 && c != '\t' && c != '\n' && c != '\r') {
			return true
		}
	}
	return false
}

// hasXMLIllegalRune reports U+FFFE and U+FFFF, which no XML document may hold.
func hasXMLIllegalRune(s string) bool {
	return strings.Contains(s, "\uFFFE") || strings.Contains(s, "\uFFFF")
}

func isSafeSVGPaint(raw string) bool {
	if raw == "" || hasForbiddenXMLControl(raw) || !utf8.ValidString(raw) {
		return false
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	// Reject characters that could break attributes, CSS declarations, or reference url(...).
	if strings.ContainsAny(s, "\"';<>\\{}") {
		return false
	}
	low := strings.ToLower(s)
	if strings.Contains(low, "url(") || strings.Contains(low, "expression(") {
		return false
	}
	if low == "currentcolor" || low == "transparent" || low == "none" {
		return true
	}
	_, err := parseColor(s)
	return err == nil
}

func isSafeFontFamily(raw string) bool {
	if hasForbiddenXMLControl(raw) || !utf8.ValidString(raw) {
		return false
	}
	if strings.ContainsAny(raw, "\"<>;&\\()") {
		return false
	}
	parts := strings.Split(raw, ",")
	for _, part := range parts {
		p := strings.TrimSpace(part)
		if p == "" {
			return false
		}
		if len(p) >= 2 && p[0] == '\'' && p[len(p)-1] == '\'' {
			p = p[1 : len(p)-1]
			if p == "" {
				return false
			}
		}
		for _, r := range p {
			ok := (r >= 'a' && r <= 'z') ||
				(r >= 'A' && r <= 'Z') ||
				(r >= '0' && r <= '9') ||
				r == ' ' || r == '-' || r == '_'
			if !ok {
				return false
			}
		}
	}
	return true
}

// phpFloat formats a float64 the way PHP casts it to a string at
// precision=14: the exact decimal digits of the value, rounded to 14
// significant digits with ties to even, in scientific notation when there are
// more than 14 digits before the point or more than 3 zeros after it. A
// trailing zero that rounding leaves in place stays ("3.4486028022150E+14").
func phpFloat(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NAN"
	case math.IsInf(v, 1):
		return "INF"
	case math.IsInf(v, -1):
		return "-INF"
	case v == 0:
		if math.Signbit(v) {
			return "-0"
		}
		return "0"
	}

	digits, decPt := exactDecimal(math.Abs(v))
	digits, decPt = roundPHP14(math.Abs(v), digits, decPt)

	var b strings.Builder
	if math.Signbit(v) {
		b.WriteByte('-')
	}
	exp := decPt - 1
	if decPt > 14 || decPt <= -4 {
		b.WriteByte(digits[0])
		b.WriteString(".")
		if len(digits) > 1 {
			b.WriteString(digits[1:])
		} else {
			b.WriteByte('0')
		}
		b.WriteString("E")
		if exp >= 0 {
			b.WriteByte('+')
		}
		b.WriteString(strconv.Itoa(exp))
		return b.String()
	}
	switch {
	case decPt <= 0:
		b.WriteString("0.")
		b.WriteString(strings.Repeat("0", -decPt))
		b.WriteString(digits)
	case decPt >= len(digits):
		b.WriteString(digits)
		b.WriteString(strings.Repeat("0", decPt-len(digits)))
	default:
		b.WriteString(digits[:decPt])
		b.WriteByte('.')
		b.WriteString(digits[decPt:])
	}
	return b.String()
}

// exactDecimal returns the digits and decimal point position of a positive
// float64's exact value, without trailing zeros.
func exactDecimal(abs float64) (digits string, decPt int) {
	if abs == math.Trunc(abs) && abs < 1e15 {
		// An integer below 2^53 is exact; its decimal form needs no big arithmetic.
		s := strconv.FormatInt(int64(abs), 10)
		return strings.TrimRight(s, "0"), len(s)
	}
	bits := math.Float64bits(abs)
	exponent := int(bits>>52) & 0x7ff
	mantissa := bits & (1<<52 - 1)
	shift := exponent - 1075
	if exponent != 0 {
		mantissa |= 1 << 52
	} else {
		shift = -1074
	}
	// The value is mantissa * 2^shift. Stripping factors of two from the mantissa
	// leaves digits that never end in a zero.
	for mantissa%2 == 0 {
		mantissa >>= 1
		shift++
	}
	m := new(big.Int).SetUint64(mantissa)
	if shift >= 0 {
		m.Lsh(m, uint(shift))
		digits = m.String()
		decPt = len(digits)
	} else {
		m.Mul(m, new(big.Int).Exp(big.NewInt(5), big.NewInt(int64(-shift)), nil))
		digits = m.String()
		decPt = len(digits) + shift
	}
	return strings.TrimRight(digits, "0"), decPt
}

// roundPHP14 reduces digits to 14 digits as PHP's float conversion does: ties
// go to even, and the result keeps a trailing zero when rounding carried, or
// when PHP's own conversion could not decide from floating point alone and the
// value is at least 1 with at most 15 digits before the point. Otherwise
// trailing zeros go. A carry becomes a single "1" and moves the decimal point.
func roundPHP14(abs float64, digits string, decPt int) (string, int) {
	const prec = 14
	if len(digits) <= prec {
		return digits, decPt
	}
	kept := digits[:prec]
	rest := digits[prec:]
	exactlyHalf := rest[0] == '5' && strings.Trim(rest[1:], "0") == ""
	up := rest[0] > '5' || rest[0] == '5' && (!exactlyHalf || kept[prec-1]%2 == 1)
	if up {
		n, _ := new(big.Int).SetString(kept, 10)
		n.Add(n, big.NewInt(1))
		rounded := n.String()
		if len(rounded) > prec {
			return "1", decPt + 1
		}
		return strings.TrimRight(rounded, "0"), decPt
	}
	// PHP's conversion reaches exact arithmetic only for a remainder of exactly
	// one half on a number of at most 15 digits, and there it keeps the zero.
	if exactlyHalf && decPt <= 15 && abs >= 1 {
		return kept, decPt
	}
	return strings.TrimRight(kept, "0"), decPt
}

// escapeXMLPHP reproduces PHP's htmlspecialchars($s, ENT_XML1 | ENT_QUOTES | ENT_SUBSTITUTE, 'UTF-8'),
// including PHP's exact UTF-8 invalid-sequence replacement state machine.
func escapeXMLPHP(s string) string {
	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x80 {
			switch c {
			case '&':
				b.WriteString("&amp;")
			case '<':
				b.WriteString("&lt;")
			case '>':
				b.WriteString("&gt;")
			case '"':
				b.WriteString("&quot;")
			case '\'':
				b.WriteString("&apos;")
			default:
				b.WriteByte(c)
			}
			i++
			continue
		}

		// Valid UTF-8 starter bytes in PHP's get_next_char: 0xC2..0xF4.
		var need int
		switch {
		case c >= 0xc2 && c <= 0xdf:
			need = 2
		case c >= 0xe0 && c <= 0xef:
			need = 3
		case c >= 0xf0 && c <= 0xf4:
			need = 4
		default:
			b.WriteString("\uFFFD")
			i++
			continue
		}

		// Consume up to `need` bytes, stopping before any valid ASCII or UTF-8 starter byte (0xC2..0xF4).
		end := i + 1
		for end < len(s) && end-i < need {
			nb := s[end]
			if nb < 0x80 || (nb >= 0xc2 && nb <= 0xf4) {
				break
			}
			end++
		}

		seq := s[i:end]
		if len(seq) == need {
			r, sz := utf8.DecodeRuneInString(seq)
			if r != utf8.RuneError && sz == need {
				b.WriteString(seq)
				i = end
				continue
			}
		}
		b.WriteString("\uFFFD")
		i = end
	}

	return b.String()
}
