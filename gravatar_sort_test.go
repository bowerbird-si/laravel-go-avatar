package avatar

import (
	"fmt"
	"strings"
	"testing"
)

func TestGravatarPHPStringKeyComparisons(t *testing.T) {
	// PHP 8.5.12 SORT_REGULAR, with both operands kept as strings.
	// The i64 endpoints differ from PHP arrays with integer-coerced keys.
	tests := []struct {
		a, b string
		want int
	}{
		{"10", "9", 1},
		{"08", "9", -1},
		{" 5", "5", 0},
		{"+5", "05", 0},
		{"1.5", "2", -1},
		{"1e9999", "2e9999", -1},
		{"10e9999", "2e9999", -1},
		{"+1e9999", "-1e9999", 1},
		{"-1e9999", "1e9999", -1},
		{"9223372036854775808", "9223372036854775809", -1},
		{"99999999999999999999", "100000000000000000000", 1},
		{"99999999999999999999", "99999999999999999999.0", -1},
		{"10000000000000000000.0", "10000000000000000000e0", -1},
		{"1e20", "99999999999999999999", 0},
		{"-9223372036854775809", "-9223372036854775808", -1},
		{"9223372036854775807", "9223372036854775808", -1},
		{"-9223372036854775808", "-9223372036854775808 ", 1},
		{"9999999999999999999.0", "9999999999999999999", 0},
		{"1.0", "1.00", 0},
		{"-0", "0", 0},
		{"0.0", "-0.0", 0},
		{" 9223372036854775807", "9223372036854775808", -1},
		{"+9223372036854775808", " 9223372036854775807", 1},
		{"-9223372036854775809", " -9223372036854775808", -1},
		{"-9223372036854775808 ", "-9223372036854775809", -1},
		{"1e309", strings.Repeat("9", 310), -1},
		{"9e-9999", "0.0", 0},
		{" 00.2 ", "0.1", 1},
		{"009223372036854775807", "9223372036854775806", 1},
		{"1000", "s", -1},
	}
	for i, tc := range tests {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			x, y := parseGravatarNumber(tc.a), parseGravatarNumber(tc.b)
			if got := compareGravatarKeys(tc.a, tc.b, x, y); got != tc.want {
				t.Errorf("%q <=> %q = %d, want %d", tc.a, tc.b, got, tc.want)
			}
			if got := compareGravatarKeys(tc.b, tc.a, y, x); got != -tc.want {
				t.Errorf("reversed comparison = %d, want %d", got, -tc.want)
			}
		})
	}
	for _, key := range []string{"1e", "0x1A", "0x1p0", "9-", "1-2", "-", "+", "9+", "1_0.0", "9\x00", " 9", "NaN", "INF", "s"} {
		if got := parseGravatarNumber(key); got.kind != 0 {
			t.Errorf("%q parsed as numeric: %+v", key, got)
		}
		if got := compareGravatarKeys(key, "9", parseGravatarNumber(key), parseGravatarNumber("9")); got != strings.Compare(key, "9") {
			t.Errorf("%q did not compare bytewise to 9", key)
		}
	}
}

func TestGravatarSortIsDeterministic(t *testing.T) {
	a, err := New(Size(2))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		params map[string]string
		query  string
	}{
		{map[string]string{"1.00": "b", "1.0": "a", "+1": "c", "1000": "d"}, "%2B1=c&1.0=a&1.00=b&1000=d"},
		// 10 < 1a < 9 < 10, so no order satisfies every comparison.
		{map[string]string{"10": "a", "1a": "b", "9": "c"}, "10=a&1a=b&9=c"},
	} {
		for range 64 {
			if _, got, _ := strings.Cut(a.Gravatar(tc.params), "?"); got != tc.query+"&s=2" {
				t.Fatalf("Gravatar query = %q, want %q plus s=2", got, tc.query)
			}
			if _, got, _ := strings.Cut(a.GravatarWithoutSize(tc.params), "?"); got != tc.query {
				t.Fatalf("GravatarWithoutSize query = %q, want %q", got, tc.query)
			}
		}
	}
}

func TestGravatarLimitsApplyToExplicitSize(t *testing.T) {
	a := Avatar{}
	for _, params := range []map[string]string{
		{"s": strings.Repeat("9", MaxGravatarQueryBytes-1)},
		gravatarKeys(MaxGravatarParams),
		gravatarKeys(MaxGravatarInputKeys),
	} {
		if _, ok := params["s"]; !ok {
			params["s"] = "9"
		}
		if strings.Contains(a.GravatarWithoutSize(params), "s=") {
			t.Error("GravatarWithoutSize emitted s past a query limit")
		}
	}
	if got := a.GravatarWithoutSize(map[string]string{"s": "9"}); !strings.HasSuffix(got, "?s=9") {
		t.Errorf("an explicit size inside the limits was not emitted: %s", got)
	}
}
