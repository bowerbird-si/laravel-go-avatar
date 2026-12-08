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
// SHA-256, includes s=<width> unless overridden in params, sorts parameters by key,
// and RFC 3986 percent-encodes keys and values. Unlike PHP, the query is bounded:
// a map with more than [MaxGravatarInputKeys] keys adds no parameter, and
// otherwise at most [MaxGravatarParams] parameters whose encoded form is at most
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

	var b strings.Builder
	b.Grow(128)
	b.WriteString("https://www.gravatar.com/avatar/")
	b.WriteString(hex.EncodeToString(sum[:]))

	// A map with more keys than are read adds none of its parameters: the
	// call does not walk it. The default size still applies.
	if len(params) > MaxGravatarInputKeys {
		params = nil
	}
	// The parameters are read in key order, and only as many as a query can
	// hold are ever collected; each is escaped only within the bytes left, so
	// a long key or value from a request costs a look at its length, not a copy.
	keys := firstKeys(params, MaxGravatarParams, MaxGravatarQueryBytes)
	_, sizeGiven := params["s"]
	withSize := includeSize && width != 0 && !sizeGiven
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
	for _, k := range keys {
		if withSize && k > "s" {
			withSize = false
			if !write("s", strconv.Itoa(width)) {
				return b.String()
			}
		}
		if !write(k, params[k]) {
			return b.String()
		}
	}
	if withSize {
		write("s", strconv.Itoa(width))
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

// firstKeys returns up to n keys of params in key order without collecting the
// map: a key longer than limit, which no query can hold, is passed over
// unread, and no more than n keys are kept at any time.
func firstKeys(params map[string]string, n, limit int) []string {
	keys := make([]string, 0, min(n, len(params)))
	for k := range params {
		if len(k) > limit {
			continue
		}
		i, _ := slices.BinarySearch(keys, k)
		if i == n {
			continue // larger than every key kept
		}
		if len(keys) < n {
			keys = append(keys, "")
		}
		copy(keys[i+1:], keys[i:])
		keys[i] = k
	}
	return keys
}

func isRFC3986Unreserved(c byte) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '-' || c == '.' || c == '_' || c == '~'
}
