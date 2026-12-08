package avatar

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"

	"golang.org/x/image/colornames"
)

func parseColor(raw string) (color.NRGBA, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return color.NRGBA{}, fmt.Errorf("%w: empty color", ErrInvalidColor)
	}
	low := strings.ToLower(s)
	if low == "transparent" {
		return color.NRGBA{0, 0, 0, 0}, nil
	}
	if c, ok := colornames.Map[low]; ok {
		return color.NRGBA(c), nil
	}

	// rebeccapurple is a CSS named color that x/image's table lacks.
	if low == "rebeccapurple" {
		return color.NRGBA{R: 0x66, G: 0x33, B: 0x99, A: 255}, nil
	}
	if strings.HasPrefix(s, "#") {
		return parseHexColor(s[1:])
	}
	if strings.HasPrefix(low, "rgb(") && strings.HasSuffix(low, ")") {
		return parseRGBColor(s[4:len(s)-1], false)
	}
	if strings.HasPrefix(low, "rgba(") && strings.HasSuffix(low, ")") {
		return parseRGBColor(s[5:len(s)-1], true)
	}
	if strings.HasPrefix(low, "hsl(") && strings.HasSuffix(low, ")") {
		return parseHSLColor(s[4:len(s)-1], false)
	}
	if strings.HasPrefix(low, "hsla(") && strings.HasSuffix(low, ")") {
		return parseHSLColor(s[5:len(s)-1], true)
	}
	return color.NRGBA{}, fmt.Errorf("%w: unsupported color; expected a name, #hex, rgb(), rgba(), hsl() or hsla()", ErrInvalidColor)
}

func parseHexColor(h string) (color.NRGBA, error) {
	switch len(h) {
	case 3:
		r, ok1 := hexNibble(h[0])
		g, ok2 := hexNibble(h[1])
		b, ok3 := hexNibble(h[2])
		if !ok1 || !ok2 || !ok3 {
			return color.NRGBA{}, fmt.Errorf("%w: invalid hex color: expected only hex digits", ErrInvalidColor)
		}
		return color.NRGBA{R: r * 17, G: g * 17, B: b * 17, A: 255}, nil
	case 4:
		r, ok1 := hexNibble(h[0])
		g, ok2 := hexNibble(h[1])
		b, ok3 := hexNibble(h[2])
		a, ok4 := hexNibble(h[3])
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return color.NRGBA{}, fmt.Errorf("%w: invalid hex color: expected only hex digits", ErrInvalidColor)
		}
		return color.NRGBA{R: r * 17, G: g * 17, B: b * 17, A: a * 17}, nil
	case 6:
		r, ok1 := hexByte(h[0], h[1])
		g, ok2 := hexByte(h[2], h[3])
		b, ok3 := hexByte(h[4], h[5])
		if !ok1 || !ok2 || !ok3 {
			return color.NRGBA{}, fmt.Errorf("%w: invalid hex color: expected only hex digits", ErrInvalidColor)
		}
		return color.NRGBA{R: r, G: g, B: b, A: 255}, nil
	case 8:
		r, ok1 := hexByte(h[0], h[1])
		g, ok2 := hexByte(h[2], h[3])
		b, ok3 := hexByte(h[4], h[5])
		a, ok4 := hexByte(h[6], h[7])
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return color.NRGBA{}, fmt.Errorf("%w: invalid hex color: expected only hex digits", ErrInvalidColor)
		}
		return color.NRGBA{R: r, G: g, B: b, A: a}, nil
	default:
		return color.NRGBA{}, fmt.Errorf("%w: invalid hex color: expected 3, 4, 6 or 8 digits, got %d", ErrInvalidColor, len(h))
	}
}

