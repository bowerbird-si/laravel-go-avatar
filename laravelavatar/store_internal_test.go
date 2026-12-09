package laravelavatar

import (
	"context"
	"errors"
	"io/fs"
	"iter"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
	"go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/storage"
)

// The tests in this file need the package's internals: the tests of the release
// gate that could not be written through the exported calls.

// testApp boots an application with the package on a public local disk, as the
// external tests do.
func testApp(t *testing.T, opts ...Option) (context.Context, *storage.Disk) {
	t.Helper()
	app := laraveltest.New(t, laravel.Options{
		Packages:    []laravel.Package{New(opts...)},
		CacheStores: map[string]cache.Store{"discard": cache.DiscardStore{}},
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Default = "local"
			cfg.Filesystems.Disks = map[string]config.Disk{
				"local": config.LocalDisk{Root: t.TempDir(), Mount: "/storage", Public: true},
			}
		},
	})
	return app.Context(), storage.From(app.Context())
}

// TestQuotaHoldsForACancelledRequest writes a file over the cap and asks for
// the cap with a request context that is already cancelled: the cleanup must
// still run, and the removal be reported.
func TestQuotaHoldsForACancelledRequest(t *testing.T) {
	ctx, disk := testApp(t, WithMaxBytes(1))
	svc := serviceOf(ctx)
	store := &Store{svc: svc}
	a, err := svc.base.Create("Jane Doe")
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.storedPath(a, avatar.PNGFormat, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.Put(ctx, p, []byte("ten bytes")); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	gone, err := store.enforceQuota(cancelled, contextDisk{disk}, []string{p})
	if !errors.Is(err, avatar.ErrLimitExceeded) || len(gone) != 1 {
		t.Fatalf("a cancelled request: gone %q, %v; want the file reported as removed", gone, err)
	}
	if exists, _ := disk.Exists(context.WithoutCancel(ctx), p); exists {
		t.Error("the file over the cap is still there")
	}
}

// contextDisk makes the local disk honor cancellation at the steps used to
// measure quota, delete a file and report its removal.
type contextDisk struct{ *storage.Disk }

func (d contextDisk) AllFiles(ctx context.Context, dir string) iter.Seq2[string, error] {
	if err := ctx.Err(); err != nil {
		return func(yield func(string, error) bool) { yield("", err) }
	}
	return d.Disk.AllFiles(ctx, dir)
}

func (d contextDisk) Delete(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return d.Disk.Delete(ctx, path)
}

func (d contextDisk) Exists(ctx context.Context, path string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return d.Disk.Exists(ctx, path)
}

// TestACachedSVGHitGetsTheChecksOfAWrite lays a file and a cache entry for an
// avatar that a write would refuse: the hit must refuse it too.
func TestACachedSVGHitGetsTheChecksOfAWrite(t *testing.T) {
	ctx, disk := testApp(t)
	svc := serviceOf(ctx)
	store := &Store{svc: svc}
	unsafe, err := svc.base.Create("Jane Doe")
	if err != nil {
		t.Fatal(err)
	}
	if unsafe, err = unsafe.With(avatar.FontFamily("Example & Co")); err != nil {
		t.Fatal(err)
	}
	plain, err := svc.base.Create("Jane Doe")
	if err != nil {
		t.Fatal(err)
	}
	wm, err := avatar.NewWatermark("x")
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		a      avatar.Avatar
		format avatar.Format
		opts   []avatar.EncodeOption
	}{
		"an SVG that is not safe to embed": {unsafe, avatar.SVGFormat, nil},
		"a watermark with SVG":             {plain, avatar.SVGFormat, []avatar.EncodeOption{avatar.WithWatermark(wm)}},
	} {
		p, err := store.storedPath(tc.a, tc.format, tc.opts)
		if err != nil {
			t.Fatal(err)
		}
		markup := tc.a.SVG()
		if err := disk.Put(ctx, p, []byte(markup)); err != nil {
			t.Fatal(err)
		}
		if err := cache.From(ctx).Put(ctx, "avatar_url_"+store.locationKey(p), p, time.Hour); err != nil {
			t.Fatal(err)
		}
		if st, err := store.CachedOrStore(ctx, tc.a, tc.format, tc.opts...); err == nil {
			t.Errorf("%s: a cache hit answered %s, which a write refuses", name, st.Path)
		}
	}
}

// TestDiskErrorsCarryNoKey hides what a disk can put in an error, the object
// key in its own message or in a nested one, and keeps the cause reachable.
func TestDiskErrorsCarryNoKey(t *testing.T) {
	cause := &url.Error{Op: "Put", URL: "https://bucket.s3.example/avatars/Jane_Doe_0123456789abcdef.png?sig=secret", Err: errors.New("503 for avatars/Jane_Doe_0123456789abcdef.png")}
	hidden := hidePath(cause)
	for _, leak := range []string{"Jane", "secret", "0123456789abcdef"} {
		if strings.Contains(hidden.Error(), leak) {
			t.Errorf("the hidden error carries %q: %q", leak, hidden)
		}
	}
	var urlErr *url.Error
	if !errors.As(hidden, &urlErr) || urlErr != cause {
		t.Error("the cause of the disk error is not reachable")
	}
	// A local error that wraps another one: the inner path is left out too,
	// and both stay reachable.
	nested := &fs.PathError{Op: "read", Path: "avatars/.avatar.tmp", Err: &fs.PathError{Op: "open", Path: "avatars/Jane_Doe.png", Err: fs.ErrPermission}}
	local := hidePath(nested)
	var inner *fs.PathError
	if strings.Contains(local.Error(), "Jane") || strings.Contains(local.Error(), "avatar.tmp") || !errors.Is(local, fs.ErrPermission) || !errors.As(local, &inner) || inner != nested {
		t.Errorf("a local error with a nested cause: %q", local)
	}
}

// TestOwnFileNeedsTheExactDirectory pins which files under the storage
// directory the cleanup treats as the package's: those directly in it, and
// those directly in an export directory nested in it, and no file in any
// other subdirectory.
func TestOwnFileNeedsTheExactDirectory(t *testing.T) {
	ctx, _ := testApp(t, WithExportDirectory("avatars/exports"))
	s := &Store{svc: serviceOf(ctx)}
	for path, want := range map[string]bool{
		"avatars/Jane_Doe_0123456789abcdef.png":       true,
		"avatars/exports/0123456789abcdef_small.png":  true,
		"avatars/exports/logo_sprite.png":             true,
		"avatars/exports/other/logo_sprite.png":       false,
		"avatars/exports/deeper/0123456789abcdef.png": false,
		"avatars/other/0123456789abcdef_small.png":    false,
		// Keys a disk would normalize to the package's own: never cleaned here.
		"avatars//Jane_Doe_0123456789abcdef.png":       false,
		"avatars/./Jane_Doe_0123456789abcdef.png":      false,
		"avatars/exports//0123456789abcdef_small.png":  false,
		"avatars/exports/./0123456789abcdef_small.png": false,
		"avatars/exports/../exports/logo_sprite.png":   false,
	} {
		if got := s.ownFile("avatars", path); got != want {
			t.Errorf("ownFile(avatars, %s) = %v, want %v", path, got, want)
		}
	}
}
