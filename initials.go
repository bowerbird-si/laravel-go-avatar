package avatar

import (
	"strings"
	"unicode/utf8"
)

// InitialsOptions controls how an [InitialsGenerator] derives initials from a
// name. It corresponds to the parameters of PHP's GeneratorInterface::make.
type InitialsOptions struct {
	// Length is the most characters to take. A negative value drops that many
	// from the end, as PHP's mb_substr does.
	Length int
	// Uppercase uppercases ASCII letters, like PHP's strtoupper.
	Uppercase bool
	// ASCII transliterates the name first, with [ToASCII].
	ASCII bool
	// RTL reverses the characters.
	RTL bool
}

// InitialsGenerator turns a display name or email address into initials.
// Implementations must be safe for concurrent use by multiple goroutines.
// It corresponds to PHP's Laravolt\Avatar\Generator\GeneratorInterface.
type InitialsGenerator interface {
	Initials(name string, opts InitialsOptions) string
}

// InitialsFunc adapts a function to [InitialsGenerator].
type InitialsFunc func(name string, opts InitialsOptions) string

// Initials calls f(name, opts).
func (f InitialsFunc) Initials(name string, opts InitialsOptions) string {
	return f(name, opts)
}

type defaultGenerator struct{}

// DefaultInitials returns PHP's Laravolt\Avatar\Generator\DefaultGenerator:
// an email address takes the first characters of its local part's words, a
// single word takes its first characters, several words take each word's first
// character. Empty words from consecutive spaces count, as in PHP.
func DefaultInitials() InitialsGenerator {
	return defaultGenerator{}
}

func (defaultGenerator) Initials(name string, opts InitialsOptions) string {
	// PHP: a valid email address becomes its local part with dots as spaces.
	if isEmail(name) {
		if at := strings.IndexByte(name, '@'); at >= 0 {
			name = strings.ReplaceAll(name[:at], ".", " ")
		}
	}
	if opts.ASCII {
		name = ToASCII(name)
	}

	var initial string
	if !strings.Contains(name, " ") {
		initial = name
		if len(name) >= opts.Length {
			initial = mbSubstr(name, opts.Length)
		}
	} else {
		// PHP takes each word's first character, then slices that list, empty
		// entries included, so "John  Doe" gives ["J", "", "D"].
		words := strings.Split(name, " ")
		initials := make([]string, len(words))
		for i, w := range words {
			initials[i] = mbSubstr(w, 1)
		}
		if opts.Length < len(initials) {
			initials = initials[:max(opts.Length, 0)]
		}
		initial = strings.Join(initials, "")
	}

	if opts.Uppercase {
		initial = asciiUpper(initial)
	}
	if opts.RTL {
		initial = mbReverse(initial)
	}
	return initial
}

// asciiUpper converts ASCII 'a'..'z' to 'A'..'Z' and leaves every other byte
// alone, like PHP's strtoupper.
func asciiUpper(s string) string {
	hasLower := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 'a' && s[i] <= 'z' {
			hasLower = true
			break
		}
	}
	if !hasLower {
		return s
	}
	out := []byte(s)
	for i, c := range out {
		if c >= 'a' && c <= 'z' {
			out[i] = c - ('a' - 'A')
		}
	}
	return string(out)
}

// mbSubstr returns the first length characters of s like PHP's
// mb_substr($s, 0, $length, 'UTF-8'): a negative length drops characters from
// the end, and malformed UTF-8 follows the mbstring decoder, which replaces a
// truncated sequence with one "?" and every byte of a complete but invalid
// sequence (overlong, surrogate, beyond U+10FFFF) and of an invalid lead or
// lone continuation byte with its own "?".
func mbSubstr(s string, length int) string {
	if length == 0 || s == "" {
		return ""
	}
	if utf8.ValidString(s) {
		if length > 0 {
			return runePrefix(s, length)
		}
		return runePrefix(s, utf8.RuneCountInString(s)+length)
	}
	tokens := mbTokens(s)
	if length < 0 {
		// A negative length drops that many characters from the end; fewer
		// characters than that leaves nothing.
		return strings.Join(tokens[:max(len(tokens)+length, 0)], "")
	}
	return strings.Join(tokens[:min(length, len(tokens))], "")
}

// runePrefix returns the first n characters, or "" when n is not positive.
func runePrefix(s string, n int) string {
	if n <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

func isContByte(b byte) bool { return b&0xc0 == 0x80 }

// mbTokens splits s as the mbstring UTF-8 decoder does: every element is either
// a well-formed character or a single "?".
func mbTokens(s string) []string {
	tokens := make([]string, 0, len(s))
	for i := 0; i < len(s); {
		b := s[i]
		var need int
		switch {
		case b < 0x80:
			tokens = append(tokens, s[i:i+1])
			i++
			continue
		case b >= 0xc2 && b <= 0xdf:
			need = 1
		case b >= 0xe0 && b <= 0xef:
			need = 2
		case b >= 0xf0 && b <= 0xf4:
			need = 3
		default:
			// Invalid lead byte or lone continuation byte.
			tokens = append(tokens, "?")
			i++
			continue
		}
		end := i + 1
		for end < len(s) && end-i-1 < need && isContByte(s[end]) {
			end++
		}
		rejected := end-i-1 > 0 && secondByteRejected(b, s[i+1])
		switch {
		case rejected:
			// An overlong, surrogate or too large start is rejected as soon as its
			// second byte is seen, one "?" per byte read so far.
			for range end - i {
				tokens = append(tokens, "?")
			}
		case end-i-1 < need:
			// Truncated by the end of the string or a non-continuation byte.
			tokens = append(tokens, "?")
		default:
			tokens = append(tokens, s[i:end])
		}
		i = end
	}
	return tokens
}

// secondByteRejected reports whether b2, a continuation byte that follows the
// three or four byte lead, starts a sequence mbstring rejects: overlong (E0 or
// F0 with a low second byte), a surrogate (ED) or beyond U+10FFFF (F4).
func secondByteRejected(lead, b2 byte) bool {
	switch lead {
	case 0xe0:
		return b2 < 0xa0
	case 0xed:
		return b2 >= 0xa0
	case 0xf0:
		return b2 < 0x90
	case 0xf4:
		return b2 >= 0x90
	default:
		return false
	}
}

// mbSplit splits s like PHP's mb_str_split, which groups bytes by their lead
// byte without checking the continuation bytes: 0xC2..0xDF start two bytes,
// 0xE0..0xEF three, 0xF0..0xF4 four, and everything else is one byte.
func mbSplit(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		n := 1
		switch b := s[i]; {
		case b >= 0xc2 && b < 0xe0:
			n = 2
		case b >= 0xe0 && b < 0xf0:
			n = 3
		case b >= 0xf0 && b <= 0xf4:
			n = 4
		}
		end := min(i+n, len(s))
		out = append(out, s[i:end])
		i = end
	}
	return out
}

// mbReverse reverses the characters of s as PHP's
// mb_str_split + reverse + implode does.
func mbReverse(s string) string {
	if s == "" {
		return ""
	}
	if utf8.ValidString(s) {
		runes := []rune(s)
		for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
			runes[i], runes[j] = runes[j], runes[i]
		}
		return string(runes)
	}
	groups := mbSplit(s)
	for i, j := 0, len(groups)-1; i < j; i, j = i+1, j-1 {
		groups[i], groups[j] = groups[j], groups[i]
	}
	return strings.Join(groups, "")
}
