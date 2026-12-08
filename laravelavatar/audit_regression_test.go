package laravelavatar_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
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

// The tests in this file are the regressions for what the release audits found.

func TestStoredVariantsAreStoredApart(t *testing.T) {
	small := avatar.ResponsiveSize{Name: "small", Width: 64, Height: 64, FontSize: 24}
	app := newApp(t, nil, laravelavatar.WithSizes(small))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	disk := storage.From(ctx)

	// The same name with two initials lengths is two files.
	two := create(ctx, "Jane Doe")
	one, err := two.With(avatar.Chars(1))
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.CachedOrStore(ctx, two, avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.CachedOrStore(ctx, one, avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	if first.Path == second.Path {
		t.Fatalf("two variants share one file: %s", first.Path)
	}
	firstBytes, _ := disk.Get(ctx, first.Path)
	secondBytes, _ := disk.Get(ctx, second.Path)
	if string(firstBytes) == string(secondBytes) {
		t.Error("the two files hold the same image")
	}

	// A cached location that names another variant's file is not a hit.
	sum := sha256.Sum256([]byte("|avatars|avatars|" + second.Path))
	locationKey := "avatar_url_" + hex.EncodeToString(sum[:])
	if err := cache.From(ctx).Put(ctx, locationKey, first.Path, time.Hour); err != nil {
		t.Fatal(err)
	}
	again, err := store.CachedOrStore(ctx, one, avatar.PNGFormat)
	if err != nil || again.Path != second.Path {
		t.Errorf("a hit named another variant's file: %q, %v", again.Path, err)
	}

	// The responsive flag, a font family and encode options each give another file.
	responsive, err := two.With(avatar.Responsive(true))
	if err != nil {
		t.Fatal(err)
	}
	keyA, err := store.CachedKey(ctx, two, avatar.SVGFormat, "small")
	if err != nil {
		t.Fatal(err)
	}
	keyB, err := store.CachedKey(ctx, responsive, avatar.SVGFormat, "small")
	if err != nil || keyA == keyB {
		t.Errorf("responsive and fixed avatars share %q and %q: %v", keyA, keyB, err)
	}
	plain, err := store.Put(ctx, two, avatar.JPEGFormat)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Put(ctx, two, avatar.JPEGFormat, avatar.Quality(10))
	if err != nil || other.Path == plain.Path || other.Bytes >= plain.Bytes {
		t.Errorf("quality 10 and the default share a file or a size: %+v %+v %v", plain, other, err)
	}

	// A request is checked before an existing file can answer it.
	unsafe, err := two.With(avatar.Background("url(https://example.invalid/x)"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CachedKey(ctx, unsafe, avatar.SVGFormat, "small"); !errors.Is(err, avatar.ErrUnsafeSVG) {
		t.Errorf("an SVG with an unsafe paint got a location: %v", err)
	}
	if _, err := store.CachedKey(ctx, two, avatar.Format(0), "small"); !errors.Is(err, avatar.ErrUnsupportedFormat) {
		t.Errorf("an unsupported format got a location: %v", err)
	}
}

func TestSizeNamesAreChecked(t *testing.T) {
	small := avatar.ResponsiveSize{Name: "small", Width: 64, Height: 64, FontSize: 24}
	app := newApp(t, nil, laravelavatar.WithSizes(small))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	a := create(ctx, "Jane Doe")

	for _, size := range []string{"draft/preview", "../secrets", "a.b", "two words", strings.Repeat("a", 65)} {
		if _, err := store.CachedKey(ctx, a, avatar.PNGFormat, size); !errors.Is(err, avatar.ErrInvalidOption) {
			t.Errorf("CachedKey with size %q: %v, want an error that wraps ErrInvalidOption", size, err)
		}
		if _, err := store.BatchExport(ctx, []string{"Jane Doe"}, avatar.PNGFormat, size); !errors.Is(err, avatar.ErrInvalidOption) {
			t.Errorf("BatchExport with size %q: %v, want an error that wraps ErrInvalidOption", size, err)
		}
	}
	for _, p := range []string{"exports/draft/preview_small.png", "secrets_small.png"} {
		if exists, _ := storage.From(ctx).Exists(ctx, p); exists {
			t.Errorf("%s was written", p)
		}
	}

	// A size that could not be a file name part, or one that cannot be applied,
	// fails when the application boots.
	for name, size := range map[string]avatar.ResponsiveSize{
		"two words": {Name: "two words", Width: 64, Height: 64, FontSize: 24},
		"font size": {Name: "small", Width: 64, Height: 64, FontSize: -1},
		"no width":  {Name: "small", Width: 0, Height: 64, FontSize: 24},
		"too wide":  {Name: "small", Width: avatar.MaxDimension + 1, FontSize: 24},
	} {
		_, err := laravel.New(laravel.Options{
			Config:   laraveltest.Config(),
			Packages: []laravel.Package{laravelavatar.New(laravelavatar.WithSizes(size))},
		})
		if err == nil {
			t.Errorf("%s: the application booted with %+v", name, size)
		}
	}

	// The package copies the sizes; a change to the caller's slice does not reach it.
	sizes := []avatar.ResponsiveSize{{Name: "small", Width: 64, Height: 64, FontSize: 24}}
	copied := newApp(t, nil, laravelavatar.WithSizes(sizes...))
	sizes[0].Width = 5000
	if got := copied.Get("/avatar.png"); got.Status != http.StatusOK {
		t.Errorf("the caller's slice reached the package: status %d", got.Status)
	}
}

func TestBatchKeepsTheQuotaAndHidesNames(t *testing.T) {
	app := newApp(t, nil, laravelavatar.WithMaxBytes(1))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	// The cap is smaller than one file: it removes what the batch just wrote,
	// and the batch says so instead of returning paths that are gone.
	items, err := store.PutBatch(ctx, []string{"Ann Lee", "Bo Ray"}, avatar.PNGFormat)
	if !errors.Is(err, avatar.ErrLimitExceeded) || len(items) != 0 {
		t.Errorf("a batch over the cap: %d items, %v; want an error that wraps ErrLimitExceeded and no item", len(items), err)
	}
	stats, err := store.Stats(ctx)
	if err != nil || stats.Files != 0 || stats.Bytes != 0 {
		t.Errorf("after a batch over the cap: %+v %v", stats, err)
	}

	// An error of the batch does not repeat a name an application might log.
	app = newApp(t, nil)
	_, err = laravelavatar.Storage(app.Context()).PutBatch(app.Context(), []string{"Ann Lee", strings.Repeat("a", avatar.MaxNameBytes+1)}, avatar.PNGFormat)
	if err == nil || strings.Contains(err.Error(), "aaaa") {
		t.Errorf("a failing name is repeated in the batch's error: %v", err)
	}
}

func TestDamagedCacheEntriesAreMisses(t *testing.T) {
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
	key := "avatar_" + a.CacheKey()
	for name, damaged := range map[string]string{
		"signature only": prefix + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n")),
		"truncated":      prefix + base64.StdEncoding.EncodeToString(raw[:len(raw)/2]),
		"not an image":   prefix + base64.StdEncoding.EncodeToString([]byte("not a png at all")),
		"no data URI":    "https://example.invalid/x.png",
		"oversized":      prefix + strings.Repeat("A", avatar.MaxCachedDataURIBytes+16),
	} {
		if err := cache.From(ctx).Put(ctx, key, damaged, time.Hour); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := laravelavatar.Base64(ctx, a)
		if err != nil || got != want {
			t.Errorf("%s: got the cached value back (%v)", name, err)
		}
	}
}

func TestConditionalHeadersAndDates(t *testing.T) {
	frozen := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	app := newApp(t, nil, laravelavatar.WithClock(func() time.Time { return frozen }))
	ctx := app.Context()
	a := create(ctx, "Jane Doe")
	res, err := laravelavatar.ResponseFor(ctx, a, avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	etag := res.Header.Get("ETag")

	// The ETag may travel in a second If-None-Match field.
	r := httptest.NewRequest(http.MethodGet, "/avatar.png", nil)
	r.Header.Add("If-None-Match", `"other"`)
	r.Header.Add("If-None-Match", etag)
	notModified, err := laravelavatar.NotModified(&web.Request{Request: r.WithContext(ctx)}, a, avatar.PNGFormat)
	if err != nil || notModified.Status != http.StatusNotModified {
		t.Errorf("a repeated If-None-Match field: status %d, %v", notModified.Status, err)
	}

	// Expires counts from the time the response is sent, not from an old Last-Modified.
	old := frozen.Add(-48 * time.Hour)
	public, err := laravelavatar.ResponseFor(ctx, a, avatar.PNGFormat, laravelavatar.PublicCache(time.Hour), laravelavatar.LastModified(old))
	if err != nil {
		t.Fatal(err)
	}
	if got, wantExpires := public.Header.Get("Expires"), frozen.Add(time.Hour).Format(http.TimeFormat); got != wantExpires {
		t.Errorf("Expires = %q, want %q", got, wantExpires)
	}
	if got := public.Header.Get("Last-Modified"); got != old.Format(http.TimeFormat) {
		t.Errorf("Last-Modified = %q", got)
	}
}

func TestCleanupKeepsTheFirstOfEqualTimes(t *testing.T) {
	app := newApp(t, nil, laravelavatar.WithMaxAge(24*time.Hour))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	now := time.Now()
	content := []byte("same bytes")
	// Ann's file comes after Ada's in path order; both carry one modification time.
	app.writeFile(t, "avatars/Ann_1111111111111111.png", content, now)
	app.writeFile(t, "avatars/Ada_2222222222222222.png", content, now)
	app.writeFile(t, "avatars/old_0123456789abcdef.png", []byte("old"), now.Add(-48*time.Hour))

	report, err := store.Cleanup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(report.Duplicates, ",") != "avatars/Ann_1111111111111111.png" {
		t.Errorf("duplicates removed %q, want the later path only", report.Duplicates)
	}
	for p, want := range map[string]bool{
		"avatars/Ada_2222222222222222.png": true,
		"avatars/Ann_1111111111111111.png": false,
		"avatars/old_0123456789abcdef.png": false,
	} {
		if exists, _ := storage.From(ctx).Exists(ctx, p); exists != want {
			t.Errorf("%s exists = %v, want %v", p, exists, want)
		}
	}
}
