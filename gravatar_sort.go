package avatar

import (
	"cmp"
	"errors"
	"math"
	"strconv"
	"strings"
)

// gravatarNumber is PHP's numeric interpretation of a string key. The integer
// kind is exact. Overflow is distinct from decimal/exponent notation because
// PHP uses different tie and boundary rules for the two.
type gravatarNumber struct {
	kind     byte // 'i' integer, 'o' overflow, 'f' float, zero if not numeric
	negative bool
	integer  int64
	value    float64
}

func parseGravatarNumber(key string) gravatarNumber {
	const space = " \t\r\n\v\f"
	text := strings.Trim(key, space)
	if text == "" {
		return gravatarNumber{}
	}
	negative := text[0] == '-'
	unsigned := text
	if negative || text[0] == '+' {
		unsigned = text[1:]
	}
	digits := strings.TrimLeft(unsigned, "0123456789")
	end := len(unsigned) - len(digits)
	significant := strings.TrimLeft(unsigned[:end], "0")
	decimal := digits != "" && strings.ContainsRune(".eE", rune(digits[0]))
	overflow := len(significant) >= 20 ||
		len(significant) == 19 && !decimal &&
			(significant > "9223372036854775808" ||
				significant == "9223372036854775808" && (!negative || len(strings.TrimRight(key, space)) != len(key)))
	if !overflow && !decimal {
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return gravatarNumber{}
		}
		return gravatarNumber{kind: 'i', integer: n, value: float64(n)}
	}
	// ParseFloat also accepts Go-specific separators and hex floats. They
	// are not PHP numbers, even when the key starts with decimal digits.
	if strings.ContainsAny(text, "_xXpP") {
		return gravatarNumber{}
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return gravatarNumber{}
	}
	kind := byte('f')
	if overflow {
		kind = 'o'
	}
	return gravatarNumber{kind: kind, negative: negative, value: value}
}

// compareGravatarKeys is PHP's regular sort comparison for two string keys.
// In particular, "s" is a non-numeric key. Its value (the width) is not compared.
func compareGravatarKeys(a, b string, x, y gravatarNumber) int {
	switch {
	case x.kind == 0 || y.kind == 0:
		return strings.Compare(a, b)
	case x.kind == 'i' && y.kind == 'i':
		return cmp.Compare(x.integer, y.integer)
	case x.kind == 'o' && y.kind == 'i':
		if x.negative {
			return -1
		}
		return 1
	case x.kind == 'i' && y.kind == 'o':
		if y.negative {
			return 1
		}
		return -1
	case x.value == y.value && (math.IsInf(x.value, 0) || x.kind == 'o' && y.kind == 'o' && x.negative == y.negative):
		return strings.Compare(a, b)
	default:
		return cmp.Compare(x.value, y.value)
	}
}
