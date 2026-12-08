package laravelavatar_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
	"github.com/bowerbird-si/laravel-go-avatar/laravelavatar"
	"go.laravel.com/web"
)

// etagCases are the If-None-Match field lines and whether they match the
// response's ETag. "%s" in a line is the ETag, quoted; nil is an absent field.
var etagCases = []struct {
	name  string
	lines []string
	match bool
}{
	{"absent", nil, false},
	{"empty", []string{""}, false},
	{"star", []string{"*"}, true},
	{"star with spaces", []string{" \t*\t "}, true},
	{"star after tag", []string{`"other", *`}, false},
	{"star before tag", []string{`*, "x"`}, false},
	{"star then tag", []string{"* %s"}, false},
	{"first", []string{"%s"}, true},
	{"middle", []string{`"other", %s, "third"`}, true},
	{"last", []string{`"other", "third", %s`}, true},
	{"weak request", []string{`"other", W/%s`}, true},
	{"weak with spaces", []string{"W/ %s"}, false},
	{"lowercase weak", []string{`w/%s`}, false},
	{"comma in tag", []string{`"a,b", %s`}, true},
	{"a space inside a tag", []string{`" a b ", %s`}, false}, // not an entity-tag byte
	{"other tag", []string{`"other"`}, false},
	{"empty tag", []string{`""`}, false},
	{"empty tag before a match", []string{`"", %s`}, true},
	{"delete byte inside a tag", []string{"\"a\x7fb\", %s"}, false},
	{"high byte inside a tag", []string{"\"a\xffb\", %s"}, true},
	{"star with a form feed", []string{"\f*"}, false},
	{"no comma", []string{`%s "x"`}, false},
	{"no comma before", []string{`"x" %s`}, false},
	{"unterminated after match", []string{`%s, "x`}, false},
	{"text before first quote", []string{`x, %s`}, false},
	{"text after quotes", []string{`%s x`}, false},
	{"empty elements before", []string{`,, %s`}, true},
	{"empty elements between", []string{`"x",,, %s`}, true},
	{"empty elements after", []string{`%s, ,`}, true},
	{"empty elements with spaces", []string{` , %s , `}, true},
	{"only commas", []string{`,,`}, false},
	{"only whitespace", []string{" \t "}, false},
	{"second line", []string{`"other"`, `%s`}, true},
	{"second line after comma", []string{`"other",`, `%s`}, true},
	{"first line", []string{`%s`, `"other"`}, true},
	{"empty line between", []string{`%s`, ``, `W/"other"`}, true},
	{"malformed second line", []string{`%s`, `"other`}, false},
	{"17 lines", make([]string, 17), false},
	{"4097 bytes", []string{`"` + strings.Repeat("a", 4094) + `"`}, false},
	// The ETag is 66 bytes: a quoted SHA-256.
	{"4096 bytes", []string{`"` + strings.Repeat("a", 4096-4-66) + `", `, `%s`}, true},
}

// etagLines replaces "%s" in each line with the quoted etag.
func etagLines(lines []string, etag string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = strings.ReplaceAll(line, "%s", etag)
	}
	return out
}

// frozen is the avatar's Last-Modified, which If-Modified-Since is compared with.
var frozen = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

// conditional sends a GET with the If-None-Match lines, none when lines is
// nil, and an If-Modified-Since header when since is not empty.
func conditional(t *testing.T, ctx context.Context, a avatar.Avatar, lines []string, since string) *web.Response {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/avatar.png", nil)
	for _, line := range lines {
		r.Header.Add("If-None-Match", line)
	}
	if since != "" {
		r.Header.Set("If-Modified-Since", since)
	}
	res, err := laravelavatar.NotModified(&web.Request{Request: r.WithContext(ctx)}, a, avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestETagMatches(t *testing.T) {
	for _, tc := range etagCases {
		t.Run(tc.name, func(t *testing.T) {
			app := newApp(t, nil, laravelavatar.WithClock(func() time.Time { return frozen }))
			ctx := app.Context()
			a := create(ctx, "Jane Doe")
			res, err := laravelavatar.ResponseFor(ctx, a, avatar.PNGFormat)
			if err != nil {
				t.Fatal(err)
			}
			etag := res.Header.Get("ETag")
			lines := etagLines(tc.lines, etag)
			want := http.StatusOK
			if tc.match {
				want = http.StatusNotModified
			}
			got := conditional(t, ctx, a, lines, "")
			if got.Status != want {
				t.Fatalf("If-None-Match %q: status %d, want %d", lines, got.Status, want)
			}
			if want == http.StatusNotModified && (len(got.Body) != 0 || got.Header.Get("Content-Type") != "" || got.Header.Get("ETag") != etag) {
				t.Errorf("304 with body %q, Content-Type %q, ETag %q, want %s", got.Body, got.Header.Get("Content-Type"), got.Header.Get("ETag"), etag)
			}
		})
	}
}

func TestETagPresenceIgnoresIfModifiedSince(t *testing.T) {
	for _, tc := range etagCases {
		t.Run(tc.name, func(t *testing.T) {
			app := newApp(t, nil, laravelavatar.WithClock(func() time.Time { return frozen }))
			ctx := app.Context()
			a := create(ctx, "Jane Doe")
			res, err := laravelavatar.ResponseFor(ctx, a, avatar.PNGFormat)
			if err != nil {
				t.Fatal(err)
			}
			lines := etagLines(tc.lines, res.Header.Get("ETag"))
			since := frozen.Format(http.TimeFormat)
			want := http.StatusOK
			if tc.match || tc.lines == nil {
				// The field is absent: If-Modified-Since decides, as before.
				want = http.StatusNotModified
			}
			got := conditional(t, ctx, a, lines, since)
			if got.Status != want {
				t.Fatalf("If-None-Match %q: status %d, want %d", lines, got.Status, want)
			}
		})
	}
}
