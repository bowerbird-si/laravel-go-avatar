package laravelavatar_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
	"github.com/bowerbird-si/laravel-go-avatar/laravelavatar"
	"go.laravel.com/storage"
)

// The tests in this file are the targeted rechecks for the third release audits.

var small = avatar.ResponsiveSize{Name: "small", Width: 32, Height: 32, FontSize: 12}

// initialsThat builds the initials of every name with make, as a configured
// generator would.
func initialsThat(make func(name string) string) laravelavatar.Option {
	return laravelavatar.WithAvatar(avatar.Generator(avatar.InitialsFunc(func(name string, _ avatar.InitialsOptions) string {
		return make(name)
	})))
}

func countFiles(t *testing.T, ctx context.Context, dir string) int {
	t.Helper()
	n := 0
	for _, err := range storage.From(ctx).AllFiles(ctx, dir) {
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	return n
}

func TestBatchCreatesEveryAvatarBeforeWriting(t *testing.T) {
	// A name that cannot be an avatar fails at the initials step.
	app := newApp(t, nil, laravelavatar.WithMaxBytes(0), laravelavatar.WithSizes(small), initialsThat(func(name string) string {
		if name == "Bad" {
			return strings.Repeat("x", avatar.MaxInitialsBytes+1)
		}
		return "JD"
	}))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	if _, err := store.PutBatch(ctx, []string{"Ann Lee", "Bad"}, avatar.PNGFormat); err == nil {
		t.Fatal("a name that cannot be an avatar was stored")
	}
	if n := countFiles(t, ctx, "avatars"); n != 0 {
		t.Errorf("PutBatch wrote %d files before it found the bad name", n)
	}
	if _, err := store.BatchExport(ctx, []string{"Ann Lee", "Bad"}, avatar.PNGFormat, "small"); err == nil {
		t.Fatal("BatchExport accepted a name that cannot be an avatar")
	}
	if n := countFiles(t, ctx, "avatars"); n != 0 {
		t.Errorf("BatchExport wrote %d files before it found the bad name", n)
	}
}

func TestPartialResultsComeWithTheError(t *testing.T) {
	// Initials with a control byte are not safe for SVG: the first name's file
	// is written, the second's is not, and a third is never reached.
	app := newApp(t, nil, laravelavatar.WithMaxBytes(0), laravelavatar.WithSizes(small), initialsThat(func(name string) string {
		if strings.HasPrefix(name, "Bad") {
			return "B\x01D"
		}
		return "JD"
	}))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	names := []string{"Ann Lee", "Bad M4RKER", "Cy Day"}
	for name, call := range map[string]func() ([]laravelavatar.BatchItem, error){
		"PutBatch": func() ([]laravelavatar.BatchItem, error) {
			return store.PutBatch(ctx, names, avatar.SVGFormat)
		},
		"BatchExport": func() ([]laravelavatar.BatchItem, error) {
			return store.BatchExport(ctx, names, avatar.SVGFormat, "small")
		},
	} {
		items, err := call()
		if !errors.Is(err, avatar.ErrUnsafeSVG) || len(items) != 1 || items[0].Name != "Ann Lee" {
			t.Errorf("%s: %d items, %v; want Ann Lee's file and an error that wraps ErrUnsafeSVG", name, len(items), err)
			continue
		}
		if strings.Contains(err.Error(), "M4RKER") || strings.Contains(err.Error(), "Ann") {
			t.Errorf("%s: the error carries a name: %q", name, err)
		}
		if exists, _ := storage.From(ctx).Exists(ctx, items[0].Stored.Path); !exists {
			t.Errorf("%s: the item's file is not on the disk", name)
		}
	}
	// Both directories are "avatars" here: they hold Ann Lee's two files, one
	// per call, and nothing of the other names.
	if n := countFiles(t, ctx, "avatars"); n != 2 {
		t.Errorf("avatars holds %d files, want the two of Ann Lee", n)
	}
}

func TestQuotaReportsAFileItRemovedAtOnce(t *testing.T) {
	app := newApp(t, nil, laravelavatar.WithMaxBytes(1))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	st, err := store.Put(ctx, create(ctx, "Jane Doe"), avatar.PNGFormat)
	if !errors.Is(err, avatar.ErrLimitExceeded) || !strings.Contains(err.Error(), "removed 1 of the 1") {
		t.Fatalf("a cap of one byte: %v, want an error that wraps ErrLimitExceeded and names the removal", err)
	}
	if exists, _ := storage.From(ctx).Exists(ctx, st.Path); exists {
		t.Error("the file the cap removed is still there")
	}

	// Under the default cap the same call stores its file.
	app = newApp(t, nil)
	ctx = app.Context()
	st, err = laravelavatar.Storage(ctx).Put(ctx, create(ctx, "Jane Doe"), avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	if exists, _ := storage.From(ctx).Exists(ctx, st.Path); !exists {
		t.Error("a Stored without an error names no file")
	}
}

func TestCleanupKeepsFilesItDidNotName(t *testing.T) {
	old := time.Now().Add(-48 * time.Hour)
	app := newApp(t, nil, laravelavatar.WithMaxBytes(1<<20), laravelavatar.WithMaxAge(24*time.Hour))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	if _, err := store.Put(ctx, create(ctx, "Jane Doe"), avatar.PNGFormat); err != nil {
		t.Fatal(err)
	}
	app.writeFile(t, "avatars/notes.txt", []byte("notes"), old)
	app.writeFile(t, "avatars/photo.png", []byte("photo"), old)
	app.writeFile(t, "exports/photo.png", []byte("photo"), old)

	report, err := store.Cleanup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, removed := range append(append([]string{}, report.Old...), append(report.OverQuota, report.Duplicates...)...) {
		if strings.Contains(removed, "notes") || strings.Contains(removed, "photo") {
			t.Errorf("Cleanup removed a file the package did not name: %s", removed)
		}
	}
	if removed, err := store.CleanupAge(ctx, time.Hour); err != nil || len(removed) != 0 {
		t.Errorf("CleanupAge removed %q from the export directory: %v", removed, err)
	}
	for _, p := range []string{"avatars/notes.txt", "avatars/photo.png", "exports/photo.png"} {
		if exists, _ := storage.From(ctx).Exists(ctx, p); !exists {
			t.Errorf("%s was removed", p)
		}
	}
	if stats, _ := store.Stats(ctx); stats.Files != 1 {
		t.Errorf("Stats counts %d files, want the one the package wrote", stats.Files)
	}
}

func TestExportsRespectTheCapWhenDirectoriesOverlap(t *testing.T) {
	// Both directories are "avatars" by default: an export counts for the cap.
	shared := newApp(t, nil, laravelavatar.WithMaxBytes(1), laravelavatar.WithSizes(small))
	ctx := shared.Context()
	store := laravelavatar.Storage(ctx)
	items, err := store.BatchExport(ctx, []string{"Ann Lee"}, avatar.PNGFormat, "small")
	if !errors.Is(err, avatar.ErrLimitExceeded) || len(items) != 0 {
		t.Errorf("an export into the capped directory: %d items, %v; want an error that wraps ErrLimitExceeded", len(items), err)
	}
	if _, err := store.CachedKey(ctx, create(ctx, "Ann Lee"), avatar.PNGFormat, "small"); !errors.Is(err, avatar.ErrLimitExceeded) {
		t.Errorf("CachedKey into the capped directory: %v, want an error that wraps ErrLimitExceeded", err)
	}

	// A separate export directory is not capped.
	separate := newApp(t, nil, laravelavatar.WithMaxBytes(1), laravelavatar.WithSizes(small), laravelavatar.WithExportDirectory("exports"))
	ctx = separate.Context()
	items, err = laravelavatar.Storage(ctx).BatchExport(ctx, []string{"Ann Lee"}, avatar.PNGFormat, "small")
	if err != nil || len(items) != 1 {
		t.Errorf("an export into its own directory: %d items, %v", len(items), err)
	}
}

func TestStoredSVGIsCheckedBeforeItAnswers(t *testing.T) {
	const replaced = `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`
	app := newApp(t, nil, laravelavatar.WithSizes(small))
	ctx := app.Context()
	store := laravelavatar.Storage(ctx)
	a := create(ctx, "Jane Doe")
	disk := storage.From(ctx)

	key, err := store.CachedKey(ctx, a, avatar.SVGFormat, "small")
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.Put(ctx, key, []byte(replaced)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CachedKey(ctx, a, avatar.SVGFormat, "small"); !errors.Is(err, avatar.ErrUnsafeSVG) {
		t.Errorf("a replaced SVG: %v, want an error that wraps ErrUnsafeSVG", err)
	}

	stored, err := store.CachedOrStore(ctx, a, avatar.SVGFormat)
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.Put(ctx, stored.Path, []byte(replaced)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CachedOrStore(ctx, a, avatar.SVGFormat); !errors.Is(err, avatar.ErrUnsafeSVG) {
		t.Errorf("a replaced SVG on a cache hit: %v, want an error that wraps ErrUnsafeSVG", err)
	}

	// A raster is not read back.
	pngKey, err := store.CachedKey(ctx, a, avatar.PNGFormat, "small")
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.Put(ctx, pngKey, []byte("not a png")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CachedKey(ctx, a, avatar.PNGFormat, "small"); err != nil {
		t.Errorf("a raster was read back: %v", err)
	}
}

func TestWriteErrorsCarryNoPath(t *testing.T) {
	// The first application tells where the second one's write must fail: a
	// directory in the place of the file. The file name holds the name.
	first := newApp(t, nil)
	st, err := laravelavatar.Storage(first.Context()).Put(first.Context(), create(first.Context(), "Jane Doe"), avatar.PNGFormat)
	if err != nil {
		t.Fatal(err)
	}
	second := newApp(t, nil)
	ctx := second.Context()
	if err := storage.From(ctx).MakeDirectory(ctx, st.Path); err != nil {
		t.Fatal(err)
	}
	_, err = laravelavatar.Storage(ctx).Put(ctx, create(ctx, "Jane Doe"), avatar.PNGFormat)
	var pathErr *fs.PathError
	var linkErr *os.LinkError
	var cause error
	switch {
	case errors.As(err, &pathErr):
		cause = pathErr.Err
		if pathErr.Path != "<file>" {
			t.Errorf("the path of the failing write is not hidden: %q", pathErr.Path)
		}
	case errors.As(err, &linkErr):
		cause = linkErr.Err
		if linkErr.Old != "<file>" || linkErr.New != "<file>" {
			t.Errorf("the paths of the failing rename are not hidden: %q, %q", linkErr.Old, linkErr.New)
		}
	default:
		t.Fatalf("a failing write: %v, want a filesystem error whose path is hidden", err)
	}
	if cause == nil || !errors.Is(err, cause) {
		t.Errorf("the cause of the write error was lost: %v", err)
	}
	if strings.Contains(err.Error(), "Jane") {
		t.Errorf("the write error carries the name: %q", err)
	}
}

func TestBase64CacheKeySeparatesAdjacentFontSizes(t *testing.T) {
	// Two sizes PHP's rounded formatting cannot tell apart render at
	// different scales, so each must find its own cached image.
	app := newApp(t, nil)
	ctx := app.Context()
	keys := map[string]bool{}
	for _, size := range []float64{6.591796710526315, 6.591796710526316} {
		a, err := create(ctx, "Jane Doe").With(avatar.FontSize(size))
		if err != nil {
			t.Fatal(err)
		}
		cached, err := laravelavatar.Base64(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		if direct, err := a.DataURI(avatar.PNGFormat); err != nil || cached != direct {
			t.Errorf("font size %v: the cached image differs from a fresh render: %v", size, err)
		}
		keys["avatar_"+a.CacheKey()] = true
	}
	if len(keys) != 2 {
		t.Errorf("%d cache keys for two font sizes, want 2", len(keys))
	}
}
