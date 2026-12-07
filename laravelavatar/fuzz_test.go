package laravelavatar

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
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

// FuzzCachedPNG checks the cache's own decoder. Whatever bytes an entry holds,
// it never panics; an entry it accepts is an intact PNG within the size and
// pixel bounds; and one over the size bound is refused before it is decoded.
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
		if decodeErr != nil {
			if len(s) > avatar.MaxCachedDataURIBytes {
				return // refused by the size bound, before anything was decoded
			}
			cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
			if err == nil && format == "png" && cfg.Width <= avatar.MaxDimension && cfg.Height <= avatar.MaxDimension && cfg.Width*cfg.Height <= avatar.MaxPixels && intactPNG(data) {
				t.Fatalf("an intact PNG was refused: %v", decodeErr)
			}
			return
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || format != "png" || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > avatar.MaxDimension || cfg.Height > avatar.MaxDimension || cfg.Width*cfg.Height > avatar.MaxPixels {
			t.Fatalf("an accepted entry is not a bounded PNG: %dx%d %s %v", cfg.Width, cfg.Height, format, err)
		}
		if c.value != s {
			t.Fatalf("the decoded value differs from the entry")
		}
	})
}
