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
// a 304 with that ETag and no body. Without If-None-Match, an If-Modified-Since
// at or after Last-Modified does the same. Otherwise it returns the full
// response.
func NotModified(r *web.Request, a avatar.Avatar, format avatar.Format, opts ...ResponseOption) (*web.Response, error) {
	res, err := response(r.Context(), a, format, opts)
	if err != nil {
		return nil, err
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return res, nil
	}
	ifNoneMatch := strings.TrimSpace(strings.Join(r.Header.Values("If-None-Match"), ","))
	notModified := false
	if ifNoneMatch != "" {
		notModified = etagMatches(ifNoneMatch, res.Header.Get("ETag"))
	} else if since := strings.Join(r.Header.Values("If-Modified-Since"), ","); since != "" {
		if modifiedAt, err := http.ParseTime(since); err == nil {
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

// etagMatches reports whether an If-None-Match header lists etag. The
// comparison is weak, as RFC 9110 defines it: a "W/" prefix is ignored on
// either side. The header is read as a list of entity tags, each a quoted
// string in which a comma is just a character; "*" matches only when it
// stands alone.
func etagMatches(header, etag string) bool {
	strong := func(tag string) string { return strings.TrimPrefix(tag, "W/") }
	for rest := strings.TrimSpace(header); rest != ""; {
		if rest == "*" {
			return true
		}
		quoted := strong(rest)
		if len(quoted) == 0 || quoted[0] != '"' {
			return false
		}
		end := strings.IndexByte(quoted[1:], '"')
		if end < 0 {
			return false
		}
		tag := quoted[:end+2]
		if tag == strong(etag) {
			return true
		}
		rest = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(quoted[end+2:]), ","))
	}
	return false
}
