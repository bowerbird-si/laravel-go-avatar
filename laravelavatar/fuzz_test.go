package laravelavatar

import (
	"regexp"
	"strings"
	"testing"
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
