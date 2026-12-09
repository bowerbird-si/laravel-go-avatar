package laravelavatar_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
	"github.com/bowerbird-si/laravel-go-avatar/laravelavatar"
	"go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/storage"
	"go.laravel.com/web"
)

const httpTimeFormat = "Mon, 02 Jan 2006 15:04:05 GMT"

// fixture returns a case of the shared PHP parity fixtures by its id.
func fixture(t *testing.T, suite, id string) (input, expected map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "conformance", suite+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			ID       string         `json:"id"`
			Input    map[string]any `json:"input"`
			Expected map[string]any `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, c := range doc.Cases {
		if c.ID == id {
			return c.Input, c.Expected
		}
	}
	t.Fatalf("no %s fixture with id %s", suite, id)
	return nil, nil
}

type testApp struct {
	*laraveltest.Client
	// root is the default disk's directory.
	root string
}

// newApp boots an application with the package, a default disk "local" that
// serves its files under /storage, a second disk "custom", and routes that
// answer with avatars.
func newApp(t *testing.T, env map[string]string, opts ...laravelavatar.Option) *testApp {
	t.Helper()
	root := t.TempDir()
	options := laravel.Options{
		Packages: []laravel.Package{laravelavatar.New(opts...)},
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Default = "local"
			cfg.Filesystems.Disks = map[string]config.Disk{
				"local":  config.LocalDisk{Root: root, Mount: "/storage", Public: true},
				"custom": config.LocalDisk{Root: filepath.Join(root, "..", "custom"), Mount: "/files", Public: true},
			}
		},
		Routes: laravel.Routes{Web: func(router *routing.Router, _ *config.Config) {
			for _, format := range []avatar.Format{avatar.PNGFormat, avatar.SVGFormat, avatar.JPEGFormat, avatar.WebPFormat} {
				router.Get("/avatar."+format.Extension(), respond(format))
			}
		}},
	}
	with := []laraveltest.Option{}
	if env != nil {
		with = append(with, laraveltest.Env(env))
	}
	return &testApp{Client: laraveltest.New(t, options, with...), root: root}
}

func respond(format avatar.Format) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		res, err := laravelavatar.NotModified(r, create(r.Context(), "Jane Doe"), format)
		if err != nil {
			return web.Fail(err)
		}
		return res
	}
}

func create(ctx context.Context, name string) avatar.Avatar {
	a, err := laravelavatar.From(ctx).Create(name)
	if err != nil {
		panic(err)
	}
	return a
}

func sized(t *testing.T, a avatar.Avatar, opts ...avatar.Option) avatar.Avatar {
	t.Helper()
	a, err := a.With(opts...)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// dimsOf is a data URI's or an image's "widthxheight".
func dimsOf(t *testing.T, data []byte) string {
	t.Helper()
	cfg, _, err := image.DecodeConfig(strings.NewReader(string(data)))
	if err != nil {
		t.Fatalf("decode image: %v", err)
	}
	return dims(cfg.Width, cfg.Height)
}

func dims(w, h int) string { return fmt.Sprintf("%dx%d", w, h) }

// storedDims is the pixel size of a stored file.
func storedDims(t *testing.T, ctx context.Context, st laravelavatar.Stored) string {
	t.Helper()
	data, err := storage.From(ctx).Get(ctx, st.Path)
	if err != nil {
		t.Fatalf("read %s: %v", st.Path, err)
	}
	return dimsOf(t, data)
}

// dataURIDims is the pixel size of the image in a data URI.
func dataURIDims(t *testing.T, uri string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, "data:image/png;base64,"))
	if err != nil {
		t.Fatalf("decode data URI: %v", err)
	}
	return dimsOf(t, raw)
}

// writeFile puts a file on the default disk with a chosen modification time.
func (app *testApp) writeFile(t *testing.T, rel string, content []byte, modified time.Time) {
	t.Helper()
	p := filepath.Join(app.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, modified, modified); err != nil {
		t.Fatal(err)
	}
}

func TestBase64CacheFollowsThePHPScenarios(t *testing.T) {
	t.Run("raster-cache-hit-and-miss", func(t *testing.T) {
		app := newApp(t, nil)
		ctx := app.Context()
		a := sized(t, create(ctx, "Citra"), avatar.Dimension(16, 16))
		_, want := fixture(t, "raster", "raster-cache-hit-and-miss")
		first, err := laravelavatar.Base64(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		second, err := laravelavatar.Base64(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		if first != second || !strings.HasPrefix(first, "data:image/png;base64,") {
			t.Fatal("the second call differs from the first, or is not a PNG data URI")
		}
		if want["value"].(map[string]any)["same_output"] != true {
			t.Fatal("fixture changed")
		}
		cached, found, err := cache.Get[string](ctx, "avatar_"+a.CacheKey())
		if err != nil || !found || cached != first {
			t.Errorf("the cache does not hold the rendered data URI as a string: found=%v err=%v", found, err)
		}
	})

	t.Run("raster-cache-distinct-keys-issue-182", func(t *testing.T) {
		app := newApp(t, nil)
		ctx := app.Context()
		citra := create(ctx, "Citra")
		rama := create(ctx, "Rama")
		for _, a := range []avatar.Avatar{citra, rama} {
			if _, err := laravelavatar.Base64(ctx, a); err != nil {
				t.Fatal(err)
			}
		}
		for _, a := range []avatar.Avatar{citra, rama} {
			if ok, err := cache.Has(ctx, "avatar_"+a.CacheKey()); err != nil || !ok {
				t.Errorf("no entry with the avatar_ prefix for %s: %v", a.Name(), err)
			}
		}
		if citra.CacheKey() == rama.CacheKey() {
			t.Error("two names share one cache key")
		}
	})

	t.Run("raster-cache-incomplete-class-recovery", func(t *testing.T) {
		app := newApp(t, nil)
		ctx := app.Context()
		a := create(ctx, "Citra")
		key := "avatar_" + a.CacheKey()
		// What an entry from another release looks like: not a data URI string.
		if err := cache.Put(ctx, key, map[string]any{"old": true}, time.Hour); err != nil {
			t.Fatal(err)
		}
		out, err := laravelavatar.Base64(ctx, a)
		if err != nil || !strings.HasPrefix(out, "data:image/png;base64,") {
			t.Fatalf("a non-string entry was not replaced: %v", err)
		}
		if cached, found, err := cache.Get[string](ctx, key); err != nil || !found || cached != out {
			t.Errorf("the regenerated data URI was not stored: %v", err)
		}
	})

	t.Run("raster-cache-disabled-and-duration", func(t *testing.T) {
		disabled := newApp(t, nil, laravelavatar.WithCache(false, "avatar_", laravelavatar.DefaultCacheTTL))
		ctx := disabled.Context()
		a := create(ctx, "Citra")
		if _, err := laravelavatar.Base64(ctx, a); err != nil {
			t.Fatal(err)
		}
		if ok, _ := cache.Has(ctx, "avatar_"+a.CacheKey()); ok {
			t.Error("a disabled cache stored an entry")
		}

		zero := newApp(t, nil, laravelavatar.WithCache(true, "avatar_", 0))
		ctx = zero.Context()
		a = create(ctx, "Citra")
		if _, err := laravelavatar.Base64(ctx, a); err != nil {
			t.Fatal(err)
		}
		if ok, _ := cache.Has(ctx, "avatar_"+a.CacheKey()); ok {
			t.Error("a zero lifetime stored an entry, where PHP's never returns a hit")
		}

		prefixed := newApp(t, nil, laravelavatar.WithCache(true, "pfx_", time.Hour))
		ctx = prefixed.Context()
		a = create(ctx, "Citra")
		if _, err := laravelavatar.Base64(ctx, a); err != nil {
			t.Fatal(err)
		}
		if ok, _ := cache.Has(ctx, "pfx_"+a.CacheKey()); !ok {
			t.Error("the configured key prefix was not used")
		}
	})
}

func TestOptionsBeatTheEnvironmentAndInvalidOnesFail(t *testing.T) {
	app := newApp(t, map[string]string{"AVATAR_CACHE_ENABLED": "false"}, laravelavatar.WithCache(true, "avatar_", time.Hour))
	ctx := app.Context()
	a := create(ctx, "Citra")
	if _, err := laravelavatar.Base64(ctx, a); err != nil {
		t.Fatal(err)
	}
	if ok, _ := cache.Has(ctx, "avatar_"+a.CacheKey()); !ok {
		t.Error("WithCache did not override AVATAR_CACHE_ENABLED")
	}

	app = newApp(t, map[string]string{
		"AVATAR_CACHE_ENABLED": "false", "AVATAR_HD_ENABLED": "true",
		"AVATAR_HD_WIDTH": "256", "AVATAR_HD_HEIGHT": "128", "AVATAR_MAX_STORAGE_MB": "0",
	})
	ctx = app.Context()
	base := laravelavatar.From(ctx)
	if base.Width() != 256 || base.Height() != 128 || base.FontSize() != 192 {
		t.Errorf("HD env settings not applied: %dx%d font %v", base.Width(), base.Height(), base.FontSize())
	}
	a = create(ctx, "Citra")
	if _, err := laravelavatar.Base64(ctx, a); err != nil {
		t.Fatal(err)
	}
	if ok, _ := cache.Has(ctx, "avatar_"+a.CacheKey()); ok {
		t.Error("AVATAR_CACHE_ENABLED=false did not disable the cache")
	}
	if stats, err := laravelavatar.Storage(ctx).Stats(ctx); err != nil || stats.LimitBytes != 0 {
		t.Errorf("AVATAR_MAX_STORAGE_MB=0 did not lift the cap: %+v %v", stats, err)
	}

	for name, opts := range map[string][]laravelavatar.Option{
		"directory":   {laravelavatar.WithStorageDirectory("/etc")},
		"dotdot":      {laravelavatar.WithExportDirectory("avatars/../secrets")},
		"disk":        {laravelavatar.WithDisk("missing")},
		"size":        {laravelavatar.WithSizes(avatar.ResponsiveSize{Name: "huge", Width: 99999})},
		"size name":   {laravelavatar.WithSizes(avatar.ResponsiveSize{Name: "a"}, avatar.ResponsiveSize{Name: "a"})},
		"age":         {laravelavatar.WithMaxAge(-time.Hour)},
		"option":      {nil},
		"avatar":      {laravelavatar.WithAvatar(nil)},
		"concurrency": {laravelavatar.WithMaxConcurrency(0)},
		"url ttl":     {laravelavatar.WithURLTTL(0)},
		"hd size":     {laravelavatar.WithHD(true), laravelavatar.WithHDSize(0, 0, 0)},
	} {
		_, err := laravel.New(laravel.Options{
			Config:   laraveltest.Config(),
			Packages: []laravel.Package{laravelavatar.New(opts...)},
		})
		if err == nil {
			t.Errorf("%s: Register accepted an invalid option", name)
		}
	}
}

func TestResponses(t *testing.T) {
	frozen := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	app := newApp(t, nil, laravelavatar.WithClock(func() time.Time { return frozen }))
	res := app.Get("/avatar.png")
	res.AssertOK()
	if res.Header.Get("Content-Type") != "image/png" {
		t.Errorf("Content-Type = %q", res.Header.Get("Content-Type"))
	}
	if res.Header.Get("Cache-Control") != "private, no-store" {
		t.Errorf("Cache-Control = %q, want private, no-store", res.Header.Get("Cache-Control"))
	}
	if res.Header.Get("Last-Modified") != frozen.Format(httpTimeFormat) {
		t.Errorf("Last-Modified = %q", res.Header.Get("Last-Modified"))
	}
	if res.Header.Get("Expires") != "" {
		t.Errorf("a private response has an Expires header: %q", res.Header.Get("Expires"))
	}
	sum := sha256.Sum256([]byte(res.Body))
	wantETag := `"` + hex.EncodeToString(sum[:]) + `"`
	if res.Header.Get("ETag") != wantETag {
		t.Errorf("ETag = %q, want %s", res.Header.Get("ETag"), wantETag)
	}

	notModified := app.WithHeader("If-None-Match", wantETag).Get("/avatar.png")
	if notModified.Status != http.StatusNotModified || notModified.Body != "" {
		t.Errorf("If-None-Match: status %d body %q, want 304 without a body", notModified.Status, notModified.Body)
	}
	if notModified.Header.Get("ETag") != wantETag || notModified.Header.Get("Content-Type") != "" {
		t.Errorf("304 headers: ETag %q Content-Type %q", notModified.Header.Get("ETag"), notModified.Header.Get("Content-Type"))
	}
	if other := app.WithHeader("If-None-Match", `"other"`).Get("/avatar.png"); other.Status != http.StatusOK {
		t.Errorf("another ETag got %d, want 200", other.Status)
	}

	for path, contentType := range map[string]string{
		"/avatar.svg": "image/svg+xml", "/avatar.jpg": "image/jpeg", "/avatar.webp": "image/webp",
	} {
		res := app.Get(path)
		res.AssertOK()
		if res.Header.Get("Content-Type") != contentType || res.Body == "" {
			t.Errorf("%s: %q, %d bytes", path, res.Header.Get("Content-Type"), len(res.Body))
		}
	}

	public := newApp(t, nil, laravelavatar.WithPublicResponses(true), laravelavatar.WithClock(func() time.Time { return frozen }))
	res = public.Get("/avatar.png")
	res.AssertOK()
	if res.Header.Get("Cache-Control") != "public, max-age=31536000" {
		t.Errorf("public Cache-Control = %q", res.Header.Get("Cache-Control"))
	}
	if res.Header.Get("Expires") != frozen.Add(365*24*time.Hour).Format(httpTimeFormat) {
		t.Errorf("Expires = %q", res.Header.Get("Expires"))
	}
}

func TestViewsRenderTheHelpers(t *testing.T) {
	root := t.TempDir()
	options := laravel.Options{
		Packages: []laravel.Package{laravelavatar.New()},
		Views: fstest.MapFS{
			"card.html": {Data: []byte(
				`<p>{{ avatarSVG "Jane Doe" (avatarSize 64) (avatarShape "square") }}</p>` +
					`<img src="{{ avatarBase64 "Jane Doe" (avatarSize 32) }}">` +
					`<a href="{{ avatarGravatar "Jane Doe" }}">me</a>`,
			)},
			"unsafe.html": {Data: []byte(`{{ avatarSVG "Jane Doe" (avatarBackground "url(javascript:alert(1))") }}`)},
		},
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Default = "local"
			cfg.Filesystems.Disks = map[string]config.Disk{"local": config.LocalDisk{Root: root}}
		},
		Routes: laravel.Routes{Web: func(router *routing.Router, _ *config.Config) {
			router.Get("/card", func(*web.Request) *web.Response { return web.View("card", nil) })
			router.Get("/unsafe", func(*web.Request) *web.Response { return web.View("unsafe", nil) })
		}},
	}
	client := laraveltest.New(t, options)
	res := client.Get("/card")
	res.AssertOK()
	if !strings.Contains(res.Body, `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64"><rect`) {
		t.Errorf("the SVG helper did not render a 64px square avatar: %s", res.Body)
	}
	if !strings.Contains(res.Body, `<img src="data:image/png;base64,`) {
		t.Errorf("the base64 helper did not render a PNG data URI: %s", res.Body)
	}
	if !strings.Contains(res.Body, `href="https://www.gravatar.com/avatar/`) {
		t.Errorf("the gravatar helper did not render a URL: %s", res.Body)
	}

	// A paint outside the allowlist fails the helper instead of reaching the page.
	unsafe := client.Get("/unsafe")
	if unsafe.Status != http.StatusInternalServerError || strings.Contains(unsafe.Body, `fill="url(`) {
		t.Errorf("an invalid paint must fail the helper: status %d", unsafe.Status)
	}
}

