package laravelavatar

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"math"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
	"go.laravel.com/storage"
)

type countingDisk struct {
	entries, ignoreBefore int
	listed, stats, scans  int
	reads, deletes        int
}

func (d *countingDisk) AllFiles(_ context.Context, dir string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		d.scans++
		for i := range d.entries {
			d.listed++
			name := fmt.Sprintf("%s/Name_%016x.png", dir, i)
			if i < d.ignoreBefore {
				name = fmt.Sprintf("%s/other/%016x.png", dir, i)
			}
			if !yield(name, nil) {
				return
			}
		}
	}
}

func (d *countingDisk) Stat(_ context.Context, _ string) (storage.Metadata, error) {
	d.stats++
	return storage.Metadata{Size: 64, LastModified: time.Unix(1, 0)}, nil
}

func (d *countingDisk) Delete(_ context.Context, _ string) error {
	d.deletes++
	return nil
}

func (d *countingDisk) Get(_ context.Context, p string) ([]byte, error) {
	d.reads++
	return []byte(p), nil
}

func TestMaintenanceScanBudget(t *testing.T) {
	const limit = 4096
	ctx, _ := testApp(t, WithMaxAge(time.Hour), WithMaxBytes(100), WithMaintenanceScanLimit(limit))
	s := Storage(ctx)
	for _, ignore := range []int{0, limit * 4} {
		t.Run(fmt.Sprintf("ignore %d", ignore), func(t *testing.T) {
			newDisk := func() *countingDisk { return &countingDisk{entries: limit * 4, ignoreBefore: ignore} }
			check := func(d *countingDisk, err error) {
				t.Helper()
				if !errors.Is(err, avatar.ErrLimitExceeded) {
					t.Errorf("error = %v, want ErrLimitExceeded", err)
				}
				if wantStats := limit - min(ignore, limit); d.scans != 1 || d.listed != limit+1 || d.stats != wantStats || d.reads != 0 || d.deletes != 0 {
					t.Errorf("work = %+v, want one scan with %d yields, %d stat calls, no reads or deletes", d, limit+1, wantStats)
				}
			}
			d := newDisk()
			report, err := s.cleanup(ctx, d)
			check(d, err)
			if len(report.Old)+len(report.OverQuota)+len(report.Duplicates) != 0 {
				t.Errorf("cleanup returned a partial report: %+v", report)
			}
			d = newDisk()
			stats, err := s.stats(ctx, d)
			check(d, err)
			if stats.Files != 0 || stats.Bytes != 0 || len(stats.ByFormat) != 0 {
				t.Errorf("stats published partial totals: %+v", stats)
			}
		})
	}
}

func TestMaintenanceReusesTheScanAtTheLimit(t *testing.T) {
	t.Setenv("AVATAR_MAINTENANCE_SCAN_LIMIT", "3")
	ctx, _ := testApp(t, WithMaxAge(0), WithMaxBytes(128))
	s := &Store{svc: serviceOf(ctx)}
	d := &countingDisk{entries: 3}
	stats, err := s.stats(ctx, d)
	if err != nil || stats.Files != 3 || stats.Bytes != 192 || stats.ByFormat["png"] != 3 ||
		d.scans != 1 || d.stats != 3 {
		t.Fatalf("exact-limit stats = %+v, %v, disk work %+v", stats, err, d)
	}
	d = &countingDisk{entries: 3}
	report, err := s.cleanup(ctx, d)
	if err != nil || len(report.OverQuota) != 2 || d.scans != 1 || d.stats != 3 || d.deletes != 2 || d.reads != 1 {
		t.Errorf("exact-limit cleanup = %+v, %v, disk work %+v", report, err, d)
	}
}

func TestMaintenanceScanLimitDefaultsToUnbounded(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []Option
	}{
		{name: "default"},
		{name: "opt out", opts: []Option{WithMaintenanceScanLimit(0)}},
		{name: "large budget", opts: []Option{WithMaintenanceScanLimit(math.MaxInt)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := testApp(t, tc.opts...)
			d := &countingDisk{entries: 4100}
			stats, err := Storage(ctx).stats(ctx, d)
			if err != nil || stats.Files != d.entries || d.stats != d.entries {
				t.Fatalf("stats = %+v, %v, disk work %+v", stats, err, d)
			}
		})
	}
}

