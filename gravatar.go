package avatar

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
)

// The Gravatar query is bounded, so a request cannot make the URL as long as
// it likes, nor make the call read a map as large as it likes.
const (
	// MaxGravatarParams is the largest number of query parameters kept.
	MaxGravatarParams = 32
	// MaxGravatarQueryBytes is the largest encoded query kept, without its "?".
	MaxGravatarQueryBytes = 4096
	// MaxGravatarInputKeys is the largest number of parameter keys read. A map
	// with more adds none of its parameters.
	MaxGravatarInputKeys = 128
)

// Gravatar returns the Gravatar URL for the avatar's raw name, matching PHP's
// Avatar::toGravatar($param). It hashes the ASCII-lowercased, PHP-trimmed name with
// SHA-256, includes s=<width> unless overridden in params, and RFC 3986
// percent-encodes keys and values. It orders keys by PHP's numeric-string
// rules without converting canonical decimal keys to PHP array integers.
// Go maps have no insertion order, so equal comparisons and contradictory
// key sets use a stable insertion sort starting in byte order.
// Unlike PHP, the query is bounded:
// a map with more than [MaxGravatarInputKeys] keys adds no parameter, and
// otherwise at most [MaxGravatarParams] parameters whose encoded form is at most
// [MaxGravatarQueryBytes] are kept, in key order, and the rest are left out.
func (a Avatar) Gravatar(params map[string]string) string {
	resolved := a.resolved()
	return buildGravatarURL(resolved.name, resolved.width, true, params)
}

// GravatarWithoutSize returns the Gravatar URL without automatically adding s=<width>.
// An explicit "s" entry is subject to the same 128 input keys, 32 parameters,
// and 4096 encoded query bytes as any other entry.
func (a Avatar) GravatarWithoutSize(params map[string]string) string {
	resolved := a.resolved()
	return buildGravatarURL(resolved.name, 0, false, params)
}

func buildGravatarURL(name string, width int, includeSize bool, params map[string]string) string {
	normalized := asciiLower(trimPHP(name))
	sum := sha256.Sum256([]byte(normalized))

	var b strings.Builder
	b.Grow(128)
	b.WriteString("https://www.gravatar.com/avatar/")
	b.WriteString(hex.EncodeToString(sum[:]))

	// A map with more keys than are read adds none of its parameters: the
	// call does not walk it. The default size still applies.
	if len(params) > MaxGravatarInputKeys {
		params = nil
	}
	_, sizeGiven := params["s"]
	withSize := includeSize && width != 0 && !sizeGiven
	keys := sortedGravatarKeys(params, withSize)
	budget, kept := MaxGravatarQueryBytes, 0
	write := func(key, value string) bool {
		if kept >= MaxGravatarParams {
			return false
		}
		escapedKey, ok := escapeWithin(key, budget)
		if !ok {
			return false
		}
		rest := budget - len(escapedKey) - 1 // the "="
		if kept > 0 {
			rest-- // the "&"
		}
		if rest < 0 {
			return false // no room for the "="
		}
		escapedValue, ok := escapeWithin(value, rest)
		if !ok {
			return false
		}
		budget -= len(escapedKey) + len(escapedValue) + 1
		if kept > 0 {
			b.WriteByte('&')
			budget--
		} else {
			b.WriteByte('?')
		}
		b.WriteString(escapedKey)
		b.WriteByte('=')
		b.WriteString(escapedValue)
		kept++
		return true
	}
	for _, key := range keys {
		value := params[key]
		if key == "s" && withSize {
			value = strconv.Itoa(width)
		}
		if !write(key, value) {
			break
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

// escapeWithin is s as RFC 3986 writes it, and false when that would be longer
// than limit. It looks at s only as far as the limit reaches, and builds
// nothing that does not fit.
func escapeWithin(s string, limit int) (string, bool) {
	if limit < 0 {
		return "", false
	}
	const upperHex = "0123456789ABCDEF"
	n := 0
	for i := 0; i < len(s); i++ {
		size := 1
		if !isRFC3986Unreserved(s[i]) {
			size = 3
		}
		if n+size > limit {
			return "", false
		}
		n += size
	}
	if n == len(s) {
		return s, true
	}
	var b strings.Builder
	b.Grow(n)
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
	return b.String(), true
}

// sortedGravatarKeys bounds both the key count and bytes examined before sorting.
func sortedGravatarKeys(params map[string]string, withSize bool) []string {
	keys := make([]string, 0, len(params)+1)
	for key := range params {
		if len(key) <= MaxGravatarQueryBytes {
			keys = append(keys, key)
		}
	}
	if withSize {
		keys = append(keys, "s")
	}
	slices.Sort(keys)
	numbers := make([]gravatarNumber, len(keys))
	for i, key := range keys {
		numbers[i] = parseGravatarNumber(key)
	}
	// The PHP comparison can have cycles, e.g. 10 < 1a < 9 < 10.
	// An insertion sort seeded in byte order is stable and deterministic
	// without requiring a strict weak ordering from that comparison.
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && compareGravatarKeys(keys[j-1], keys[j], numbers[j-1], numbers[j]) > 0; j-- {
			keys[j-1], keys[j] = keys[j], keys[j-1]
			numbers[j-1], numbers[j] = numbers[j], numbers[j-1]
		}
	}
	return keys
}

func isRFC3986Unreserved(c byte) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '-' || c == '.' || c == '_' || c == '~'
}
