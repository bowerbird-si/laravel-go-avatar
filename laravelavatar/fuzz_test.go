package laravelavatar

import (
	"errors"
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
