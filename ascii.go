package avatar

import (
	"strings"
	"unicode/utf8"
)

// ToASCII transliterates a string to its closest ASCII representation using the
// English Portable ASCII table, matching PHP's Illuminate\Support\Str::ascii($s, 'en').
func ToASCII(s string) string {
	if s == "" {
		return ""
	}
	if allPrintableASCII(s) {
		return s
	}

	mapped := s
	if utf8.ValidString(s) && hasHighByte(s) {
		mapped = replaceASCII(s)
	}

	return cleanASCII(mapped)
}

func allPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func hasHighByte(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

func isPrintableRune(r rune) bool {
	return r >= 0x20 && r <= 0x7e
}

func isASCIILetter(r rune) bool {
	return (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
}

func needsFullASCIIMap(s string) bool {
	if len(s) > 64 {
		return true
	}
	nonPrintable := 0
	var prev rune
	hasCombining := false
	for i, r := range s {
		if !isPrintableRune(r) {
			nonPrintable++
		}
		if i > 0 && isASCIILetter(prev) && r >= 0x0300 && r <= 0x036f {
			hasCombining = true
		}
		prev = r
	}
	return nonPrintable >= 2 && hasCombining
}

func replaceASCII(s string) string {
	fullMap := needsFullASCIIMap(s)
	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); {
		first, firstSize := utf8.DecodeRuneInString(s[i:])
		if fullMap || !isPrintableRune(first) {
			bestEnd := -1
			bestVal := ""
			pos := i
			for step := 0; step < asciiMaxKeyRunes && pos < len(s); step++ {
				r, sz := utf8.DecodeRuneInString(s[pos:])
				if !fullMap && isPrintableRune(r) {
					break
				}
				pos += sz
				if val, ok := asciiGlobalTable[s[i:pos]]; ok {
					bestEnd = pos
					bestVal = val
				}
			}
			if bestEnd > i {
				b.WriteString(bestVal)
				i = bestEnd
				continue
			}
		}
		b.WriteString(s[i : i+firstSize])
		i += firstSize
	}
	return b.String()
}

func cleanASCII(s string) string {
	if allPrintableASCII(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			b.WriteByte(' ')
		case c == '\n' || c == '\t':
			b.WriteByte(' ')
		case c == 0x10 || c == 0x13 || (c >= 0x20 && c <= 0x7e):
			b.WriteByte(c)
		}
	}
	return b.String()
}
