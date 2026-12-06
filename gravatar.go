package avatar

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Gravatar returns the Gravatar URL for the avatar's raw name, matching PHP's
// Avatar::toGravatar($param). It hashes the ASCII-lowercased, PHP-trimmed name with
// SHA-256, includes s=<width> unless overridden in params, sorts parameters by key,
// and RFC 3986 percent-encodes keys and values.
func (a Avatar) Gravatar(params map[string]string) string {
	resolved := a.resolved()
	return buildGravatarURL(resolved.name, resolved.width, true, params)
}

// GravatarWithoutSize returns the Gravatar URL without automatically adding s=<width>.
// Any explicit "s" entry in params is still emitted.
func (a Avatar) GravatarWithoutSize(params map[string]string) string {
	resolved := a.resolved()
	return buildGravatarURL(resolved.name, 0, false, params)
}

func buildGravatarURL(name string, width int, includeSize bool, params map[string]string) string {
	normalized := asciiLower(trimPHP(name))
	sum := sha256.Sum256([]byte(normalized))

	attrs := make(map[string]string, len(params)+1)
	if includeSize && width != 0 {
		attrs["s"] = strconv.Itoa(width)
	}
	for k, v := range params {
		attrs[k] = v
	}

	var b strings.Builder
	b.Grow(128)
	b.WriteString("https://www.gravatar.com/avatar/")
	b.WriteString(hex.EncodeToString(sum[:]))

	if len(attrs) > 0 {
		keys := slices.Sorted(maps.Keys(attrs))
		b.WriteByte('?')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte('&')
			}
			b.WriteString(escapeRFC3986(k))
			b.WriteByte('=')
			b.WriteString(escapeRFC3986(attrs[k]))
		}
	}

	return b.String()
}

// trimPHP removes PHP's default trim() bytes: " \n\r\t\v\x00".
func trimPHP(s string) string {
	return strings.Trim(s, " \n\r\t\v\x00")
}

func asciiLower(s string) string {
	needsChange := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			needsChange = true
			break
		}
	}
	if !needsChange {
		return s
	}
	out := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return string(out)
}

func escapeRFC3986(s string) string {
	const upperHex = "0123456789ABCDEF"
	needsEscape := false
	for i := 0; i < len(s); i++ {
		if !isRFC3986Unreserved(s[i]) {
			needsEscape = true
			break
		}
	}
	if !needsEscape {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 12)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isRFC3986Unreserved(c) {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(upperHex[c>>4])
			b.WriteByte(upperHex[c&0x0f])
		}
	}
	return b.String()
}

func isRFC3986Unreserved(c byte) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '-' || c == '.' || c == '_' || c == '~'
}
