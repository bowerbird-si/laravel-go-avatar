package laravelavatar

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
	"go.laravel.com/cache"
	"go.laravel.com/storage"
)

// cleanupLockName is the cache lock that lets one cleanup run at a time across
// every process that shares the cache store.
const cleanupLockName = "avatar-storage-cleanup"

// fileInfo is a stored file as the cleanup sees it.
type fileInfo struct {
	Path     string
	Size     int64
	Modified time.Time
}

// A maintenance scan is all or nothing: a partial listing cannot prove the
// total size or which copy of a file is the oldest.
var errMaintenanceScanLimit = fmt.Errorf("%w: maintenance scan budget exhausted", avatar.ErrLimitExceeded)

// list returns a bounded snapshot of files the package could have written.
func (s *Store) list(ctx context.Context, disk scanDisk, dir string) ([]fileInfo, error) {
	var files []fileInfo
	err := s.eachOwnFile(ctx, disk, dir, s.svc.settings.scanLimit, func(f fileInfo) error {
		files = append(files, f)
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(files, func(a, b fileInfo) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

type scanDisk interface {
	AllFiles(context.Context, string) iter.Seq2[string, error]
	Stat(context.Context, string) (storage.Metadata, error)
}

// eachOwnFile visits files as the disk lists them. A positive budget counts
// every entry, including ones we don't own and files that disappear before
// Stat. One lookahead detects exhaustion without inspecting that entry.
func (s *Store) eachOwnFile(ctx context.Context, disk scanDisk, dir string, limit int, fn func(fileInfo) error) error {
	seen := 0
	for p, err := range disk.AllFiles(ctx, dir) {
		if err != nil {
			return hidePath(err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if limit > 0 && seen == limit {
			return fmt.Errorf("%w after %d entries", errMaintenanceScanLimit, limit)
		}
		seen++
		if !s.ownFile(dir, p) {
			continue
		}
		meta, err := disk.Stat(ctx, p)
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed since the listing
		}
		if err != nil {
			return hidePath(err)
		}
		if err := fn(fileInfo{Path: p, Size: meta.Size, Modified: meta.LastModified}); err != nil {
			return err
		}
	}
	return nil
}

// ownFile reports whether p, listed under dir, is a file this package writes:
// it lies directly in one of the package's two directories, and its name is
// the one the package gives a file there. In the storage directory that is
// <storage name>_<file id>.<ext>; in the export directory
// <file id>[_<size name>].<ext> and <sanitized name>_sprite.<ext> with a
// raster extension, a sprite sheet being a raster. Any other file under dir,
// in a subdirectory of either or elsewhere, is not the package's. The key is
// read as it is listed, never cleaned: a disk can normalize "avatars//x" to
// "avatars/x", so such a key would be counted twice and deleted under a
// name the package never wrote.
func (s *Store) ownFile(dir, p string) bool {
	if !strings.HasPrefix(p, dir+"/") {
		return false
	}
	directory, name := path.Split(p)
	dot := strings.LastIndexByte(name, '.')
	if dot < 1 {
		return false
	}
	base, ext := name[:dot], name[dot+1:]
	if !knownExtension(ext) {
		return false
	}
	if directory == s.svc.settings.directory+"/" && storageNamed(base) {
		return true
	}
	return directory == s.svc.settings.exportDir+"/" && exportNamed(base, ext)
}

// knownExtension reports whether ext is that of a format the package writes.
func knownExtension(ext string) bool {
	return ext == "png" || ext == "jpg" || ext == "webp" || ext == "svg"
}

// storageNamed reports whether base is a storage file's name without its
// extension: <storage name>_<file id>.
func storageNamed(base string) bool {
	return len(base) >= 17 && base[len(base)-17] == '_' && isFileID(base[len(base)-16:]) && storageNameOK(base[:len(base)-17])
}

// storageNameOK reports whether s is what [storageName] makes of a name: at
// most 100 letters, digits, "-" or "_".
func storageNameOK(s string) bool {
	if len(s) > 100 {
		return false
	}
	for i := range len(s) {
		if c := s[i]; !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// exportNamed reports whether a file called base with the extension ext is
// one the package exports: <file id>[_<size name>], or <sanitized name>_sprite
// with a raster extension, since a sprite sheet is a raster.
func exportNamed(base, ext string) bool {
	if isFileID(base) {
		return true
	}
	if id, size, ok := strings.Cut(base, "_"); ok && isFileID(id) && avatar.ValidSizeName(size) {
		return true
	}
	prefix, ok := strings.CutSuffix(base, "_sprite")
	return ok && prefix != "" && ext != "svg" && avatar.SanitizeFilename(prefix) == prefix
}

// isFileID reports whether s is sixteen lowercase hex characters.
func isFileID(s string) bool {
	if len(s) != 16 {
		return false
	}
	for i := range len(s) {
		if c := s[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// totalBytes sums the sizes of the storage directory's files, reading the
// listing as a stream, and stops at math.MaxInt64.
func (s *Store) totalBytes(ctx context.Context, disk scanDisk) (int64, error) {
	var total int64
	err := s.eachOwnFile(ctx, disk, s.svc.settings.directory, 0, func(f fileInfo) error {
		total = addBytes(total, f.Size)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

// addBytes adds size to total, staying at math.MaxInt64 past it.
func addBytes(total, size int64) int64 {
	if size > math.MaxInt64-total {
		return math.MaxInt64
	}
	return total + size
}

// CleanupAge removes the export directory's files older than maxAge, PHP's
// HDAvatarResponse::cleanup. A maxAge of zero or less removes nothing. Like
// [Store.Cleanup], it runs under the cleanup lock, and it only sees files
// the package could have written there; any other file stays. The same
// maintenance scan budget applies.
func (s *Store) CleanupAge(ctx context.Context, maxAge time.Duration) ([]string, error) {
	if maxAge <= 0 {
		return nil, nil
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return nil, err
	}
	return s.underCleanupLock(ctx, func() ([]string, error) {
		files, err := s.list(ctx, disk, s.svc.settings.exportDir)
		if err != nil {
			return nil, err
		}
		_, removed, err := s.removeOlder(ctx, disk, files, maxAge)
		return removed, err
	})
}

// underCleanupLock runs work while holding the cleanup lock, so one cleanup
// runs at a time across the processes that share the cache store. When
// another holds the lock, work does not run and [ErrCleanupInProgress] is
// returned.
func (s *Store) underCleanupLock(ctx context.Context, work func() ([]string, error)) ([]string, error) {
	lease, err := s.acquireCleanupLock(ctx)
	if err != nil {
		return nil, err
	}
	defer lease.release(ctx)
	return work()
}

const (
	cleanupLeaseTTL    = 10 * time.Minute
	cleanupLeaseMargin = time.Minute
)

type cleanupLease struct {
	lock       *cache.AtomicLock
	clock      func() time.Time
	acquiredAt time.Time
	ttl        time.Duration
}

func (l *cleanupLease) stillOwned(ctx context.Context) bool {
	if l == nil || !l.withinWindow() {
		return false
	}
	owned, err := l.lock.IsOwned(ctx)
	// The ownership probe itself may block, so also check the clock after it.
	return err == nil && owned && l.withinWindow()
}

func (l *cleanupLease) withinWindow() bool {
	now := l.clock()
	return !now.Before(l.acquiredAt) && now.Before(l.acquiredAt.Add(l.ttl-cleanupLeaseMargin))
}

func (l *cleanupLease) release(ctx context.Context) {
	if l != nil {
		_, _ = l.lock.Release(ctx)
	}
}

func (s *Store) acquireCleanupLock(ctx context.Context) (*cleanupLease, error) {
	c, err := s.svc.cache(ctx)
	if err != nil {
		return nil, err
	}
	lock := c.Lock(cleanupLockName, cleanupLeaseTTL)
	// Start the window before the acquisition round trip, conservatively.
	acquiredAt := s.svc.settings.clock()
	acquired, err := lock.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, ErrCleanupInProgress
	}
	return &cleanupLease{lock: lock, acquiredAt: acquiredAt, ttl: cleanupLeaseTTL, clock: s.svc.settings.clock}, nil
}

// deleteFile removes a file that was just listed. One that is gone already
// counts as not removed.
func deleteFile(ctx context.Context, disk maintenanceDisk, p string) (bool, error) {
	err := disk.Delete(ctx, p)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, hidePath(err)
}

// removeOlder removes expired files and compacts the snapshot to its survivors.
func (s *Store) removeOlder(ctx context.Context, disk maintenanceDisk, files []fileInfo, maxAge time.Duration) (survivors []fileInfo, removed []string, err error) {
	if maxAge <= 0 {
		return files, nil, nil
	}
	cutoff := s.svc.settings.clock().Add(-maxAge)
	survivors = files[:0]
	for _, f := range files {
		if !f.Modified.Before(cutoff) {
			survivors = append(survivors, f)
			continue
		}
		gone, err := deleteFile(ctx, disk, f.Path)
		if err != nil {
			return nil, removed, err
		}
		if gone {
			removed = append(removed, f.Path)
		}
	}
	return survivors, removed, nil
}

type maintenanceDisk interface {
	scanDisk
	Delete(context.Context, string) error
	Get(context.Context, string) ([]byte, error)
}

// CleanupReport lists what [Store.Cleanup] removed, in the order it ran.
type CleanupReport struct {
	Old        []string
	OverQuota  []string
	Duplicates []string
}

// Cleanup brings the storage directory back within its limits, PHP's
// StorageOptimization::performCleanup: files past the max age go first, then
// the largest files until at most 80% of the cap remains, then duplicate
// contents, of which the oldest copy stays. A cap of zero or less skips the
// quota step. One cleanup runs at a time across the processes sharing the
// cache store; another that is running returns [ErrCleanupInProgress]. It
// only sees files the package could have written in the storage directory:
// any other file there is never counted, removed or taken for a duplicate.
// If the maintenance scan budget is exceeded, it returns an error wrapping
// [avatar.ErrLimitExceeded] before deleting anything. Set a budget with
// [WithMaintenanceScanLimit] or AVATAR_MAINTENANCE_SCAN_LIMIT. Zero, the
// default, leaves the scan unbounded.
func (s *Store) Cleanup(ctx context.Context) (CleanupReport, error) {
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return CleanupReport{}, err
	}
	return s.cleanup(ctx, disk)
}

func (s *Store) cleanup(ctx context.Context, disk maintenanceDisk) (CleanupReport, error) {
	report := CleanupReport{}
	_, err := s.underCleanupLock(ctx, func() ([]string, error) {
		var err error
		report, err = s.cleanupLocked(ctx, disk)
		return nil, err
	})
	return report, err
}

func (s *Store) cleanupLocked(ctx context.Context, disk maintenanceDisk) (report CleanupReport, err error) {
	files, err := s.list(ctx, disk, s.svc.settings.directory)
	if err != nil {
		return report, err
	}
	if files, report.Old, err = s.removeOlder(ctx, disk, files, s.svc.settings.maxAge); err != nil {
		return report, err
	}
	if files, report.OverQuota, err = s.removeOverQuota(ctx, disk, files); err != nil {
		return report, err
	}
	report.Duplicates, err = s.removeDuplicates(ctx, disk, files)
	return report, err
}

// removeOverQuota deletes the largest files until at most 80% of the cap is
// left. It returns the surviving files in path order for duplicate detection.
func (s *Store) removeOverQuota(ctx context.Context, disk maintenanceDisk, files []fileInfo) (survivors []fileInfo, removed []string, err error) {
	limit := s.svc.settings.maxBytes
	if limit <= 0 {
		return files, nil, nil
	}
	var total int64
	for _, f := range files {
		total = addBytes(total, f.Size)
	}
	if total <= limit {
		return files, nil, nil
	}
	slices.SortFunc(files, func(a, b fileInfo) int {
		if c := cmp.Compare(b.Size, a.Size); c != 0 {
			return c // largest first
		}
		return strings.Compare(a.Path, b.Path)
	})
	target := limit - limit/5
	for len(files) > 0 && total > target {
		f := files[0]
		gone, err := deleteFile(ctx, disk, f.Path)
		if err != nil {
			return nil, removed, err
		}
		// If another process already removed it, it no longer counts either.
		files = files[1:]
		total -= f.Size
		if gone {
			removed = append(removed, f.Path)
		}
	}
	slices.SortFunc(files, func(a, b fileInfo) int { return strings.Compare(a.Path, b.Path) })
	return files, removed, nil
}

// removeDuplicates deletes files with the same content as a file that comes
// before them in path order, unless the earlier file is newer: of duplicates,
// the oldest stays, and of two with one modification time, the first in path
// order. Files larger than [avatar.MaxDuplicateHashBytes] are not compared.
func (s *Store) removeDuplicates(ctx context.Context, disk maintenanceDisk, files []fileInfo) ([]string, error) {
	kept := map[string]fileInfo{}
	var removed []string
	for _, f := range files {
		if f.Size > avatar.MaxDuplicateHashBytes {
			continue
		}
		content, err := disk.Get(ctx, f.Path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return removed, hidePath(err)
		}
		hash := contentDigest(content)
		earlier, seen := kept[hash]
		if !seen {
			kept[hash] = f
			continue
		}
		if f.Modified.Before(earlier.Modified) {
			// The file listed earlier is newer: it goes, and this one stays.
			gone, err := deleteFile(ctx, disk, earlier.Path)
			if err != nil {
				return removed, err
			}
			if gone {
				removed = append(removed, earlier.Path)
			}
			kept[hash] = f
			continue
		}
		gone, err := deleteFile(ctx, disk, f.Path)
		if err != nil {
			return removed, err
		}
		if gone {
			removed = append(removed, f.Path)
		}
	}
	return removed, nil
}

// contentDigest identifies a file's contents for the duplicate cleanup.
func contentDigest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// OptimizeReport is what [Store.Optimize] returns.
type OptimizeReport struct {
	Before       StorageStats
	After        StorageStats
	FilesRemoved int
	BytesSaved   int64
	PercentSaved float64
}

// Optimize runs a cleanup and reports what it saved, PHP's
// HDAvatar::optimizeStorage.
func (s *Store) Optimize(ctx context.Context) (OptimizeReport, error) {
	before, err := s.Stats(ctx)
	if err != nil {
		return OptimizeReport{}, err
	}
	report, err := s.Cleanup(ctx)
	if err != nil {
		return OptimizeReport{}, err
	}
	after, err := s.Stats(ctx)
	if err != nil {
		return OptimizeReport{}, err
	}
	saved := before.Bytes - after.Bytes
	return OptimizeReport{
		Before: before, After: after,
		FilesRemoved: len(report.Old) + len(report.OverQuota) + len(report.Duplicates),
		BytesSaved:   saved,
		PercentSaved: percent(saved, before.Bytes),
	}, nil
}

// StorageStats describes the storage directory.
type StorageStats struct {
	Files        int
	Bytes        int64
	ByFormat     map[string]int
	LimitBytes   int64
	UsagePercent float64
}

// Stats measures the storage directory from the disk itself, as PHP's
// getStorageStatistics reports cached counters. If the maintenance scan
// budget is exceeded, it returns no totals and an error wrapping
// [avatar.ErrLimitExceeded].
func (s *Store) Stats(ctx context.Context) (StorageStats, error) {
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return StorageStats{}, err
	}
	return s.stats(ctx, disk)
}

func (s *Store) stats(ctx context.Context, disk scanDisk) (StorageStats, error) {
	stats := StorageStats{ByFormat: map[string]int{}, LimitBytes: max(s.svc.settings.maxBytes, 0)}
	err := s.eachOwnFile(ctx, disk, s.svc.settings.directory, s.svc.settings.scanLimit, func(f fileInfo) error {
		stats.Files++
		stats.Bytes = addBytes(stats.Bytes, f.Size)
		stats.ByFormat[strings.TrimPrefix(path.Ext(f.Path), ".")]++
		return nil
	})
	if err != nil {
		return StorageStats{}, err
	}
	if stats.LimitBytes > 0 {
		stats.UsagePercent = percent(stats.Bytes, stats.LimitBytes)
	}
	return stats, nil
}

// AvatarInfo describes an avatar and the package's configuration, PHP's
// HDAvatar::getAvatarInfo. Unlike PHP, the initials are the avatar's.
type AvatarInfo struct {
	Name         string
	Initials     string
	Width        int
	Height       int
	FontSize     float64
	Background   string
	Foreground   string
	Shape        avatar.Shape
	Border       avatar.BorderStyle
	Hash         string
	HD           bool
	CacheEnabled bool
	Disk         string
	Directory    string
	Sizes        []string
	Estimates    avatar.FileSizeEstimates
}

// Info returns the avatar's description; see [AvatarInfo].
func (s *Store) Info(ctx context.Context, a avatar.Avatar) AvatarInfo {
	sizes := make([]string, 0, len(s.svc.settings.sizes))
	for _, size := range s.svc.settings.sizes {
		sizes = append(sizes, size.Name)
	}
	return AvatarInfo{
		Name: a.Name(), Initials: a.Initials(),
		Width: a.Width(), Height: a.Height(), FontSize: a.FontSize(),
		Background: a.Background(), Foreground: a.Foreground(), Shape: a.Shape(), Border: a.Border(),
		Hash: a.ContentHash(), HD: s.svc.settings.hd, CacheEnabled: s.svc.settings.cacheOn,
		Disk: s.svc.settings.disk, Directory: s.svc.settings.directory, Sizes: sizes,
		Estimates: a.EstimateFileSizes(),
	}
}

// APIPayload is the JSON shape of [Store.API], PHP's HDAvatar::apiResponse.
type APIPayload struct {
	Success   bool      `json:"success"`
	Data      APIData   `json:"data"`
	Timestamp time.Time `json:"timestamp"`
}

// APIData is the "data" object of an [APIPayload].
type APIData struct {
	Avatar   APIAvatar   `json:"avatar"`
	Metadata APIMetadata `json:"metadata"`
}

// APIAvatar is the "avatar" object of an [APIPayload].
type APIAvatar struct {
	Name           string            `json:"name"`
	Initials       string            `json:"initials"`
	URL            string            `json:"url"`
	Placeholder    string            `json:"placeholder"`
	ResponsiveURLs map[string]string `json:"responsive_urls"`
}

// APIMetadata is the "metadata" object of an [APIPayload].
type APIMetadata struct {
	Size       string     `json:"size"`
	Format     string     `json:"format"`
	Dimensions Dimensions `json:"dimensions"`
	Hash       string     `json:"hash"`
	CacheKey   string     `json:"cache_key"`
}

// Dimensions is a width and a height in pixels.
type Dimensions struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// API builds the JSON payload of an avatar for an API endpoint: the stored
// file, a blurred placeholder and the files per responsive size. A size that
// is not a responsive size leaves the avatar's dimensions, as in PHP. On a
// disk without public URLs the fields hold the file paths instead. The call
// fails with an error that wraps [avatar.ErrLimitExceeded] when the cap took
// a file the payload would name.
func (s *Store) API(ctx context.Context, a avatar.Avatar, format avatar.Format, size string) (APIPayload, error) {
	sized, err := s.resize(a, size)
	if err != nil {
		return APIPayload{}, err
	}
	stored, err := s.CachedOrStore(ctx, sized, format)
	if err != nil {
		return APIPayload{}, err
	}
	var placeholder string
	err = s.svc.render(ctx, func() (err error) {
		placeholder, err = sized.Placeholder(64, 64)
		return err
	})
	if err != nil {
		return APIPayload{}, err
	}
	// Every file the response names is checked at the end: a later write can
	// have the cap remove one an earlier step stored.
	files := []string{stored.Path}
	urls := map[string]string{}
	for _, known := range s.svc.settings.sizes {
		url, key, err := s.address(ctx, sized, format, known.Name)
		if err != nil {
			return APIPayload{}, err
		}
		urls[known.Name] = url
		files = append(files, key)
	}
	if err := s.promise(ctx, files); err != nil {
		return APIPayload{}, err
	}
	address := stored.URL
	if address == "" {
		address = stored.Path
	}
	cacheKey := "avatar_url_" + s.locationKey(stored.Path)
	return APIPayload{
		Success: true,
		Data: APIData{
			Avatar: APIAvatar{
				Name: sized.Name(), Initials: sized.Initials(), URL: address,
				Placeholder: placeholder, ResponsiveURLs: urls,
			},
			Metadata: APIMetadata{
				Size: size, Format: format.String(),
				Dimensions: Dimensions{Width: sized.Width(), Height: sized.Height()},
				Hash:       sized.ContentHash(), CacheKey: cacheKey,
			},
		},
		Timestamp: s.svc.settings.clock(),
	}, nil
}

// promise enforces the cap once more for the files a call is about to name,
// and fails when one of them is gone: a later write can have the cap remove
// a file an earlier step of the same call stored.
func (s *Store) promise(ctx context.Context, files []string) error {
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return err
	}
	_, quotaErr := s.enforceQuota(ctx, disk, files, nil, nil)
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	missing := 0
	for _, p := range files {
		exists, err := disk.Exists(detached, p)
		if err != nil {
			return errors.Join(quotaErr, hidePath(err))
		}
		if !exists {
			missing++
		}
	}
	if missing > 0 {
		quotaErr = errors.Join(quotaErr, fmt.Errorf("%w: the storage cap removed %d of the %d files this call named; raise the cap or store smaller files", avatar.ErrLimitExceeded, missing, len(files)))
	}
	return quotaErr
}

// address is a stored file's public URL, or its path when the disk has none,
// with that path.
func (s *Store) address(ctx context.Context, a avatar.Avatar, format avatar.Format, size string) (address, key string, err error) {
	key, err = s.CachedKey(ctx, a, format, size)
	if err != nil {
		return "", "", err
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return "", "", err
	}
	url, err := publicURL(ctx, disk, key)
	if err != nil {
		return "", "", err
	}
	if url == "" {
		return key, key, nil
	}
	return url, key, nil
}

// HealthReport is what [Store.Health] returns, PHP's HDAvatar::healthCheck.
type HealthReport struct {
	Status     string
	Checks     map[string]bool
	Warnings   []string
	Statistics StorageStats
}

// Health probes the disk and the cache and measures the storage directory.
// The status is "healthy" when every check passes, "degraded" when one or two
// fail, and "unhealthy" when more fail.
func (s *Store) Health(ctx context.Context) (HealthReport, error) {
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return HealthReport{}, err
	}
	report := HealthReport{Checks: map[string]bool{}}
	stats, err := s.stats(ctx, disk)
	report.Statistics = stats
	report.Checks["storage_accessible"] = err == nil && disk.MakeDirectory(ctx, s.svc.settings.directory) == nil
	report.Checks["cache_functional"] = s.cacheWorks(ctx)
	report.Checks["within_storage_limits"] = stats.LimitBytes <= 0 || stats.UsagePercent < 90
	// PNG, JPEG and WebP encode in process, with no driver to be missing.
	report.Checks["export_formats_supported"] = true

	failed := 0
	for _, ok := range report.Checks {
		if !ok {
			failed++
		}
	}
	report.Status = "healthy"
	if failed > 0 {
		report.Status = "degraded"
	}
	if failed > 2 {
		report.Status = "unhealthy"
	}
	if stats.LimitBytes > 0 && stats.UsagePercent >= 90 {
		report.Warnings = append(report.Warnings, fmt.Sprintf("Storage usage is at %.0f%% - cleanup recommended", math.Floor(stats.UsagePercent)))
	}
	if stats.Files > 10000 {
		report.Warnings = append(report.Warnings, fmt.Sprintf("Large number of cached files (%d) - consider cleanup", stats.Files))
	}
	return report, nil
}

// cacheWorks stores and reads back a probe value.
func (s *Store) cacheWorks(ctx context.Context) bool {
	c, err := s.svc.cache(ctx)
	if err != nil {
		return false
	}
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return false
	}
	key := "avatar_health_" + hex.EncodeToString(nonce[:])
	if err := c.Put(ctx, key, "ok", time.Minute); err != nil {
		return false
	}
	value, found, err := c.Get[string](ctx, key)
	_ = c.Forget(ctx, key)
	return err == nil && found && value == "ok"
}

// percent is part over total, rounded to two decimals, and zero for a zero total.
func percent(part, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return math.Round(float64(part)/float64(total)*10000) / 100
}
