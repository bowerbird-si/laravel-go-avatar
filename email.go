package avatar

import "strings"

// isEmail reports whether PHP's filter_var($s, FILTER_VALIDATE_EMAIL) accepts s,
// which is what laravolt/avatar asks before it reads a name as an email address.
//
// PHP matches a regular expression by Michael Rushton (2009-10). The accepted
// language, derived from PHP's observed behaviour and checked against PHP by
// differential testing, is: at most 320 octets, all ASCII, and less than 255
// "units" long (a character, an escaped character, each optionally in quotes);
// a local part of less than 65 such units, made of dot-separated words, each a
// run of atom characters or a quoted string; then "@" and either a hostname or
// a bracketed literal. A hostname has no run of 64 or more non-dot characters,
// one or more labels that end in a dot and may start with "xn--", and a last
// label that starts with a letter. A literal is a strict IPv4 address, or
// "IPv6:" followed by PHP's own IPv6 syntax, optionally in front of an IPv4
// address. The matcher gives up past emailStepLimit steps and then reports
// false, as PCRE does past its backtracking limit.
func isEmail(s string) bool {
	_, ok := matchEmail(s)
	return ok
}

// matchEmail reports whether s is an address, and how many steps the match took.
func matchEmail(s string) (steps int, ok bool) {
	if len(s) == 0 || len(s) > 320 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return 0, false
		}
	}
	if emailTooManyUnits(s) {
		return 0, false
	}
	m := &emailMatcher{s: s}
	ok = emailRoot(m, 0, func(j int) bool { return j == len(s) && m.steps <= emailStepLimit })
	return m.steps, ok
}

// emailTooManyUnits reports whether the two length guards of the pattern fail:
// 255 or more units from the start, or 65 or more units right before an "@".
// It walks the positions reachable with whole units, with the unit count
// capped at 255, so a name full of quotes and backslashes costs linear time.
func emailTooManyUnits(s string) bool {
	const cap = 255
	reach := make([][]bool, len(s)+1)
	for i := range reach {
		reach[i] = make([]bool, cap+1)
	}
	reach[0][0] = true
	for i := 0; i <= len(s); i++ {
		for c := 0; c <= cap; c++ {
			if !reach[i][c] {
				continue
			}
			if c >= cap {
				return true
			}
			if c >= 65 && i < len(s) && s[i] == '@' {
				return true
			}
			for _, n := range emailUnitLengths(s, i) {
				reach[i+n][c+1] = true
			}
		}
	}
	return false
}

// emailUnitLengths returns the lengths a unit can have at i: `"?\ c"?` for an
// escaped ASCII character, or `"?"c"?` for any character but "\" and '"'.
func emailUnitLengths(s string, i int) []int {
	var lengths []int
	rest := s[i:]
	if strings.HasPrefix(rest, `"`) {
		if len(rest) >= 3 && rest[1] == '\\' && rest[2] <= 0x7f {
			lengths = append(lengths, 3)
			if len(rest) >= 4 && rest[3] == '"' {
				lengths = append(lengths, 4)
			}
		}
		if len(rest) >= 2 && rest[1] != '\\' && rest[1] != '"' {
			lengths = append(lengths, 2)
			if len(rest) >= 3 && rest[2] == '"' {
				lengths = append(lengths, 3)
			}
		}
		return lengths
	}
	if len(rest) >= 2 && rest[0] == '\\' && rest[1] <= 0x7f {
		lengths = append(lengths, 2)
		if len(rest) >= 3 && rest[2] == '"' {
			lengths = append(lengths, 3)
		}
		return lengths
	}
	if len(rest) >= 1 && rest[0] != '\\' && rest[0] != '"' {
		lengths = append(lengths, 1)
		if len(rest) >= 2 && rest[1] == '"' {
			lengths = append(lengths, 2)
		}
	}
	return lengths
}

// emailMatcher is the state of one match: the input and a budget of steps,
// so an input crafted to make the pattern backtrack cannot run for long.
type emailMatcher struct {
	s     string
	steps int
}

// emailStepLimit bounds a match's work. PCRE gives up after a million
// backtracks and PHP then treats the address as invalid; this does the same,
// on a lower budget that no real address comes near.
const emailStepLimit = 100_000

// spent counts one step, until the budget is used up, and reports whether it is.
func (m *emailMatcher) spent() bool {
	if m.steps >= emailStepLimit {
		return true
	}
	m.steps++
	return false
}