func TestMaintenanceScanBudgetAppliesToCleanupAge(t *testing.T) {
	ctx, disk := testApp(t, WithMaintenanceScanLimit(1), WithClock(func() time.Time {
		return time.Now().Add(48 * time.Hour)
	}))
	const old = "avatars/0123456789abcdef.png"
	for _, p := range []string{old, "avatars/other.txt"} {
		if err := disk.Put(ctx, p, []byte(p)); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := Storage(ctx).CleanupAge(ctx, time.Hour)
	if !errors.Is(err, errMaintenanceScanLimit) || len(removed) != 0 {
		t.Fatalf("CleanupAge = %v, %v", removed, err)
	}
	if ok, err := disk.Exists(ctx, old); err != nil || !ok {
		t.Fatalf("old export missing after budget error: %v", err)
	}
}

func TestScanBudgetDoesNotLetAWritingRequestExceedQuota(t *testing.T) {
	ctx, disk := testApp(t, WithMaxBytes(4), WithMaintenanceScanLimit(1))
	s := Storage(ctx)
	existing, err := From(ctx).Create("Existing")
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := From(ctx).Create("Fresh")
	if err != nil {
		t.Fatal(err)
	}
	oldPath, err := s.storedPath(existing, avatar.PNGFormat, nil)
	if err != nil {
		t.Fatal(err)
	}
	freshPath, err := s.storedPath(fresh, avatar.PNGFormat, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.Put(ctx, oldPath, []byte("old")); err != nil {
		t.Fatal(err)
	}
	// The first placement overwrites a pre-existing key. Only the second key
	// was absent at the start of this operation, so only it can roll back.
	items, err := s.PutBatch(ctx, []string{"Existing", "Fresh"}, avatar.PNGFormat)
	if !errors.Is(err, errMaintenanceScanLimit) || len(items) != 1 || items[0].Stored.Path != oldPath {
		t.Errorf("batch = %v, %v, want the existing key and a scan limit error", items, err)
	}
	if _, err := disk.Stat(ctx, oldPath); err != nil {
		t.Errorf("the existing key was not preserved: %v", err)
	}
	if _, err := disk.Stat(ctx, freshPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the new key was not rolled back: %v", err)
	}
}

func TestCappedWriteChecksTheCleanupLockBeforeWriting(t *testing.T) {
	ctx, disk := testApp(t, WithMaxBytes(1<<20), WithMaintenanceScanLimit(8))
	s := Storage(ctx)
	a, err := From(ctx).Create("New")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.storedPath(a, avatar.PNGFormat, nil)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := s.acquireCleanupLock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.release(ctx)
	if _, err := s.Put(ctx, a, avatar.PNGFormat); !errors.Is(err, ErrCleanupInProgress) {
		t.Fatalf("Put while cleanup holds the lock = %v, want ErrCleanupInProgress", err)
	}
	if ok, err := disk.Exists(ctx, p); err != nil || ok {
		t.Errorf("Put touched disk without the lock: found %v, error %v", ok, err)
	}
}

func TestStaleQuotaWriterCannotRollBackSuccessorsFile(t *testing.T) {
	now := time.Now()
	const capBytes = 1 << 20
	ctx, disk := testApp(t, WithMaxBytes(capBytes), WithMaintenanceScanLimit(1),
		WithClock(func() time.Time { return now }))
	s := Storage(ctx)
	a, err := From(ctx).Create("Shared key")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.storedPath(a, avatar.PNGFormat, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Writer 1 observes an absent key and stalls after its disk write.
	first, err := s.beginCappedWrite(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	defer first.release(ctx)
	fresh, err := s.rollbackCandidate(ctx, disk, p, first)
	if err != nil || !fresh {
		t.Fatalf("first writer's key = fresh %v, error %v", fresh, err)
	}
	firstBytes := []byte("first writer")
	if err := putEncoded(ctx, disk, p, firstBytes, first); err != nil {
		t.Fatal(err)
	}

	// Simulate lease expiry in the cache (its clock is separate from the
	// package's injected clock), then let Writer 2 acquire a distinct owner.
	now = now.Add(cleanupLeaseTTL + time.Second)
	if err := first.lock.ForceRelease(ctx); err != nil {
		t.Fatal(err)
	}
	stored, err := s.Put(ctx, a, avatar.PNGFormat)
	if err != nil || stored.Path != p {
		t.Fatalf("second writer = %v, %v, want successful write to the same key", stored, err)
	}
	want, err := disk.Get(ctx, p)
	if err != nil || bytes.Equal(want, firstBytes) {
		t.Fatalf("second writer did not replace the first bytes: %v", err)
	}
	if err := disk.Put(ctx, "avatars/Overquota_0123456789abcdef.png", make([]byte, capBytes)); err != nil {
		t.Fatal(err)
	}

	// Writer 1 resumes under the stale lease. It must take a new lock for
	// maintenance and never roll back the key from its old lease.
	gone, err := s.enforceQuota(ctx, disk, []string{p}, []string{p}, first)
	if !errors.Is(err, errMaintenanceScanLimit) || len(gone) != 0 {
		t.Errorf("stale quota enforcement = removed %v, %v, want only a scan limit error", gone, err)
	}
	got, err := disk.Get(ctx, p)
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("first writer damaged the second writer's file: %v", err)
	}
}

type afterDeleteDisk struct {
	*storage.Disk
	afterDelete func()
}

func (d afterDeleteDisk) Delete(ctx context.Context, p string) error {
	err := d.Disk.Delete(ctx, p)
	d.afterDelete()
	return err
}

func TestQuotaRollbackRechecksLeaseBeforeEachDelete(t *testing.T) {
	now := time.Now()
	ctx, disk := testApp(t, WithMaxBytes(4), WithMaintenanceScanLimit(1),
		WithClock(func() time.Time { return now }))
	s := Storage(ctx)
	lease, err := s.beginCappedWrite(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.release(ctx)
	files := []string{"avatars/First_0123456789abcdef.png", "avatars/Second_0123456789abcdef.png"}
	for _, p := range files {
		if err := putEncoded(ctx, disk, p, []byte("new"), lease); err != nil {
			t.Fatal(err)
		}
	}
	expiringDisk := afterDeleteDisk{disk, func() {
		now = now.Add(cleanupLeaseTTL)
	}}
	gone, err := s.enforceQuota(ctx, expiringDisk, files, files, lease)
	if !errors.Is(err, errMaintenanceScanLimit) || len(gone) != 1 || gone[0] != files[0] {
		t.Errorf("quota = %v, %v, want the first rollback only and a scan limit error", gone, err)
	}
	got, err := disk.Get(ctx, files[1])
	if err != nil || string(got) != "new" {
		t.Errorf("rollback deleted another file after lease expiry: %q, %v", got, err)
	}
}

func TestCleanupLeaseChecksClockAndOwner(t *testing.T) {
	now := time.Now()
	ctx, _ := testApp(t, WithClock(func() time.Time { return now }))
	s := Storage(ctx)
	first, err := s.acquireCleanupLock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer first.release(ctx)
	if !first.stillOwned(ctx) {
		t.Fatal("fresh lease did not report ownership")
	}
	now = first.acquiredAt.Add(cleanupLeaseTTL - cleanupLeaseMargin)
	if first.stillOwned(ctx) {
		t.Error("lease remained usable at the safety cutoff")
	}
	now = first.acquiredAt.Add(-time.Second)
	if first.stillOwned(ctx) {
		t.Error("lease remained usable after the clock moved backwards")
	}
	now = first.acquiredAt
	first.release(ctx)
	second, err := s.acquireCleanupLock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer second.release(ctx)
	if first.stillOwned(ctx) || !second.stillOwned(ctx) {
		t.Error("owner check did not distinguish original and replacement locks")
	}
	second.release(ctx)
	if first.stillOwned(ctx) {
		t.Error("the old lease became usable again after the successor released it")
	}
}

func TestAPIPreservesCacheHitsWhenQuotaScanExceedsBudget(t *testing.T) {
	ctx, disk := testApp(t, WithMaxBytes(1<<20), WithMaintenanceScanLimit(1),
		WithExportDirectory("exports"), WithSizes(avatar.ResponsiveSize{Name: "small", Width: 32, Height: 32}))
	s := Storage(ctx)
	a, err := From(ctx).Create("Existing")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.API(ctx, a, avatar.PNGFormat, ""); err != nil {
		t.Fatal(err)
	}
	// Make the storage directory over quota and over budget after the first
	// successful response. The second call should only hit its existing keys.
	extra := bytes.Repeat([]byte{1}, 1<<20)
	if err := disk.Put(ctx, "avatars/Other_0123456789abcdef.png", extra); err != nil {
		t.Fatal(err)
	}
	before := map[string][]byte{}
	for _, dir := range []string{"avatars", "exports"} {
		for p, err := range disk.AllFiles(ctx, dir) {
			if err != nil {
				t.Fatal(err)
			}
			before[p], err = disk.Get(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(before) != 3 {
		t.Fatalf("want stored avatar, responsive export and quota filler, got %d files", len(before))
	}
	if _, err := s.API(ctx, a, avatar.PNGFormat, ""); !errors.Is(err, errMaintenanceScanLimit) {
		t.Fatalf("cached API call = %v, want a scan limit error", err)
	}
	for p, want := range before {
		got, err := disk.Get(ctx, p)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("cache hit changed or removed %s: %v", p, err)
		}
	}
}
