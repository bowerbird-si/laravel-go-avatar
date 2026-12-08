package avatar

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// The Gravatar query is bounded, so a request cannot make the URL as long as
// it likes.
const (
	// MaxGravatarParams is the largest number of query parameters kept.
	MaxGravatarParams = 32
	// MaxGravatarQueryBytes is the largest encoded query kept, without its "?".
	MaxGravatarQueryBytes = 4096
)

// Gravatar returns the Gravatar URL for the avatar's raw name, matching PHP's
// Avatar::toGravatar($param). It hashes the ASCII-lowercased, PHP-trimmed name with
// SHA-256, includes s=<width> unless overridden in params, sorts parameters by key,
// and RFC 3986 percent-encodes keys and values. Unlike PHP, the query is bounded:
// at most [MaxGravatarParams] parameters whose encoded form is at most
// [MaxGravatarQueryBytes] are kept, in key order, and the rest are left out.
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
		budget, kept := MaxGravatarQueryBytes, 0
		for _, k := range keys {
			key, value := escapeRFC3986(k), escapeRFC3986(attrs[k])
			size := len(key) + len(value) + 1
			if kept > 0 {
				size++
			}
			if kept >= MaxGravatarParams || size > budget {
				break // the query is bounded, whatever the parameters hold
			}
			budget -= size
			if kept == 0 {
				b.WriteByte('?')
			} else {
				b.WriteByte('&')
			}
			b.WriteString(key)
			b.WriteByte('=')
			b.WriteString(value)
			kept++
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
