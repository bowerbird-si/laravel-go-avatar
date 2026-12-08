package laravelavatar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
	"go.laravel.com/web"
)

// ResponseOption tunes one HTTP response; see [PublicCache], [LastModified]
// and [EncodeOptions].
type ResponseOption func(*responseSettings) error

type responseSettings struct {
	public       bool
	maxAge       time.Duration
	lastModified *time.Time
	encode       []avatar.EncodeOption
}

// year is PHP's Cache-Control max-age on HD avatar responses.
const year = 365 * 24 * time.Hour

// PublicCache lets shared caches and CDNs store the response for maxAge, with
// Cache-Control "public". Without it, a response follows the package's
// default, private and not stored unless [WithPublicResponses] is set.
func PublicCache(maxAge time.Duration) ResponseOption {
	return func(s *responseSettings) error {
		if maxAge < time.Second {
			return errors.New("avatar: a public cache lifetime must be at least a second")
		}
		s.public, s.maxAge = true, maxAge
		return nil
	}
}

// LastModified sets the Last-Modified header. The default is now.
func LastModified(t time.Time) ResponseOption {
	return func(s *responseSettings) error {
		s.lastModified = &t
		return nil
	}
}

// EncodeOptions are the avatar's encode options, such as [avatar.Quality] or
// [avatar.WithWatermark]. They come after the package's own JPEG quality
// ([WithQuality]), so a Quality option here replaces it.
func EncodeOptions(opts ...avatar.EncodeOption) ResponseOption {
	return func(s *responseSettings) error {
		s.encode = append(s.encode, opts...)
		return nil
	}
}

// Response returns an HTTP response with the avatar for name in format,
// PHP's HDAvatarResponse::toResponse, which fails on Intervention Image 4.
// Here every format works. The headers are Content-Type, Cache-Control,
// Last-Modified and ETag, a strong quoted SHA-256 of the body. By default the
// response is "private, no-store", because an avatar can identify a user:
// [WithPublicResponses] or [PublicCache] adds PHP's year of public caching and
// an Expires header.
func Response(ctx context.Context, name string, format avatar.Format, opts ...avatar.Option) (*web.Response, error) {
	a, err := From(ctx).Create(name)
	if err != nil {
		return nil, err
	}
	a, err = a.With(opts...)
	if err != nil {
		return nil, err
	}
	return ResponseFor(ctx, a, format)
}

// ResponseFor is [Response] for an avatar that exists already.
func ResponseFor(ctx context.Context, a avatar.Avatar, format avatar.Format, opts ...ResponseOption) (*web.Response, error) {
	return response(ctx, a, format, opts)
}

// NotModified answers a conditional request the way a Laravel application
// does with Symfony's Response::isNotModified. For a GET or HEAD request whose
// If-None-Match lists the response's ETag (weak comparison, or "*"), it returns
// a 304 with that ETag and no body. Without an If-None-Match field, an
// If-Modified-Since at or after Last-Modified does the same. Otherwise it
// returns the full response.
func NotModified(r *web.Request, a avatar.Avatar, format avatar.Format, opts ...ResponseOption) (*web.Response, error) {
	res, err := response(r.Context(), a, format, opts)
	if err != nil {
		return nil, err
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return res, nil
	}
	notModified := false
	if values := r.Header.Values("If-None-Match"); len(values) > 0 {
		// RFC 9110 section 13.1.3: If-Modified-Since is ignored whenever
		// If-None-Match is present, even when it has no content.
		notModified = etagMatches(values, res.Header.Get("ETag"))
	} else if dates := r.Header.Values("If-Modified-Since"); len(dates) == 1 && len(dates[0]) <= maxHTTPDateBytes {
		// One field line of a bounded length: an HTTP date is 29 bytes, and
		// RFC 9110 section 13.1.3 has a field with more members ignored.
		if modifiedAt, err := http.ParseTime(dates[0]); err == nil {
			if lastModified, err := http.ParseTime(res.Header.Get("Last-Modified")); err == nil {
				notModified = !modifiedAt.Before(lastModified)
			}
		}
	}
	if notModified {
		res.Body = nil
		res.Status = http.StatusNotModified
		res.Header.Del("Content-Type")
	}
	return res, nil
}

