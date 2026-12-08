package laravelavatar_test

import (
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
	"github.com/bowerbird-si/laravel-go-avatar/laravelavatar"
	"go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/laraveltest"
	"go.laravel.com/storage"
	"go.laravel.com/web"
)

// The tests in this file are the targeted rechecks for the second release audits.

func TestETagListIsReadAsTags(t *testing.T) {
	frozen := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	app := newApp(t, nil, laravelavatar.WithClock(func() time.Time { return frozen }))
	ctx := app.Context()
	a := create(ctx, "Jane Doe")
	res, err := laravelavatar.ResponseFor(ctx, a, avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	etag := res.Header.Get("ETag")
	for _, tc := range []struct {
		header string
		want   int
	}{
		{`"a,b*c"`, http.StatusOK}, // one opaque tag that holds a comma and an asterisk
		{`"unclosed`, http.StatusOK},
		{`W/"a*", "b"`, http.StatusOK},
		{etag, http.StatusNotModified},
		{`"x", W/` + etag, http.StatusNotModified},
		{etag + `, "other"`, http.StatusNotModified},
		{`*`, http.StatusNotModified},
		{`*, "x"`, http.StatusOK}, // the wildcard must stand alone
	} {
		r := httptest.NewRequest(http.MethodGet, "/avatar.png", nil)
		r.Header.Set("If-None-Match", tc.header)
		got, err := laravelavatar.NotModified(&web.Request{Request: r.WithContext(ctx)}, a, avatar.PNGFormat)
		if err != nil || got.Status != tc.want {
			t.Errorf("If-None-Match %s: status %d, want %d: %v", tc.header, got.Status, tc.want, err)
		}
	}
}

func TestPartialBatchHoldsTheCapAndChecksNamesFirst(t *testing.T) {
	app := newApp(t, nil, laravelavatar.WithMaxBytes(1))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)

	// A name that cannot be an avatar fails the batch before any file is written.
	_, err := store.PutBatch(ctx, []string{"Ann Lee", strings.Repeat("a", avatar.MaxNameBytes+1)}, avatar.PNGFormat)
	if err == nil {
		t.Fatal("a name over the limit was stored")
	}
	if stats, _ := store.Stats(ctx); stats.Files != 0 {
		t.Errorf("the failed batch left %d files", stats.Files)
	}

	// A failure after the first file still runs the cap.
	failing := avatar.InitialsFunc(func(name string, _ avatar.InitialsOptions) string {
		if name == "Bad" {
			return strings.Repeat("x", avatar.MaxInitialsBytes+1)
		}
		return "JD"
	})
	app = newApp(t, nil, laravelavatar.WithMaxBytes(1), laravelavatar.WithAvatar(avatar.Generator(failing)))
	ctx = app.Context()
	store = laravelavatar.Storage(ctx)
	items, err := store.PutBatch(ctx, []string{"Ann Lee", "Bad"}, avatar.PNGFormat)
	if err == nil || items != nil {
		t.Fatalf("the batch stopped by a failing name returned %d items, %v", len(items), err)
	}
	if stats, _ := store.Stats(ctx); stats.Files != 0 {
		t.Errorf("after a batch that stopped halfway the cap did not hold: %d files", stats.Files)
	}
}

func TestSizeListsAreBoundedAndCopied(t *testing.T) {
	many := make([]avatar.ResponsiveSize, avatar.MaxBatchSize+1)
	for i := range many {
		many[i] = avatar.ResponsiveSize{Name: "s" + strings.Repeat("0", 4-len(itoa(i))) + itoa(i), Width: 8, Height: 8, FontSize: 4}
	}
	for _, sizes := range [][]avatar.ResponsiveSize{many, many[:avatar.MaxBatchSize]} {
		_, err := laravel.New(laravel.Options{
			Config:   laraveltest.Config(),
			Packages: []laravel.Package{laravelavatar.New(laravelavatar.WithSizes(sizes...))},
		})
		if len(sizes) > avatar.MaxBatchSize && err == nil {
			t.Errorf("the application booted with %d responsive sizes", len(sizes))
		}
		if len(sizes) == avatar.MaxBatchSize && err != nil {
			t.Errorf("the application refused a list at the limit: %v", err)
		}
	}

	// The package copies the list: a change to the caller's slice does not reach it.
	sizes := []avatar.ResponsiveSize{{Name: "small", Width: 64, Height: 64, FontSize: 24}}
	app := newApp(t, nil, laravelavatar.WithSizes(sizes...))
	sizes[0].Width = avatar.MaxDimension + 1
	key, err := laravelavatar.Storage(app.Context()).CachedKey(app.Context(), create(app.Context(), "Jane Doe"), avatar.PNGFormat, "small")
	if err != nil {
		t.Fatalf("the caller's change reached the package: %v", err)
	}
	data, _ := storage.From(app.Context()).Get(app.Context(), key)
	if cfg, _, err := image.DecodeConfig(strings.NewReader(string(data))); err != nil || cfg.Width != 64 {
		t.Errorf("the exported size is %dx%d: %v", cfg.Width, cfg.Height, err)
	}
}