// A node matches m.s from i and calls next with every position it may end at;
// it reports whether next accepted one of them.
type emailNode func(m *emailMatcher, i int, next func(int) bool) bool

// either tries the alternatives in order.
func either(nodes ...emailNode) emailNode {
	return func(m *emailMatcher, i int, next func(int) bool) bool {
		for _, n := range nodes {
			if n(m, i, next) {
				return true
			}
		}
		return false
	}
}

// then matches the nodes one after another.
func then(nodes ...emailNode) emailNode {
	return func(m *emailMatcher, i int, next func(int) bool) bool {
		return matchSeq(nodes, m, i, next)
	}
}

func matchSeq(nodes []emailNode, m *emailMatcher, i int, next func(int) bool) bool {
	if m.spent() {
		return false
	}
	if len(nodes) == 0 {
		return next(i)
	}
	return nodes[0](m, i, func(j int) bool { return matchSeq(nodes[1:], m, j, next) })
}

// maybe matches a node zero or one time.
func maybe(n emailNode) emailNode {
	return func(m *emailMatcher, i int, next func(int) bool) bool {
		return n(m, i, next) || next(i)
	}
}

const emailNoMax = -1

// several matches n min to max times (max is emailNoMax for no bound),
// trying the longer runs first.
func several(n emailNode, min, max int) emailNode {
	return func(m *emailMatcher, i int, next func(int) bool) bool {
		return matchSeveral(n, m, i, 0, min, max, next)
	}
}

func matchSeveral(n emailNode, m *emailMatcher, i, count, min, max int, next func(int) bool) bool {
	if m.spent() {
		return false
	}
	if max < 0 || count < max {
		if n(m, i, func(j int) bool {
			// A repeat that consumes nothing could never stop.
			if j == i {
				return false
			}
			return matchSeveral(n, m, j, count+1, min, max, next)
		}) {
			return true
		}
	}
	return count >= min && next(i)
}

// text matches a literal, ASCII case-insensitively, as the pattern's i flag does.
func text(lit string) emailNode {
	return func(m *emailMatcher, i int, next func(int) bool) bool {
		if m.spent() {
			return false
		}
		if len(m.s)-i < len(lit) || !strings.EqualFold(m.s[i:i+len(lit)], lit) {
			return false
		}
		return next(i + len(lit))
	}
}

// where matches one byte the class accepts.
func where(class func(byte) bool) emailNode {
	return func(m *emailMatcher, i int, next func(int) bool) bool {
		if m.spent() {
			return false
		}
		if i < len(m.s) && class(m.s[i]) {
			return next(i + 1)
		}
		return false
	}
}

// notAhead fails when n can match at i.
func notAhead(n emailNode) emailNode {
	return func(m *emailMatcher, i int, next func(int) bool) bool {
		if n(m, i, func(int) bool { return true }) {
			return false
		}
		return next(i)
	}
}

func emailByte(c byte) func(byte) bool {
	return func(b byte) bool { return b == c }
}

func emailRange(lo, hi byte) func(byte) bool {
	return func(b byte) bool { return b >= lo && b <= hi }
}

func emailAnyOf(set string) func(byte) bool {
	return func(b byte) bool { return strings.IndexByte(set, b) >= 0 }
}

func emailNot(fs ...func(byte) bool) func(byte) bool {
	return func(b byte) bool {
		for _, f := range fs {
			if f(b) {
				return false
			}
		}
		return true
	}
}

func emailEither(a, b func(byte) bool) func(byte) bool {
	return func(c byte) bool { return a(c) || b(c) }
}

var (
	emailHexDigit   = emailAnyOf("0123456789abcdefABCDEF")
	emailDigit      = emailRange('0', '9')
	emailLetter     = emailEither(emailRange('a', 'z'), emailRange('A', 'Z'))
	emailAlnum      = emailEither(emailDigit, emailLetter)
	emailAscii      = emailRange(0x00, 0x7f)
	emailAnyChar    = emailNot(emailByte('\n')) // what "." matches without the s flag
	emailNotDot     = emailNot(emailByte('.'))
	emailQuote      = emailByte('"')
	emailBackslash  = emailByte('\\')
	emailColon      = emailByte(':')
	emailDot        = emailByte('.')
	emailClose      = emailByte(']')
	emailDash       = emailByte('-')
	emailAt         = emailByte('@')
	emailOpen       = emailByte('[')
	emailAtomChar   = emailEither(emailAnyOf("!#$%&'*+-/0123456789=?^_`{|}~"), emailLetter)
	emailQuotedChar = emailQuotedText
	emailColonOrEnd = emailEither(emailColon, emailClose)
)

