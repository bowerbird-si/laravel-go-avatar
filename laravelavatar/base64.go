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
// writes, and one that decodes: the signature; then IHDR of 13 bytes, one or
// more IDAT and IEND, in that order, each well formed with its CRC and no
// other chunk and no byte after IEND; a size the renderer can produce, 8-bit
// RGB or RGBA without interlacing; and one zlib stream over the IDAT bodies
// that inflates to exactly the bytes the image needs, each row behind a
// filter byte of 0 to 4, with no compressed byte after it. The inflate reads
// one row at a time and stops at that size, so a crafted entry cannot make
// it run long or allocate much.
func intactPNG(raw []byte) bool {
	if !bytes.HasPrefix(raw, pngSignature) {
		return false
	}
	d := raw[len(pngSignature):]
	var header bool
	var idat []byte // from the first IDAT chunk up to IEND
	var compressed, rowSize, height int
	for len(d) >= 12 {
		// The length is compared unsigned before any of it becomes an int,
		// so a value above the address space is refused, not wrapped.
		length := binary.BigEndian.Uint32(d)
		if uint64(length) > uint64(len(d)-12) {
			return false // a chunk cut short
		}
		body := d[8 : 8+length]
		if crc32.ChecksumIEEE(d[4:8+length]) != binary.BigEndian.Uint32(d[8+length:]) {
			return false
		}
		switch string(d[4:8]) {
		case "IHDR":
			if header || length != 13 {
				return false // not first, or repeated
			}
			width, h := int(binary.BigEndian.Uint32(body[0:4])), int(binary.BigEndian.Uint32(body[4:8]))
			if width < 1 || h < 1 || width > avatar.MaxDimension || h > avatar.MaxDimension || uint64(width)*uint64(h) > avatar.MaxPixels {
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
			header, height, rowSize = true, h, 1+width*channels
		case "IDAT":
			if !header {
				return false // before IHDR
			}
			if idat == nil {
				idat = d
			}
			compressed += int(length)
		case "IEND":
			if length != 0 || len(d) != 12 || idat == nil {
				return false // not last, or no image data
			}
			return inflatesToImage(idat[:len(idat)-len(d)], compressed, rowSize, height)
		default:
			return false // a chunk the encoder never writes
		}
		d = d[12+length:]
	}
	return false // no IEND
}

// inflatesToImage reports whether the IDAT chunks in idat hold exactly one
// zlib stream that inflates to height rows of rowSize bytes, each starting
// with a filter byte of 0 to 4, and nothing after it. compressed is the
// total size of the IDAT bodies.
func inflatesToImage(idat []byte, compressed, rowSize, height int) bool {
	source := &idatSource{d: idat, rest: compressed}
	reader, err := zlib.NewReader(source)
	if err != nil {
		return false
	}
	defer reader.Close()
	rows := io.LimitReader(reader, int64(rowSize)*int64(height))
	row := make([]byte, rowSize)
	for range height {
		if _, err := io.ReadFull(rows, row); err != nil || row[0] > 4 {
			return false // a row cut short, or an unknown filter
		}
	}
	// The image is read. The stream itself must end here, read from the zlib
	// reader and not through the limit, which would answer EOF on its own:
	// only this end proves the checksum, and a stream with more data gives a
	// byte here.
	var extra [1]byte
	if n, err := reader.Read(extra[:]); n != 0 || err != io.EOF {
		return false
	}
	return source.rest == 0
}

// idatSource reads the bodies of the consecutive IDAT chunks in d as one
// stream, skipping each chunk's type and CRC, and its empty chunks. It hands
// out one byte per Read, so the zlib reader takes the stream byte by byte,
// and rest, the bytes not yet taken, is what follows the stream once the
// reader has reached its end.
type idatSource struct {
	d    []byte
	body int // bytes left in the chunk being read
	rest int
}

// Read hands out one byte of the current chunk's body, moves on to the next
// chunk when the body is used up, and reports EOF once no chunk is left. It
// reads no further than the body it is in: a chunk cut short ends the stream.
func (s *idatSource) Read(p []byte) (int, error) {
	for s.body == 0 {
		if len(s.d) < 12 {
			return 0, io.EOF
		}
		s.body = int(binary.BigEndian.Uint32(s.d))
		s.d = s.d[8:]
		if s.body == 0 {
			s.d = s.d[4:] // an empty chunk: nothing but its CRC
		}
	}
	if len(p) == 0 || len(s.d) < s.body+4 {
		return 0, io.EOF
	}
	n := copy(p[:1], s.d)
	s.d, s.body, s.rest = s.d[n:], s.body-n, s.rest-n
	if s.body == 0 {
		s.d = s.d[4:]
	}
	return n, nil
}