func hexNibble(c byte) (uint8, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

func hexByte(hi, lo byte) (uint8, bool) {
	a, ok1 := hexNibble(hi)
	b, ok2 := hexNibble(lo)
	return (a << 4) | b, ok1 && ok2
}

func parseRGBColor(inner string, withAlpha bool) (color.NRGBA, error) {
	parts := strings.Split(inner, ",")
	want := 3
	if withAlpha {
		want = 4
	}
	if len(parts) != want {
		return color.NRGBA{}, fmt.Errorf("%w: invalid rgb color: expected %d comma-separated parts", ErrInvalidColor, want)
	}
	var rgb [3]uint8
	for i := 0; i < 3; i++ {
		v, err := parseChannel255(strings.TrimSpace(parts[i]), i)
		if err != nil {
			return color.NRGBA{}, err
		}
		rgb[i] = v
	}
	a := uint8(255)
	if withAlpha {
		av, err := parseAlpha(strings.TrimSpace(parts[3]), 3)
		if err != nil {
			return color.NRGBA{}, err
		}
		a = av
	}
	return color.NRGBA{R: rgb[0], G: rgb[1], B: rgb[2], A: a}, nil
}

// cssFloat parses a number as CSS writes it: digits with at most one point,
// with an optional leading minus. Go's own number syntax (hex floats,
// underscores, exponents, Inf and NaN) is refused.
func cssFloat(s string) (float64, bool) {
	digits := 0
	dot := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '-' && i == 0:
		case c == '.':
			// A decimal point is followed by a digit, as CSS writes numbers.
			if dot || i+1 >= len(s) || s[i+1] < '0' || s[i+1] > '9' {
				return 0, false
			}
			dot = true
		case c >= '0' && c <= '9':
			digits++
		default:
			return 0, false
		}
	}
	if digits == 0 {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

// parseChannel255 reads a channel as a number within 0..255 or a percentage.
// The error names the part's position, never its text: a color can come from
// a request.
func parseChannel255(s string, index int) (uint8, error) {
	if strings.HasSuffix(s, "%") {
		f, ok := cssFloat(strings.TrimSuffix(s, "%"))
		if !ok || f < 0 || f > 100 {
			return 0, fmt.Errorf("%w: rgb part %d is not a number within 0..255 or a percentage within 0..100%%", ErrInvalidColor, index+1)
		}
		return uint8(math.Round(f * 2.55)), nil
	}
	f, ok := cssFloat(s)
	if !ok || f < 0 || f > 255 {
		return 0, fmt.Errorf("%w: rgb part %d is not a number within 0..255 or a percentage within 0..100%%", ErrInvalidColor, index+1)
	}
	return uint8(math.Round(f)), nil
}

// parseAlpha reads an alpha as a number within 0..1 or a percentage. The
// error names the part's position, never its text.
func parseAlpha(s string, index int) (uint8, error) {
	if strings.HasSuffix(s, "%") {
		f, ok := cssFloat(strings.TrimSuffix(s, "%"))
		if !ok || f < 0 || f > 100 {
			return 0, fmt.Errorf("%w: part %d is not an alpha within 0..1 or a percentage within 0..100%%", ErrInvalidColor, index+1)
		}
		return uint8(math.Round(f * 2.55)), nil
	}
	f, ok := cssFloat(s)
	if !ok || f < 0 || f > 1 {
		return 0, fmt.Errorf("%w: part %d is not an alpha within 0..1 or a percentage within 0..100%%", ErrInvalidColor, index+1)
	}
	return uint8(math.Round(f * 255)), nil
}

func parseHSLColor(inner string, withAlpha bool) (color.NRGBA, error) {
	parts := strings.Split(inner, ",")
	want := 3
	if withAlpha {
		want = 4
	}
	if len(parts) != want {
		return color.NRGBA{}, fmt.Errorf("%w: invalid hsl color: expected %d comma-separated parts", ErrInvalidColor, want)
	}
	hStr := strings.TrimSpace(parts[0])
	hStr = strings.TrimSuffix(hStr, "deg")
	h, ok := cssFloat(hStr)
	if !ok {
		return color.NRGBA{}, fmt.Errorf("%w: hsl part 1 is not a hue: expected a number with an optional \"deg\"", ErrInvalidColor)
	}
	sVal, err := parsePercentUnit(strings.TrimSpace(parts[1]), 2)
	if err != nil {
		return color.NRGBA{}, err
	}
	lVal, err := parsePercentUnit(strings.TrimSpace(parts[2]), 3)
	if err != nil {
		return color.NRGBA{}, err
	}
	a := uint8(255)
	if withAlpha {
		av, err := parseAlpha(strings.TrimSpace(parts[3]), 3)
		if err != nil {
			return color.NRGBA{}, err
		}
		a = av
	}
	r, g, b := hslToRGB(h, sVal, lVal)
	return color.NRGBA{R: r, G: g, B: b, A: a}, nil
}

// parsePercentUnit reads a percentage within 0..100%. The error names the
// part's position, never its text.
func parsePercentUnit(s string, index int) (float64, error) {
	f, ok := 0.0, false
	if strings.HasSuffix(s, "%") {
		f, ok = cssFloat(strings.TrimSuffix(s, "%"))
	}
	if !ok || f < 0 || f > 100 {
		return 0, fmt.Errorf("%w: hsl part %d is not a percentage within 0..100%%", ErrInvalidColor, index)
	}
	return f / 100.0, nil
}

func hslToRGB(h, s, l float64) (uint8, uint8, uint8) {
	h = math.Mod(math.Mod(h, 360)+360, 360)
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - c/2
	var r1, g1, b1 float64
	switch {
	case h < 60:
		r1, g1, b1 = c, x, 0
	case h < 120:
		r1, g1, b1 = x, c, 0
	case h < 180:
		r1, g1, b1 = 0, c, x
	case h < 240:
		r1, g1, b1 = 0, x, c
	case h < 300:
		r1, g1, b1 = x, 0, c
	default:
		r1, g1, b1 = c, 0, x
	}
	return uint8(math.Round((r1 + m) * 255)),
		uint8(math.Round((g1 + m) * 255)),
		uint8(math.Round((b1 + m) * 255))
}