// emailQuotedText is a character allowed unescaped inside a quoted string.
func emailQuotedText(b byte) bool {
	return b >= 0x01 && b <= 0x08 || b == 0x0b || b == 0x0c || b >= 0x0e && b <= 0x1f ||
		b == '!' || b >= '#' && b <= '[' || b >= ']' && b <= 0x7f
}

var emailRoot = then(
	then(emailWord, several(then(where(emailDot), emailWord), 0, emailNoMax)),
	where(emailAt),
	either(emailHostname, emailLiteral),
)

var emailWord = either(
	several(where(emailAtomChar), 1, emailNoMax),
	then(where(emailQuote), several(emailQuotedUnit, 0, emailNoMax), where(emailQuote)),
)

var emailQuotedUnit = either(
	where(emailQuotedChar),
	then(where(emailBackslash), where(emailAscii)),
)

var emailHostname = then(
	// No run of 64 or more non-dot characters anywhere ahead.
	notAhead(then(several(where(emailAnyChar), 0, emailNoMax), several(where(emailNotDot), 64, emailNoMax))),
	several(emailLabelDot, 1, emailNoMax),
	emailFinalLabel,
)

var emailLabelDot = then(
	maybe(text("xn--")),
	several(where(emailAlnum), 1, emailNoMax),
	several(then(several(where(emailDash), 1, emailNoMax), several(where(emailAlnum), 1, emailNoMax)), 0, emailNoMax),
	where(emailDot),
)

var emailFinalLabel = then(
	either(
		then(where(emailLetter), several(where(emailAlnum), 0, emailNoMax)),
		then(text("xn--"), several(where(emailAlnum), 1, emailNoMax)),
	),
	several(then(several(where(emailDash), 1, emailNoMax), several(where(emailAlnum), 1, emailNoMax)), 0, emailNoMax),
)

var emailLiteral = then(
	where(emailOpen),
	either(
		then(text("IPv6:"), either(emailEightGroups, emailCompressed)),
		then(maybe(then(text("IPv6:"), either(emailSixGroupsColon, emailShortCompressed))), emailIPv4),
	),
	where(emailClose),
)

var emailHexGroup = several(where(emailHexDigit), 1, 4)

var emailEightGroups = then(emailHexGroup, several(then(where(emailColon), emailHexGroup), 7, 7))

// emailCompressed is "::" with up to six groups on each side, refused when
// seven or more hex digits directly precede a ":" or "]" ahead.
var emailCompressed = then(
	notAhead(several(then(several(where(emailAnyChar), 0, emailNoMax), where(emailHexDigit), where(emailColonOrEnd)), 7, emailNoMax)),
	maybe(then(emailHexGroup, several(then(where(emailColon), emailHexGroup), 0, 5))),
	text("::"),
	maybe(then(emailHexGroup, several(then(where(emailColon), emailHexGroup), 0, 5))),
)

var emailSixGroupsColon = then(emailHexGroup, several(then(where(emailColon), emailHexGroup), 5, 5), where(emailColon))

// emailShortCompressed is "::" with up to four groups on each side, the right
// one ending in ":", refused when five or more hex digits precede a ":".
var emailShortCompressed = then(
	notAhead(several(then(several(where(emailAnyChar), 0, emailNoMax), where(emailHexDigit), where(emailColon)), 5, emailNoMax)),
	maybe(then(emailHexGroup, several(then(where(emailColon), emailHexGroup), 0, 3))),
	text("::"),
	maybe(then(emailHexGroup, several(then(where(emailColon), emailHexGroup), 0, 3), where(emailColon))),
)

var emailIPv4 = then(emailOctet, several(then(where(emailDot), emailOctet), 3, 3))

var emailOctet = either(
	then(text("25"), where(emailRange('0', '5'))),
	then(text("2"), where(emailRange('0', '4')), where(emailDigit)),
	then(text("1"), where(emailDigit), where(emailDigit)),
	then(maybe(where(emailRange('1', '9'))), where(emailDigit)),
)
