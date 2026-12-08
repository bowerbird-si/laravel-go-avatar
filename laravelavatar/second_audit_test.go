package laravelavatar_test

import (
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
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
	header, pixels, ok := splitPNG(raw)
	if !ok {
		t.Fatal("the rendered file is not IHDR, IDAT, IEND")
	}
	plain, err := inflate(pixels)
	if err != nil {
		t.Fatal(err)
	}
	badFilter := append([]byte(nil), plain...)
	badFilter[0] = 5
	// The smallest file the encoder writes: one RGB pixel, four inflated
	// bytes, with the same bad filter byte.
	small := image.NewRGBA(image.Rect(0, 0, 1, 1))
	small.Set(0, 0, color.RGBA{R: 0x80, G: 0x40, B: 0xc0, A: 0xff})
	var buf strings.Builder
	if err := png.Encode(&buf, small); err != nil {
		t.Fatal(err)
	}
	smallHeader, smallPixels, ok := splitPNG([]byte(buf.String()))
	smallPlain, err := inflate(smallPixels)
	if !ok || smallHeader[9] != 2 || smallHeader[12] != 0 || len(smallPlain) != 4 {
		t.Fatalf("png.Encode did not write a 1x1 RGB PNG: %v %v", ok, err)
	}
	secondStream, err := deflate(nil)
	if err != nil {
		t.Fatal(err)
	}
	ihdr, iend := pngChunk("IHDR", header), pngChunk("IEND", nil)
	// Every case starts with the signature, so each is refused by the rule it
	// names and not by that first check.
	signed := func(chunks ...[]byte) []byte {
		return concat([]byte("\x89PNG\r\n\x1a\n"), concat(chunks...))
	}
	overlong := signed(ihdr, pngChunk("IDAT", pixels), iend)
	binary.BigEndian.PutUint32(overlong[8:], 0xffffffff)
	type fileCase struct {
		name string
		file []byte
		pass bool
	}
	split := assemblePNG(header, pixels, 2)
	cases := []fileCase{
		{"filter byte 5 on the first row", assemblePNG(header, mustDeflate(t, badFilter), 1), false},
		{"tEXt before IDAT", signed(ihdr, pngChunk("tEXt", []byte("Comment\x00hi")), pngChunk("IDAT", pixels), iend), false},
		{"a second zlib stream in IDAT", signed(ihdr, pngChunk("IDAT", concat(pixels, secondStream)), iend), false},
		{"bytes after the zlib stream in IDAT", signed(ihdr, pngChunk("IDAT", concat(pixels, []byte{0})), iend), false},
		{"no IDAT", signed(ihdr, iend), false},
		{"a byte after IEND", concat(raw, []byte{0}), false},
		{"one byte short", assemblePNG(header, mustDeflate(t, plain[:len(plain)-1]), 1), false},
		{"one byte long", assemblePNG(header, mustDeflate(t, concat(plain, []byte{0})), 1), false},
		{"chunk length 0xFFFFFFFF", overlong, false},
		{"1x1 RGB, filter byte 5", assemblePNG(smallHeader, mustDeflate(t, concat([]byte{5}, smallPlain[1:])), 1), false},
		// An empty IDAT chunk is valid PNG, and a file can end in one.
		{"an empty IDAT before the data", signed(ihdr, pngChunk("IDAT", nil), pngChunk("IDAT", pixels), iend), true},
		{"a stream cut short, then an empty IDAT", signed(ihdr, pngChunk("IDAT", pixels[:len(pixels)/2]), pngChunk("IDAT", nil), iend), false},
		// The same PNG, its IDAT split in two, is served.
		{"IDAT split in two", split, true},
	}
	for _, c := range cases {
		if !c.pass && string(c.file) == string(raw) {
			t.Fatalf("%s: the case equals the rendered file", c.name)
		}
	}

	key := "avatar_" + a.CacheKey()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stored := prefix + base64.StdEncoding.EncodeToString(c.file)
			if err := cache.From(ctx).Put(ctx, key, stored, time.Hour); err != nil {
				t.Fatal(err)
			}
			got, err := laravelavatar.Base64(ctx, a)
			if err != nil {
				t.Fatal(err)
			}
			// A served entry comes back as stored; a refused one is rendered
			// again, returned as rendered and replaced in the cache.
			served := got == stored
			if served != c.pass {
				t.Errorf("intactPNG = %v for this file", served)
			}
			after, found, err := cache.Get[string](ctx, key)
			if err != nil || !found || after != got {
				t.Errorf("the cache holds another value than was served: found=%v err=%v", found, err)
			}
		})
	}
	// The untouched file passes as well: a hit and a miss look alike for it,
	// so its proof is the split twin, the same pixels in two IDAT chunks,
	// served as stored.
}