func response(ctx context.Context, a avatar.Avatar, format avatar.Format, opts []ResponseOption) (*web.Response, error) {
	s := serviceOf(ctx)
	set := responseSettings{
		public: s.settings.public,
		maxAge: year,
		encode: []avatar.EncodeOption{avatar.Quality(s.settings.quality[avatar.JPEGFormat])},
	}
	for _, opt := range opts {
		if opt == nil {
			return nil, errors.New("avatar: nil response option")
		}
		if err := opt(&set); err != nil {
			return nil, err
		}
	}

	var body []byte
	err := s.render(ctx, func() (err error) {
		body, err = a.Encode(format, set.encode...)
		return err
	})
	if err != nil {
		return nil, err
	}
	now := s.settings.clock()
	lastModified := now
	if set.lastModified != nil {
		lastModified = *set.lastModified
	}
	return newResponse(now, lastModified, set, format, body), nil
}

// newResponse builds the response. now is the time it is sent, which sets a
// public Expires; lastModified is the avatar's date, which sets Last-Modified.
func newResponse(now, lastModified time.Time, set responseSettings, format avatar.Format, body []byte) *web.Response {
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	header := http.Header{}
	header.Set("Content-Type", format.ContentType())
	if set.public {
		header.Set("Cache-Control", "public, max-age="+strconv.Itoa(int(set.maxAge/time.Second)))
		header.Set("Expires", now.Add(set.maxAge).UTC().Format(http.TimeFormat))
	} else {
		header.Set("Cache-Control", "private, no-store")
	}
	header.Set("Last-Modified", lastModified.UTC().Format(http.TimeFormat))
	header.Set("ETag", etag)
	return &web.Response{Status: http.StatusOK, Header: header, Body: body}
}

// Limits on the conditional request headers: an If-None-Match field over
// these makes no match, and an If-Modified-Since field longer than a date is
// not read.
const (
	maxETagLines     = 16
	maxETagBytes     = 4096
	maxHTTPDateBytes = 64
)

// etagMatches reports whether the If-None-Match field lines list etag. The
// comparison is weak, as RFC 9110 defines it: a "W/" prefix is ignored on
// either side. A "*" with nothing but spaces and tabs around it matches
// everything. Otherwise every line must be a well formed list of entity tags
// separated by commas: a tag is a quoted string of entity-tag bytes, and may
// be empty; empty elements are skipped; and a matching tag is refused when
// the rest of the field is malformed.
func etagMatches(lines []string, etag string) bool {
	size := 0
	for _, line := range lines {
		size += len(line)
	}
	if len(lines) > maxETagLines || size > maxETagBytes {
		return false
	}
	if len(lines) == 1 && strings.Trim(lines[0], " \t") == "*" {
		return true
	}
	want := strings.TrimPrefix(etag, "W/")
	matched := false
	for _, line := range lines {
		rest := line
		for {
			// Commas and whitespace before a tag are skipped: empty elements
			// and a line break both take the place of a separator.
			rest = strings.TrimLeft(rest, " \t,")
			if rest == "" {
				break
			}
			quoted := strings.TrimPrefix(rest, "W/")
			if len(quoted) < 2 || quoted[0] != '"' {
				return false
			}
			end := strings.IndexByte(quoted[1:], '"')
			if end < 0 {
				return false // unterminated
			}
			tag := quoted[:end+2]
			if !onlyETagc(tag[1 : len(tag)-1]) {
				return false // a byte no entity tag can hold, such as a space
			}
			if tag == want {
				matched = true
			}
			rest = strings.TrimLeft(quoted[end+2:], " \t")
			if rest == "" {
				break
			}
			if rest[0] != ',' {
				return false
			}
		}
	}
	return matched
}

// onlyETagc reports whether s holds only entity-tag bytes, the etagc of RFC
// 9110: 0x21 and 0x23 to 0x7E, plus the bytes above 0x7F. The quote and the
// whitespace are left out.
func onlyETagc(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c != 0x21 && (c < 0x23 || c > 0x7e) && c < 0x80 {
			return false
		}
	}
	return true
}
