package laravelavatar

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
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

// intactPNG reports whether raw is a complete PNG file of the kind Base64
// writes, and one that decodes: the signature; chunks that are each well
// formed with their CRC, an IHDR of 13 bytes first, a size the renderer can
// produce, 8-bit RGB or RGBA without interlacing, then image data and nothing
// it but IEND, which is last; and a zlib stream that inflates to exactly the
// bytes the image needs. The inflate is bounded by that size, so a crafted
// entry cannot make it run long or allocate much.
func intactPNG(raw []byte) bool {
	if !bytes.HasPrefix(raw, pngSignature) {
		return false
	}
	d := raw[len(pngSignature):]
	var idat [][]byte
	var rawSize int64
	ended := false
	for len(d) > 0 {
		if len(d) < 12 {
			return false // a chunk cut short, or no IEND
		}
		length := int(binary.BigEndian.Uint32(d))
		if length > len(d)-12 {
			return false
		}
		body := d[8 : 8+length]
		if crc32.ChecksumIEEE(d[4:8+length]) != binary.BigEndian.Uint32(d[8+length:]) {
			return false
		}
		switch kind := string(d[4:8]); kind {
		case "IHDR":
			if length != 13 || len(d) != len(raw)-len(pngSignature) || idat != nil {
				return false // not first, or repeated
			}
			width, height := int(binary.BigEndian.Uint32(body[0:4])), int(binary.BigEndian.Uint32(body[4:8]))
			if width < 1 || height < 1 || width > avatar.MaxDimension || height > avatar.MaxDimension || uint64(width)*uint64(height) > avatar.MaxPixels {
				return false
			}
			channels := 0
			switch body[9] {
			case 2: // RGB, what the encoder writes for a fully opaque image
				channels = 3
			case 6: // RGBA
				channels = 4
			}
			if body[8] != 8 || channels == 0 || body[10] != 0 || body[11] != 0 || body[12] != 0 {
				return false // 8-bit samples, deflate, no filter method, no interlacing
			}
			rawSize = int64(height) * (1 + int64(width)*int64(channels))
		case "IDAT":
			if rawSize == 0 {
				return false // before IHDR
			}
			idat = append(idat, body)
		case "IEND":
			if length != 0 || len(d) != 12 || len(idat) == 0 {
				return false // not last, or no image data
			}
			ended = true
		default:
			if idat != nil || rawSize == 0 {
				return false // between the image data, or before IHDR
			}
		}
		if ended {
			break
		}
		d = d[12+length:]
	}
	if !ended {
		return false
	}
	reader, err := zlib.NewReader(bytes.NewReader(bytes.Join(idat, nil)))
	if err != nil {
		return false
	}
	defer reader.Close()
	// The limit stops a stream with more data than the image holds; a stream
	// with less ends early, and its checksum is only checked at its end.
	n, err := io.Copy(io.Discard, io.LimitReader(reader, rawSize+1))
	return err == nil && n == rawSize
}