func TestStoreHDWorkflows(t *testing.T) {
	app := newApp(t, nil, laravelavatar.WithHD(true), laravelavatar.WithSizes(
		avatar.ResponsiveSize{Name: "small", Width: 128, Height: 128, FontSize: 48},
	))
	ctx := app.Context()
	base := laravelavatar.From(ctx)
	if base.Width() != 512 || base.FontSize() != 192 {
		t.Fatalf("HD defaults not applied: %dx%d font %v", base.Width(), base.Height(), base.FontSize())
	}
	store := laravelavatar.Storage(ctx)

	// PHP's hd_to_response_png, hd_to_placeholder, hd_export_png and
	// hd_export_responsive fail on Intervention Image 4. Here they work.
	a := create(ctx, "John Doe")
	if _, err := sized(t, a, avatar.Dimension(32, 32)).Image(); err != nil {
		t.Fatalf("HD raster: %v", err)
	}
	placeholder, err := sized(t, a, avatar.Dimension(128, 128)).Placeholder(32, 32)
	if err != nil || !strings.HasPrefix(placeholder, "data:image/png;base64,") {
		t.Fatalf("placeholder: %v", err)
	}
	if got := dataURIDims(t, placeholder); got != "32x32" {
		t.Errorf("placeholder is %s, want 32x32", got)
	}

	formats, err := store.ExportAllFormats(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(formats) != 3 {
		t.Fatalf("ExportAllFormats stored %d files, want 3", len(formats))
	}
	for format, st := range formats {
		// <name>_<file id>.<ext>: the file id is sixteen hex characters.
		if !regexp.MustCompile(`^avatars/John_Doe_[0-9a-f]{16}\.` + format.Extension() + `$`).MatchString(st.Path) {
			t.Errorf("%s stored at %s", format, st.Path)
		}
	}

	responsive, err := store.ExportResponsive(ctx, a, avatar.PNGFormat)
	if err != nil || len(responsive) != 1 {
		t.Fatalf("ExportResponsive: %v (%d)", err, len(responsive))
	}
	small := responsive["small"]
	if !strings.HasSuffix(small.Path, "_small.png") || storedDims(t, ctx, small) != "128x128" {
		t.Errorf("responsive export %s is %s", small.Path, storedDims(t, ctx, small))
	}
	if !regexp.MustCompile(`/storage/avatars/[0-9a-f]{16}_small\.png$`).MatchString(small.URL) {
		t.Errorf("public URL = %q", small.URL)
	}

	batch, err := store.BatchExport(ctx, []string{"Alice", "Bob"}, avatar.PNGFormat, "small")
	if err != nil || len(batch) != 2 {
		t.Fatalf("BatchExport: %v (%d)", err, len(batch))
	}
	for _, item := range batch {
		if storedDims(t, ctx, item.Stored) != "128x128" {
			t.Errorf("%s exported at %s", item.Name, storedDims(t, ctx, item.Stored))
		}
	}

	result, err := store.CreateAndExport(ctx, "Jane Smith", avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	if result.Metadata.Width != 512 || result.Metadata.FontSize != 192 || len(result.Responsive) != 1 || len(result.Metadata.Hash) != 16 {
		t.Errorf("CreateAndExport metadata %+v", result.Metadata)
	}
	batchResult, err := store.BatchCreateAndExport(ctx, []string{"Ann", "Ann", "Bo"}, avatar.PNGFormat)
	if err != nil || len(batchResult.Avatars) != 2 || batchResult.AverageTimePerAvatar <= 0 {
		t.Fatalf("BatchCreateAndExport: %v %+v", err, batchResult)
	}
	empty, err := store.BatchCreateAndExport(ctx, nil, avatar.PNGFormat)
	if err != nil || len(empty.Avatars) != 0 || empty.AverageTimePerAvatar != 0 {
		t.Errorf("an empty batch must be allowed: %v %+v", err, empty)
	}

	variations := make([]avatar.Avatar, 0, 3)
	for _, color := range []string{"#ff0000", "#00ff00", "#0000ff"} {
		variations = append(variations, sized(t, create(ctx, "Sprite User"),
			avatar.Dimension(32, 32), avatar.FontSize(14), avatar.Background(color)))
	}
	sheet, err := store.CreateSpriteSheet(ctx, "Sprite User", variations, avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	if dims := storedDims(t, ctx, sheet); dims != "96x32" || !strings.HasSuffix(sheet.URL, "_sprite.png") {
		t.Errorf("sprite sheet: dimensions %s, URL %q", dims, sheet.URL)
	}
	for i, want := range []string{"#ff0000", "#00ff00", "#0000ff"} {
		if variations[i].Background() != want || variations[i].Width() != 32 {
			t.Errorf("sprite export changed variation %d to %s at width %d", i, variations[i].Background(), variations[i].Width())
		}
	}
}

func TestStoreCachedKeyReusesItsFile(t *testing.T) {
	// hd-response-cached-url-reuses-file.
	app := newApp(t, nil, laravelavatar.WithSizes(avatar.ResponsiveSize{Name: "small", Width: 64, Height: 64, FontSize: 24}))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	a := create(ctx, "Jane Doe")
	width, height, fontSize := a.Width(), a.Height(), a.FontSize()

	first, err := store.CachedKey(ctx, a, avatar.PNGFormat, "small")
	if err != nil {
		t.Fatal(err)
	}
	// Standing in for the export: a second call must leave this file alone.
	disk := storage.From(ctx)
	if err := disk.Put(ctx, first, []byte("fake-png")); err != nil {
		t.Fatal(err)
	}
	second, err := store.CachedKey(ctx, a, avatar.PNGFormat, "small")
	if err != nil {
		t.Fatal(err)
	}
	content, _ := disk.Get(ctx, first)
	if first != second || string(content) != "fake-png" {
		t.Errorf("second call wrote again: %q -> %q", first, second)
	}
	if !regexp.MustCompile(`^avatars/[0-9a-f]{16}_small\.png$`).MatchString(first) {
		t.Errorf("cached key %q has no stable <file id>_<size> name", first)
	}
	url, err := store.CachedURL(ctx, a, avatar.PNGFormat, "small")
	if err != nil || !strings.HasSuffix(url, "_small.png") {
		t.Errorf("CachedURL = %q, %v", url, err)
	}
	if a.Width() != width || a.Height() != height || a.FontSize() != fontSize {
		t.Errorf("cached export resized the original avatar: %dx%d, font size %v", a.Width(), a.Height(), a.FontSize())
	}
	// A size that is no responsive size only names the file, as in PHP.
	unsized, err := store.CachedKey(ctx, a, avatar.PNGFormat, "medium")
	if err != nil || !strings.HasSuffix(unsized, "_medium.png") {
		t.Errorf("CachedKey with an unknown size: %q, %v", unsized, err)
	}
}

func TestStoreCachedOrStoreRegeneratesADeletedFile(t *testing.T) {
	// storage-cached-or-generate-reuse.
	app := newApp(t, nil)
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	a := create(ctx, "Jane Doe")
	disk := storage.From(ctx)

	first, err := store.CachedOrStore(ctx, a, avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.CachedOrStore(ctx, a, avatar.PNGFormat)
	if err != nil || first.Path != second.Path {
		t.Fatalf("second call: %v, %q vs %q", err, first.Path, second.Path)
	}
	if err := disk.Delete(ctx, first.Path); err != nil {
		t.Fatal(err)
	}
	third, err := store.CachedOrStore(ctx, a, avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	if exists, _ := disk.Exists(ctx, third.Path); !exists {
		t.Error("a deleted file was not stored again")
	}
	if other, err := store.CachedOrStore(ctx, sized(t, a, avatar.Background("#123456")), avatar.PNGFormat); err != nil || other.Path == first.Path {
		t.Errorf("another color shares the cached location: %v %q", err, other.Path)
	}
}

func TestStoreCleanupAgeAndStats(t *testing.T) {
	// hd-response-cleanup-and-stats: a 2 KiB old file and a 1 KiB new one.
	now := time.Now()
	app := newApp(t, nil)
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	app.writeFile(t, "avatars/old_0123456789abcdef.png", make([]byte, 2048), now.Add(-40*24*time.Hour))
	app.writeFile(t, "avatars/new_0123456789abcdef.png", make([]byte, 1024), now.Add(-2*24*time.Hour))

	before, err := store.Stats(ctx)
	if err != nil || before.Files != 2 || before.Bytes != 3072 {
		t.Fatalf("stats before: %+v %v", before, err)
	}
	cleaned, err := store.CleanupAge(ctx, 30*24*time.Hour)
	if err != nil || len(cleaned) != 1 || cleaned[0] != "avatars/old_0123456789abcdef.png" {
		t.Fatalf("CleanupAge removed %q, %v", cleaned, err)
	}
	after, err := store.Stats(ctx)
	if err != nil || after.Files != 1 || after.Bytes != 1024 {
		t.Fatalf("stats after: %+v %v", after, err)
	}
}

func TestStoreCleanupOldQuotaAndDuplicates(t *testing.T) {
	// storage-cleanup-old-large-duplicates.
	app := newApp(t, nil, laravelavatar.WithMaxBytes(1<<20), laravelavatar.WithMaxAge(10*24*time.Hour))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	disk := storage.From(ctx)
	now := time.Now()
	day := 24 * time.Hour
	app.writeFile(t, "avatars/old_0123456789abcdef.png", []byte("old-content"), now.Add(-20*day))
	app.writeFile(t, "avatars/dup_older_1111111111111111.png", []byte("same-bytes"), now.Add(-5*day))
	app.writeFile(t, "avatars/dup_newer_2222222222222222.png", []byte("same-bytes"), now.Add(-1*day))
	app.writeFile(t, "avatars/huge_3333333333333333.png", bytes(700*1024, 'H'), now.Add(-2*day))
	app.writeFile(t, "avatars/medium_4444444444444444.png", bytes(500*1024, 'M'), now.Add(-2*day))

	report, err := store.Cleanup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(report.Old, ",") != "avatars/old_0123456789abcdef.png" {
		t.Errorf("old files: %q", report.Old)
	}
	if strings.Join(report.OverQuota, ",") != "avatars/huge_3333333333333333.png" {
		t.Errorf("over quota: %q", report.OverQuota)
	}
	if strings.Join(report.Duplicates, ",") != "avatars/dup_newer_2222222222222222.png" {
		t.Errorf("duplicates: %q", report.Duplicates)
	}
	var remaining []string
	for p, err := range disk.AllFiles(ctx, "avatars") {
		if err != nil {
			t.Fatal(err)
		}
		remaining = append(remaining, p)
	}
	if strings.Join(remaining, ",") != "avatars/dup_older_1111111111111111.png,avatars/medium_4444444444444444.png" {
		t.Errorf("remaining %q", remaining)
	}
}

func bytes(n int, c byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = c
	}
	return b
}

func TestStoreUnlimitedQuota(t *testing.T) {
	// storage-unlimited-quota-issue-214.
	app := newApp(t, nil, laravelavatar.WithMaxBytes(0))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	disk := storage.From(ctx)
	if err := disk.Put(ctx, "avatars/a_1111111111111111.png", bytes(4096, 'a')); err != nil {
		t.Fatal(err)
	}
	if err := disk.Put(ctx, "avatars/b_2222222222222222.png", bytes(4096, 'b')); err != nil {
		t.Fatal(err)
	}
	report, err := store.Cleanup(ctx)
	if err != nil || len(report.OverQuota) != 0 {
		t.Fatalf("cleanup under no cap removed %q: %v", report.OverQuota, err)
	}
	stats, err := store.Stats(ctx)
	if err != nil || stats.UsagePercent != 0 || stats.LimitBytes != 0 || stats.Files != 2 {
		t.Errorf("stats %+v %v", stats, err)
	}
}

func TestStoreDiskDirectoryKeysAndAPI(t *testing.T) {
	// storage-config-and-filename-and-cache-key, hd-response-content-hash-and-filename.
	app := newApp(t, nil,
		laravelavatar.WithDisk("custom"), laravelavatar.WithStorageDirectory("my-avatars"),
		laravelavatar.WithMaxBytes(250<<20), laravelavatar.WithMaxAge(14*24*time.Hour))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	a := create(ctx, "John Doe")

	st, err := store.Put(ctx, a, avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^my-avatars/John_Doe_[0-9a-f]{16}\.png$`).MatchString(st.Path) {
		t.Errorf("stored at %q", st.Path)
	}
	if exists, _ := storage.From(ctx).Disk("custom").Exists(ctx, st.Path); !exists {
		t.Error("the file is not on the custom disk")
	}
	if len(a.ContentHash()) != 16 || a.ContentHash() != sized(t, a).ContentHash() {
		t.Error("the content hash is not sixteen stable characters")
	}
	if sized(t, a, avatar.Background("#445566")).ContentHash() == a.ContentHash() {
		t.Error("the content hash ignores the background")
	}

	first, err := store.API(ctx, a, avatar.PNGFormat, "small")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.API(ctx, sized(t, a, avatar.Background("#445566")), avatar.PNGFormat, "small")
	if err != nil {
		t.Fatal(err)
	}
	key, otherKey := first.Data.Metadata.CacheKey, other.Data.Metadata.CacheKey
	if !strings.HasPrefix(key, "avatar_url_") || key == otherKey {
		t.Errorf("location cache keys %q and %q", key, otherKey)
	}
	if !first.Success || first.Data.Avatar.Name != "John Doe" || first.Data.Avatar.URL == "" ||
		first.Data.Metadata.Dimensions.Width != 128 || first.Data.Metadata.Format != "png" || len(first.Data.Avatar.ResponsiveURLs) != 6 {
		t.Errorf("API payload %+v", first)
	}
	if dataURIDims(t, first.Data.Avatar.Placeholder) != "64x64" {
		t.Error("the API placeholder is not 64x64")
	}
	encoded, _ := json.Marshal(first)
	for _, want := range []string{`"success":true`, `"responsive_urls"`, `"cache_key"`, `"dimensions"`, `"timestamp"`} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("API JSON lacks %s: %s", want, encoded)
		}
	}
	// A size that is no responsive size leaves the avatar as it is.
	if unsized, err := store.API(ctx, a, avatar.PNGFormat, "unknown"); err != nil || unsized.Data.Metadata.Dimensions.Width != 100 {
		t.Errorf("unknown size: %v %+v", err, unsized.Data.Metadata)
	}
}

func TestStoreInfoAndHealth(t *testing.T) {
	// hd-avatar-info-and-health-check.
	app := newApp(t, nil, laravelavatar.WithSizes(avatar.ResponsiveSize{Name: "tiny", Width: 32, Height: 32, FontSize: 12}))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	a := create(ctx, "Technical User")

	info := store.Info(ctx, a)
	if info.Name != "Technical User" || info.Initials != "TU" || info.Width != 100 || info.Height != 100 || len(info.Hash) != 16 {
		t.Errorf("info %+v", info)
	}
	if len(info.Sizes) != 1 || info.Sizes[0] != "tiny" || info.Estimates.PNG != 35000 {
		t.Errorf("info sizes and estimates %+v", info)
	}

	health, err := store.Health(ctx)
	if err != nil || health.Status != "healthy" || len(health.Warnings) != 0 {
		t.Fatalf("health: %v %+v", err, health)
	}
	for name, ok := range health.Checks {
		if !ok {
			t.Errorf("check %s failed", name)
		}
	}
	if len(health.Checks) != 4 {
		t.Errorf("checks %+v", health.Checks)
	}
}

func TestStoreOptimize(t *testing.T) {
	app := newApp(t, nil, laravelavatar.WithMaxAge(24*time.Hour))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	now := time.Now()
	app.writeFile(t, "avatars/old_0123456789abcdef.png", []byte("old"), now.Add(-48*time.Hour))
	app.writeFile(t, "avatars/kept_1111111111111111.png", []byte("kept"), now)

	report, err := store.Optimize(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if report.FilesRemoved != 1 || report.BytesSaved != 3 || report.PercentSaved != 42.86 {
		t.Errorf("optimize report %+v", report)
	}
}

func TestStoreBatchQualityAndDirectories(t *testing.T) {
	small := avatar.ResponsiveSize{Name: "small", Width: 64, Height: 64, FontSize: 24}
	app := newApp(t, nil, laravelavatar.WithExportDirectory("exports"), laravelavatar.WithSizes(small))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)

	// PutBatch stores one file per distinct name, in the storage directory.
	items, err := store.PutBatch(ctx, []string{"Ann Lee", "Bo Ray", "Ann Lee"}, avatar.PNGFormat)
	if err != nil || len(items) != 2 {
		t.Fatalf("PutBatch: %v (%d files)", err, len(items))
	}
	wants := map[string]*regexp.Regexp{}
	for _, name := range []string{"Ann Lee", "Bo Ray"} {
		wants[name] = regexp.MustCompile(`^avatars/` + strings.ReplaceAll(name, " ", "_") + `_[0-9a-f]{16}\.png$`)
	}
	for _, item := range items {
		if !wants[item.Name].MatchString(item.Stored.Path) {
			t.Errorf("%s stored at %s", item.Name, item.Stored.Path)
		}
		if exists, _ := storage.From(ctx).Exists(ctx, item.Stored.Path); !exists {
			t.Errorf("%s is not on the disk", item.Stored.Path)
		}
	}
	if _, err := store.PutBatch(ctx, make([]string, avatar.MaxBatchSize+1), avatar.PNGFormat); !errors.Is(err, avatar.ErrLimitExceeded) {
		t.Errorf("a batch over the limit: %v", err)
	}

	// BatchExport and CachedKey share one stable file per avatar and size, in
	// the export directory; Put uses the storage directory.
	exported, err := store.BatchExport(ctx, []string{"Citra"}, avatar.PNGFormat, "small")
	if err != nil || len(exported) != 1 {
		t.Fatalf("BatchExport: %v (%d files)", err, len(exported))
	}
	key, err := store.CachedKey(ctx, create(ctx, "Citra"), avatar.PNGFormat, "small")
	if err != nil || key != exported[0].Stored.Path || !strings.HasPrefix(key, "exports/") || !strings.HasSuffix(key, "_small.png") {
		t.Errorf("BatchExport wrote %s, CachedKey %s: %v", exported[0].Stored.Path, key, err)
	}
	stored, err := store.Put(ctx, create(ctx, "Citra"), avatar.PNGFormat)
	if err != nil || !strings.HasPrefix(stored.Path, "avatars/") {
		t.Errorf("Put stored at %s, want the storage directory: %v", stored.Path, err)
	}

	// WithQuality is the JPEG quality of stored files.
	plain := newApp(t, nil)
	plainCtx := plain.Context()
	heavy, err := laravelavatar.Storage(plainCtx).Put(plainCtx, create(plainCtx, "Quality Check"), avatar.JPEGFormat)
	if err != nil {
		t.Fatal(err)
	}
	lean := newApp(t, nil, laravelavatar.WithQuality(20))
	leanCtx := lean.Context()
	light, err := laravelavatar.Storage(leanCtx).Put(leanCtx, create(leanCtx, "Quality Check"), avatar.JPEGFormat)
	if err != nil || light.Bytes >= heavy.Bytes {
		t.Errorf("quality 20 gave %d bytes, the default 90 gave %d: %v", light.Bytes, heavy.Bytes, err)
	}
	for _, pair := range []struct {
		app *testApp
		st  laravelavatar.Stored
	}{{plain, heavy}, {lean, light}} {
		data, err := os.ReadFile(filepath.Join(pair.app.root, filepath.FromSlash(pair.st.Path)))
		if err != nil {
			t.Fatal(err)
		}
		if mime := http.DetectContentType(data); mime != "image/jpeg" {
			t.Errorf("%s is %s", pair.st.Path, mime)
		}
	}

	// An unknown cache store is an error when the package uses the cache.
	app = newApp(t, nil, laravelavatar.WithCacheStore("no-such-store"))
	if _, err := laravelavatar.Storage(app.Context()).Cleanup(app.Context()); err == nil {
		t.Error("an unknown cache store was not reported")
	}
}

func TestPrivateDiskAndResponses(t *testing.T) {
	// A disk without public URLs stores files but cannot give them a URL.
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{laravelavatar.New()},
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Default = "local"
			cfg.Filesystems.Disks = map[string]config.Disk{"local": config.LocalDisk{Root: t.TempDir()}}
		},
	})
	ctx := client.Context()
	store := laravelavatar.Storage(ctx)
	stored, err := store.Put(ctx, create(ctx, "Jane Doe"), avatar.PNGFormat)
	if err != nil || stored.URL != "" {
		t.Errorf("a private disk gave the URL %q: %v", stored.URL, err)
	}
	if _, err := store.CachedURL(ctx, create(ctx, "Jane Doe"), avatar.PNGFormat, ""); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("CachedURL on a private disk: %v", err)
	}

	// Response builds the avatar for a name; EncodeOptions follow the package's quality.
	frozen := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	app := newApp(t, nil, laravelavatar.WithClock(func() time.Time { return frozen }))
	ctx = app.Context()
	a := create(ctx, "Jane Doe")
	for _, format := range []avatar.Format{avatar.SVGFormat, avatar.PNGFormat} {
		res, err := laravelavatar.Response(ctx, "Jane Doe", format, avatar.Dimension(48, 48))
		if err != nil || res.Status != http.StatusOK || res.Header.Get("Content-Type") != format.ContentType() || len(res.Body) == 0 {
			t.Errorf("Response in %s: %v %+v", format, err, res)
		}
	}
	plain, err := laravelavatar.ResponseFor(ctx, a, avatar.JPEGFormat)
	if err != nil {
		t.Fatal(err)
	}
	lean, err := laravelavatar.ResponseFor(ctx, a, avatar.JPEGFormat, laravelavatar.EncodeOptions(avatar.Quality(20)))
	if err != nil || len(lean.Body) >= len(plain.Body) {
		t.Errorf("quality 20 gave %d bytes, the default 90 gave %d: %v", len(lean.Body), len(plain.Body), err)
	}

	// NotModified follows Symfony's isNotModified.
	request := func(method string, header http.Header) *web.Request {
		r := httptest.NewRequest(method, "/avatar.png", nil)
		r.Header = header
		return &web.Request{Request: r.WithContext(ctx)}
	}
	pngRes, err := laravelavatar.ResponseFor(ctx, a, avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	etag := pngRes.Header.Get("ETag")
	for _, tc := range []struct {
		name, method, ifNoneMatch, ifModifiedSince string
		want                                       int
	}{
		{"listed", http.MethodGet, `"other", ` + etag, "", http.StatusNotModified},
		{"weak", http.MethodGet, `W/` + etag, "", http.StatusNotModified},
		{"star", http.MethodHead, `*`, "", http.StatusNotModified},
		{"another", http.MethodGet, `"other"`, "", http.StatusOK},
		{"post", http.MethodPost, etag, "", http.StatusOK},
		{"same second", http.MethodGet, "", frozen.Format(http.TimeFormat), http.StatusNotModified},
		{"later", http.MethodGet, "", frozen.Add(time.Minute).Format(http.TimeFormat), http.StatusNotModified},
		{"earlier", http.MethodGet, "", frozen.Add(-time.Minute).Format(http.TimeFormat), http.StatusOK},
		{"invalid date", http.MethodGet, "", "yesterday", http.StatusOK},
	} {
		header := http.Header{}
		if tc.ifNoneMatch != "" {
			header.Set("If-None-Match", tc.ifNoneMatch)
		}
		if tc.ifModifiedSince != "" {
			header.Set("If-Modified-Since", tc.ifModifiedSince)
		}
		res, err := laravelavatar.NotModified(request(tc.method, header), a, avatar.PNGFormat)
		if err != nil || res.Status != tc.want {
			t.Errorf("%s: status %d, want %d: %v", tc.name, res.Status, tc.want, err)
			continue
		}
		if tc.want == http.StatusNotModified && (len(res.Body) != 0 || res.Header.Get("Content-Type") != "" || res.Header.Get("ETag") != etag) {
			t.Errorf("%s: a 304 with body %q and Content-Type %q", tc.name, res.Body, res.Header.Get("Content-Type"))
		}
	}
}
