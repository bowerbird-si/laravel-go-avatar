package laravelavatar

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	_ "image/png"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/bowerbird-si/laravel-go-avatar"
)

// storageNamePattern is what [storageName] may produce: one path segment of
// letters, digits, "-" and "_", at most 100 bytes long.
var storageNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{0,100}$`)

// FuzzStorageName checks the storage file name: whatever the name, the part
// before the content hash can neither leave the storage directory nor form a
// hidden or empty file name once the hash is appended.
func FuzzStorageName(f *testing.F) {
	for _, seed := range []string{
		"John Doe", "../../etc/passwd", "..", ".", "", "a\x00b", "\xff", "ünïcödé", ".hidden",
		strings.Repeat("a", 150), "a/b\\c", "CON", " x ",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		got := storageName(name)
		if !storageNamePattern.MatchString(got) {
			t.Fatalf("storageName(%q) = %q", name, got)
		}
	})
}

// FuzzStorageDirectory checks the directory setting the cleanup follows: a
// directory it accepts is a clean relative path, and a file joined under it
// stays inside it.
func FuzzStorageDirectory(f *testing.F) {
	for _, seed := range []string{"avatars", "hd/avatars", "", ".", "..", "/etc", "a/../b", "a//b", "a\\b", "a/./b", "\x7f"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, dir string) {
		if err := validDirectory(dir, "directory"); err != nil {
			if !errors.Is(err, avatar.ErrInvalidOption) {
				t.Fatalf("validDirectory(%q): %v", dir, err)
			}
			return
		}
		if path.Clean(dir) != dir || path.IsAbs(dir) || strings.HasSuffix(dir, "/") {
			t.Fatalf("validDirectory accepts %q, which is not a clean relative path", dir)
		}
		if joined := path.Join(dir, "file.png"); !strings.HasPrefix(joined, dir+"/") {
			t.Fatalf("%q joins to %q", dir, joined)
		}
	})
}

// FuzzCachedPNG checks the cache's own decoder, with the standard library's
// full PNG decoder as the oracle. Whatever bytes an entry holds, it never
// panics. An entry it accepts decodes, with all its pixels. An entry of the
// encoder's layout that decodes, within the bounds, is accepted; and one over
// the size bound is refused before it is decoded.
func FuzzCachedPNG(f *testing.F) {
	a, err := avatar.New(avatar.Dimension(8, 8), avatar.FontSize(4))
	if err != nil {
		f.Fatal(err)
	}
	if a, err = a.Create("JD"); err != nil {
		f.Fatal(err)
	}
	whole, err := a.PNG()
	if err != nil {
		f.Fatal(err)
	}
	f.Add([]byte("\x89PNG\r\n\x1a\n"))
	f.Add([]byte("not a png"))
	f.Add(whole)
	f.Add(whole[:len(whole)/2])
	f.Add(whole[:len(whole)-5])
	f.Add(damagedPixelData(whole))
	f.Fuzz(func(t *testing.T, data []byte) {
		s := pngDataURIPrefix + base64.StdEncoding.EncodeToString(data)
		raw, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		var c cachedPNG
		decodeErr := c.UnmarshalJSON(raw)
		if accepted := decodeErr == nil; accepted != validPNGDataURI(s) {
			t.Fatalf("the decoder accepts %v, the check %v: %v", accepted, !accepted, decodeErr)
		}
		img, format, err := image.Decode(bytes.NewReader(data))
		decodes := err == nil && format == "png"
		if decodeErr == nil {
			if !decodes || c.value != s {
				t.Fatalf("an accepted entry does not decode with all its pixels: %v", err)
			}
			b := img.Bounds()
			if b.Dx() < 1 || b.Dy() < 1 || b.Dx() > avatar.MaxDimension || b.Dy() > avatar.MaxDimension || b.Dx()*b.Dy() > avatar.MaxPixels {
				t.Fatalf("an accepted entry is not a bounded PNG: %v", b)
			}
			return
		}
		// Refused: right if the image does not decode, is not of the encoder's
		// layout, or is over the size bound; wrong otherwise.
		if len(s) > avatar.MaxCachedDataURIBytes || !decodes || !encoderLayout(data) {
			return
		}
		t.Fatalf("a decodable image of the encoder's layout was refused: %v", decodeErr)
	})
}

// encoderLayout reports whether data starts as the PNG the encoder writes:
// 8-bit RGB or RGBA, not interlaced.
func encoderLayout(data []byte) bool {
	return len(data) >= 29 && bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) &&
		data[24] == 8 && (data[25] == 2 || data[25] == 6) && data[28] == 0
}

// damagedPixelData changes one byte in the middle of the pixel stream and
// mends the chunk's CRC, so the file looks whole but does not decode.
func damagedPixelData(png []byte) []byte {
	out, ok := damagePixels(png)
	if !ok {
		return png[:len(png)-12] // a file without IEND is refused too
	}
	return out
}

// damagePixels changes one byte in the middle of the last IDAT chunk and mends
// the chunk's CRC. It reports false when the file has no image data.
func damagePixels(png []byte) ([]byte, bool) {
	out := append([]byte(nil), png...)
	start, length := -1, 0
	for d := out[8:]; len(d) >= 12; d = d[12+length:] {
		length = int(binary.BigEndian.Uint32(d))
		if length > len(d)-12 {
			return out, false
		}
		switch string(d[4:8]) {
		case "IDAT":
			start = len(out) - len(d)
		case "IEND":
			if start < 0 || length != 0 {
				return out, false
			}
			out[start+8+length/2] ^= 0x5a
			binary.BigEndian.PutUint32(out[start+8+length:], crc32.ChecksumIEEE(out[start+4:start+8+length]))
			return out, true
		}
	}
	return out, false
}
