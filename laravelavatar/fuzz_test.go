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

// etagSeeds are the FuzzETagMatches inputs for the ETag "abc"; lines of the
// field are separated by "\n" and the expected answer is true or false.
var etagSeeds = []struct {
	header string
	want   bool
}{
	{"", false}, {"\n", false}, {"*", true}, {" \t*\t ", true},
	{`"other", *`, false}, {`*, "x"`, false}, {"* \"abc\"", false},
	{`"abc"`, true}, {`"other", "abc", "third"`, true}, {`"other", "third", "abc"`, true},
	{`"other", W/"abc"`, true}, {`W/ "abc"`, false}, {`w/"abc"`, false},
	{`"a,b", "abc"`, true}, {`" a b ", "abc"`, false}, {`"other"`, false}, {`""`, false}, {`"", "abc"`, true}, {"\f*", false},
	{`"abc", "x"`, true}, {`"x" "abc"`, false}, {`"abc", "x`, false}, {`x, "abc"`, false}, {`"abc" x`, false},
	{`,, "abc"`, true}, {`"x",,, "abc"`, true}, {`"abc", ,`, true}, {` , "abc" , `, true},
	{`,,`, false}, {" \t ", false},
	{"\"other\"\n\"abc\"", true}, {"\"other\",\n\"abc\"", true}, {"\"abc\"\n\"other\"", true},
	{"\"abc\"\n\nW/\"other\"", true}, {"\"abc\"\n\"other", false},
	{strings.Repeat("\n", 16), false}, {strings.Repeat("\n", 17), false},
	{`"` + strings.Repeat("a", 4094) + `"`, false},
	{`"` + strings.Repeat("a", 4088) + "\"\n\"abc\"", true},
}

// FuzzETagMatches checks the If-None-Match reader, with the field lines
// separated by "\n". Whatever the input it never panics. A list that is not
// well formed never matches, within the size limits a well formed list is
// read as its tags, and a tag sent as the single element matches itself.
func FuzzETagMatches(f *testing.F) {
	for _, seed := range etagSeeds {
		f.Add(seed.header, `"abc"`)
	}
	for _, seed := range []string{"", "\n", "*", `"abc"`, `W/"abc"`, `"abc", `} {
		f.Add(seed, `"abc"`)
		f.Add(seed, `W/"abc"`)
		f.Add(seed, "abc")
	}
	// An entity tag is a quoted string of entity-tag bytes, possibly empty.
	tag := `(?:W/)?"[^\x00-\x20"\x7f]*"`
	valid := regexp.MustCompile(`^[ \t,]*(?:` + tag + `[ \t,]*)*$`)
	single := regexp.MustCompile(`^` + tag + `$`)
	f.Fuzz(func(t *testing.T, header, etag string) {
		lines := strings.Split(header, "\n")
		got := etagMatches(lines, etag)
		wildcard := len(lines) == 1 && strings.Trim(lines[0], " \t") == "*"
		wellFormed := true
		if !wildcard {
			for _, line := range lines {
				wellFormed = wellFormed && valid.MatchString(line)
			}
		}
		if !wellFormed && got {
			t.Fatalf("etagMatches(%q, %q) = true for a malformed field", header, etag)
		}
		// The reader counts the lines' bytes; the separators are the test's own.
		limited := len(lines) > maxETagLines || len(header)-len(lines)+1 > maxETagBytes
		if limited && got {
			t.Fatalf("etagMatches(%q, %q) = true over the limits", header, etag)
		}
		if !limited && len(lines) == 1 && single.MatchString(lines[0]) && single.MatchString(etag) {
			want := strings.TrimPrefix(lines[0], "W/") == strings.TrimPrefix(etag, "W/")
			if got != want {
				t.Fatalf("etagMatches(%q, %q) = %t, want %t", header, etag, got, want)
			}
		}
	})
}

// TestETagSeeds runs the fuzz corpus as a table.
func TestETagSeeds(t *testing.T) {
	for _, seed := range etagSeeds {
		for _, etag := range []string{`"abc"`, `W/"abc"`} {
			if got := etagMatches(strings.Split(seed.header, "\n"), etag); got != seed.want {
				t.Errorf("etagMatches(%q, %s) = %t, want %t", seed.header, etag, got, seed.want)
			}
		}
	}
}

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
// file layout the encoder writes that decodes, within the bounds, is
// accepted; and one over the size bound is refused before it is decoded.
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
	f.Add(splitIDAT(whole, 2))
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

// encoderLayout reports whether data is laid out as the PNG the encoder
// writes: the signature, 8-bit RGB or RGBA without interlacing, then chunks
// of no kind but IHDR first and IEND last.
func encoderLayout(data []byte) bool {
	if len(data) < 33 || !bytes.HasPrefix(data, pngSignature) || data[24] != 8 || (data[25] != 2 && data[25] != 6) || data[28] != 0 {
		return false
	}
	kind := ""
	for d := data[8:]; len(d) >= 12; d = d[12+int(binary.BigEndian.Uint32(d)):] {
		length := binary.BigEndian.Uint32(d)
		if uint64(length) > uint64(len(d)-12) {
			return false
		}
		switch kind = string(d[4:8]); kind {
		case "IHDR", "IDAT", "IEND":
		default:
			return false
		}
	}
	return kind == "IEND"
}

// damagedPixelData changes one byte in the middle of the image data and mends
// the CRC of the chunk that holds it, so the file looks whole but does not
// inflate. A file without IDAT comes back without IEND, which is refused too.
func damagedPixelData(png []byte) []byte {
	if out, ok := damagePixels(png); ok {
		return out
	}
	return png[:len(png)-12]
}

// damagePixels changes one byte in the middle of the first IDAT chunk and
// mends its CRC. It reports false when the file has no IDAT chunk.
func damagePixels(png []byte) ([]byte, bool) {
	out := append([]byte(nil), png...)
	for d := out[8:]; len(d) >= 12; d = d[12+int(binary.BigEndian.Uint32(d)):] {
		length := int(binary.BigEndian.Uint32(d))
		if length > len(d)-12 {
			return out, false
		}
		if string(d[4:8]) == "IDAT" {
			start := len(out) - len(d)
			out[start+8+length/2] ^= 0x5a
			binary.BigEndian.PutUint32(out[start+8+length:], crc32.ChecksumIEEE(out[start+4:start+8+length]))
			return out, true
		}
	}
	return out, false
}

// splitIDAT is png with the image data cut into parts IDAT chunks of about
// the same size.
func splitIDAT(png []byte, parts int) []byte {
	var out []byte
	d := png[8:]
	for ; len(d) >= 12 && string(d[4:8]) != "IDAT"; d = d[12+int(binary.BigEndian.Uint32(d)):] {
		out = append(out, d[:12+int(binary.BigEndian.Uint32(d))]...)
	}
	length := int(binary.BigEndian.Uint32(d))
	body, tail := d[8:8+length], d[12+length:]
	size := (length + parts - 1) / parts
	for len(body) > 0 {
		n := min(size, len(body))
		out = append(out, chunk("IDAT", body[:n])...)
		body = body[n:]
	}
	return append(out, tail...)
}

// chunk is a chunk of kind with body, its length and CRC written.
func chunk(kind string, body []byte) []byte {
	out := make([]byte, 12+len(body))
	binary.BigEndian.PutUint32(out, uint32(len(body)))
	copy(out[4:], kind)
	copy(out[8:], body)
	binary.BigEndian.PutUint32(out[8+len(body):], crc32.ChecksumIEEE(out[4:8+len(body)]))
	return out
}
