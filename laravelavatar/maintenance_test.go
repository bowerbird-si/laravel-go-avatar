package laravelavatar

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"iter"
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
	ctx, _ := testApp(t, WithMaxAge(time.Hour), WithMaxBytes(100))
	s := &Store{svc: serviceOf(ctx)}
	limit := s.svc.settings.scanLimit
	if limit != defaultMaintenanceScanLimit {
		t.Fatalf("scan limit = %d, want the default %d", limit, defaultMaintenanceScanLimit)
	}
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

func TestScanBudgetDoesNotLetAWritingRequestExceedQuota(t *testing.T) {
	t.Setenv("AVATAR_MAINTENANCE_SCAN_LIMIT", "1")
	ctx, disk := testApp(t, WithMaxBytes(4))
	s := Storage(ctx)
	const old = "avatars/old_0123456789abcdef.png"
	const fresh = "avatars/new_0123456789abcdef.png"
	if err := disk.Put(ctx, old, []byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := disk.Put(ctx, fresh, []byte("new")); err != nil {
		t.Fatal(err)
	}
	gone, err := s.enforceQuota(ctx, disk, []string{fresh})
	if !errors.Is(err, errMaintenanceScanLimit) || len(gone) != 1 || gone[0] != fresh {
		t.Errorf("quota = %v, %v, want a scan limit error and the new file removed", gone, err)
	}
	if _, err := disk.Stat(ctx, old); err != nil {
		t.Errorf("the existing file was not preserved: %v", err)
	}
	if _, err := disk.Stat(ctx, fresh); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the new file was not removed: %v", err)
	}
}