// mustDeflate is the zlib stream of b, as the encoder writes it.
func mustDeflate(t *testing.T, b []byte) []byte {
	t.Helper()
	out, err := deflate(b)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// deflate compresses b as one zlib stream.
func deflate(b []byte) ([]byte, error) {
	var buf strings.Builder
	w := zlib.NewWriter(&buf)
	if _, err := w.Write(b); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return []byte(buf.String()), nil
}

// inflate reads a zlib stream to its end.
func inflate(b []byte) ([]byte, error) {
	r, err := zlib.NewReader(strings.NewReader(string(b)))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// pngChunk is a chunk of kind with body, its length and CRC written.
func pngChunk(kind string, body []byte) []byte {
	out := make([]byte, 12+len(body))
	binary.BigEndian.PutUint32(out, uint32(len(body)))
	copy(out[4:], kind)
	copy(out[8:], body)
	binary.BigEndian.PutUint32(out[8+len(body):], crc32.ChecksumIEEE(out[4:8+len(body)]))
	return out
}

// assemblePNG is a file of header, IDAT chunks that hold stream cut into
// parts pieces of about the same size, and IEND.
func assemblePNG(header, stream []byte, parts int) []byte {
	out := append([]byte(nil), "\x89PNG\r\n\x1a\n"...)
	out = append(out, pngChunk("IHDR", header)...)
	size := (len(stream) + parts - 1) / parts
	for d := stream; len(d) > 0; {
		n := min(size, len(d))
		out = append(out, pngChunk("IDAT", d[:n])...)
		d = d[n:]
	}
	return append(out, pngChunk("IEND", nil)...)
}

// splitPNG returns the IHDR body and the image data of a file of IHDR, one
// IDAT and IEND.
func splitPNG(file []byte) (header, pixels []byte, ok bool) {
	if !strings.HasPrefix(string(file), "\x89PNG\r\n\x1a\n") {
		return nil, nil, false
	}
	d := file[8:]
	var bodies [][]byte
	var kinds []string
	for len(d) >= 12 {
		length := int(binary.BigEndian.Uint32(d))
		if length > len(d)-12 {
			return nil, nil, false
		}
		kinds, bodies = append(kinds, string(d[4:8])), append(bodies, d[8:8+length])
		d = d[12+length:]
	}
	if len(kinds) != 3 || kinds[0] != "IHDR" || kinds[1] != "IDAT" || kinds[2] != "IEND" || len(bodies[0]) != 13 {
		return nil, nil, false
	}
	return bodies[0], bodies[1], true
}

// concat joins its arguments.
func concat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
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
	app.writeFile(t, "exports/0123456789abcdef_medium.png", []byte("old"), now.Add(-48*time.Hour))
	app.writeFile(t, "avatars/kept_0123456789abcdef.png", []byte("kept"), now.Add(-48*time.Hour))

	removed, err := store.CleanupAge(ctx, 24*time.Hour)
	if err != nil || strings.Join(removed, ",") != "exports/0123456789abcdef_medium.png" {
		t.Fatalf("CleanupAge removed %q, %v", removed, err)
	}
	stats, err := store.Stats(ctx)
	if err != nil || stats.Files != 1 {
		t.Errorf("Stats counts the storage directory: %+v %v", stats, err)
	}
	report, err := store.Cleanup(ctx)
	if err != nil || strings.Join(report.Old, ",") != "avatars/kept_0123456789abcdef.png" {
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