// itoa writes i in decimal.
func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var digits []byte
	for ; i > 0; i /= 10 {
		digits = append([]byte{byte('0' + i%10)}, digits...)
	}
	return string(digits)
}

func TestCacheRefusesAFileThatDoesNotDecode(t *testing.T) {
	app := newApp(t, nil)
	ctx := app.Context()
	a := create(ctx, "Citra")
	want, err := laravelavatar.Base64(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "data:image/png;base64,"
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(want, prefix))
	if err != nil {
		t.Fatal(err)
	}
	// One byte of the pixel stream changed, and the chunk's CRC mended: the
	// file looks whole and does not inflate.
	damaged, ok := damagePixels(raw)
	if !ok {
		t.Fatal("the rendered file has no image data to damage")
	}
	if _, format, err := image.Decode(strings.NewReader(string(damaged))); err == nil || format != "png" {
		t.Fatalf("the damaged file still decodes, so the test proves nothing: %v", err)
	}
	if err := cache.From(ctx).Put(ctx, "avatar_"+a.CacheKey(), prefix+base64.StdEncoding.EncodeToString(damaged), time.Hour); err != nil {
		t.Fatal(err)
	}
	got, err := laravelavatar.Base64(ctx, a)
	if err != nil || got != want {
		t.Errorf("a file that does not decode was served from the cache: %v", err)
	}
}

// damagePixels changes one byte in the middle of the last IDAT chunk and mends
// the chunk's CRC, so the file looks whole and does not inflate.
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

func TestRasterRequestsAreNotHeldToTheSVGCheck(t *testing.T) {
	app := newApp(t, nil, laravelavatar.WithSizes(avatar.ResponsiveSize{Name: "small", Width: 64, Height: 64, FontSize: 24}))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	family, err := create(ctx, "Jane Doe").With(avatar.FontFamily("Example & Co"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CachedKey(ctx, family, avatar.PNGFormat, "small"); err != nil {
		t.Errorf("a PNG was refused for an SVG-only concern: %v", err)
	}
	if _, err := store.CachedKey(ctx, family, avatar.SVGFormat, "small"); err == nil {
		t.Error("an SVG with an unsafe font family got a location")
	}
	// A batch is checked even when it is empty.
	if _, err := store.BatchExport(ctx, nil, avatar.PNGFormat, "a/b"); err == nil {
		t.Error("an empty batch accepted an invalid size")
	}
}

func TestCleanupAgeAndStatsReadDifferentDirectories(t *testing.T) {
	// PHP's cleanup reads the export directory and its getStorageStats reports
	// it; the Go Stats measures the storage directory, the one the cap holds.
	app := newApp(t, nil, laravelavatar.WithExportDirectory("exports"), laravelavatar.WithMaxAge(24*time.Hour))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	now := time.Now()
	app.writeFile(t, "exports/old.png", []byte("old"), now.Add(-48*time.Hour))
	app.writeFile(t, "avatars/kept.png", []byte("kept"), now.Add(-48*time.Hour))

	removed, err := store.CleanupAge(ctx, 24*time.Hour)
	if err != nil || strings.Join(removed, ",") != "exports/old.png" {
		t.Fatalf("CleanupAge removed %q, %v", removed, err)
	}
	stats, err := store.Stats(ctx)
	if err != nil || stats.Files != 1 {
		t.Errorf("Stats counts the storage directory: %+v %v", stats, err)
	}
	report, err := store.Cleanup(ctx)
	if err != nil || strings.Join(report.Old, ",") != "avatars/kept.png" {
		t.Errorf("Cleanup removed %q from the storage directory: %v", report.Old, err)
	}
}

func TestAdjacentWatermarksAreStoredApart(t *testing.T) {
	app := newApp(t, nil)
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	a := create(ctx, "Jane Doe")
	first, err := avatar.NewWatermark("2026", avatar.WatermarkOpacity(0.5))
	if err != nil {
		t.Fatal(err)
	}
	second, err := avatar.NewWatermark("2026", avatar.WatermarkOpacity(math.Nextafter(0.5, 0)))
	if err != nil {
		t.Fatal(err)
	}
	one, err := store.Put(ctx, a, avatar.PNGFormat, avatar.WithWatermark(first))
	if err != nil {
		t.Fatal(err)
	}
	two, err := store.Put(ctx, a, avatar.PNGFormat, avatar.WithWatermark(second))
	if err != nil || two.Path == one.Path {
		t.Errorf("two watermarks that differ in the last bit share a file: %q and %q, %v", one.Path, two.Path, err)
	}
}
