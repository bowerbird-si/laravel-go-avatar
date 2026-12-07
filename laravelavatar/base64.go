package laravelavatar

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"strings"

	"github.com/bowerbird-si/laravel-go-avatar"
	"go.laravel.com"
)

const pngDataURIPrefix = "data:image/png;base64,"

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// Base64 returns the avatar as a PNG data URI, PHP's Avatar::toBase64(): the
// application's cache serves a hit, and a miss is rendered and stored for the
// configured lifetime. A cached value that is not a PNG data URI counts as a
// miss, so an entry written by an older release or damaged is replaced. A
// failed cache write is reported, and the rendered avatar is still returned.
//
// The package must be installed on ctx's application.
func Base64(ctx context.Context, a avatar.Avatar) (string, error) {
	s := serviceOf(ctx)
	if !s.settings.cacheOn || s.settings.cacheTTL <= 0 {
		var out string
		err := s.render(ctx, func() (err error) {
			out, err = a.Base64()
			return err
		})
		return out, err
	}
	c, err := s.cache(ctx)
	if err != nil {
		return "", err
	}
	key := s.settings.cachePrefix + a.CacheKey()
	value, err := c.Remember(ctx, key, s.settings.cacheTTL, func(ctx context.Context) (cachedPNG, error) {
		var out string
		err := s.render(ctx, func() (err error) {
			out, err = a.Base64()
			return err
		})
		return cachedPNG{out}, err
	})
	if err != nil && value.value == "" {
		return "", err
	}
	if err != nil {
		laravel.Report(ctx, err)
	}
	return value.value, nil
}

// cachedPNG is a PNG data URI as the cache stores it. One that is not a PNG
// data URI of at most [avatar.MaxCachedDataURIBytes] bytes, or whose PNG is
// truncated or damaged, fails to decode, which makes the cache treat the
// entry as missing.
type cachedPNG struct {
	value string
}

func (c *cachedPNG) UnmarshalJSON(data []byte) error {
	// The bound comes before anything is allocated from the entry.
	if len(data) > avatar.MaxCachedDataURIBytes+len(pngDataURIPrefix)+2 {
		return errors.New("avatar: the cached value is longer than a cached avatar can be")
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("avatar: the cached value is not a string: %w", err)
	}
	if !validPNGDataURI(s) {
		return errors.New("avatar: the cached value is not a PNG data URI")
	}
	c.value = s
	return nil
}

func (c cachedPNG) MarshalJSON() ([]byte, error) {
	return json.Marshal(c.value)
}

// validPNGDataURI reports whether s is a data URI that Base64 produced: the
// PNG prefix, base64 of an intact PNG no larger than an avatar, within the
// size bound.
func validPNGDataURI(s string) bool {
	if !strings.HasPrefix(s, pngDataURIPrefix) || len(s) > avatar.MaxCachedDataURIBytes {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, pngDataURIPrefix))
	return err == nil && intactPNG(raw)
}

// intactPNG reports whether raw is a complete PNG file: every chunk is well
// formed and has its CRC, the first is an IHDR with a size the renderer can
// produce, and the last is IEND. The pixels are not decoded.
func intactPNG(raw []byte) bool {
	if !bytes.HasPrefix(raw, pngSignature) {
		return false
	}
	d := raw[len(pngSignature):]
	for chunks := 0; ; chunks++ {
		if len(d) < 12 {
			return false // no IEND
		}
		length := binary.BigEndian.Uint32(d)
		if uint64(length) > uint64(len(d)-12) {
			return false
		}
		if crc32.ChecksumIEEE(d[4:8+length]) != binary.BigEndian.Uint32(d[8+length:]) {
			return false
		}
		switch kind := string(d[4:8]); {
		case chunks == 0 && (kind != "IHDR" || length != 13):
			return false
		case kind == "IHDR":
			width, height := binary.BigEndian.Uint32(d[8:12]), binary.BigEndian.Uint32(d[12:16])
			if width == 0 || height == 0 || width > avatar.MaxDimension || height > avatar.MaxDimension || uint64(width)*uint64(height) > avatar.MaxPixels {
				return false
			}
		case kind == "IEND":
			return length == 0 && len(d) == 12
		}
		d = d[12+length:]
	}
}
