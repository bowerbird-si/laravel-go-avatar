package laravelavatar

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
	"go.laravel.com/storage"
)

// ErrCleanupInProgress is returned when another cleanup holds the cleanup lock.
var ErrCleanupInProgress = errors.New("avatar: another storage cleanup is running")

// Stored is a file the package wrote to a storage disk.
type Stored struct {
	// Path is the file's location on the disk, relative to its root.
	Path string
	// URL is the file's public URL, or "" when the disk has no public URLs.
	URL string
	// Hash is the avatar's content hash, sixteen hex characters.
	Hash string
	// Bytes is the file's size.
	Bytes int64
}

// Store writes avatars to a storage disk and keeps its directory tidy. It is
// PHP's HDAvatarResponse export, ImageExport and StorageOptimization on
// go.laravel.com/storage. Obtain it with [Storage]; each method takes the
// caller's context.
type Store struct {
	svc *service
}

// Storage returns the store of the application ctx belongs to. It panics like
// [From] when the package is not installed.
func Storage(ctx context.Context) *Store {
	return &Store{svc: serviceOf(ctx)}
}

// options are the encode options a file is written with: the package's JPEG
// quality first, then the caller's.
func (s *Store) options(opts []avatar.EncodeOption) []avatar.EncodeOption {
	return append([]avatar.EncodeOption{avatar.Quality(s.svc.settings.quality[avatar.JPEGFormat])}, opts...)
}

// encode renders a with the package's JPEG quality under the caller's options.
func (s *Store) encode(ctx context.Context, a avatar.Avatar, format avatar.Format, opts []avatar.EncodeOption) ([]byte, error) {
	all := s.options(opts)
	var data []byte
	err := s.svc.render(ctx, func() (err error) {
		data, err = a.Encode(format, all...)
		return err
	})
	return data, err
}

// fileID identifies what a stored file holds: sixteen hex characters derived
// from everything the avatar renders (its content hash), the format and the
// encode options. Two requests with one fileID get one file; any other
// difference, such as the initials length, the responsive flag or a watermark,
// gives another.
func (s *Store) fileID(a avatar.Avatar, format avatar.Format, opts []avatar.EncodeOption) (string, error) {
	fingerprint, err := avatar.EncodeFingerprint(s.options(opts)...)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(a.ContentHash() + "|" + format.String() + "|" + fingerprint))
	return hex.EncodeToString(sum[:])[:16], nil
}

// key joins a file name to one of the package's directories and checks that
// the result stays inside it.
func (s *Store) key(dir, name string) (string, error) {
	p := path.Join(dir, name)
	if !strings.HasPrefix(p, dir+"/") {
		return "", fmt.Errorf("%w: the name does not name a file inside the directory", avatar.ErrInvalidOption)
	}
	return p, nil
}

// write encodes a to p on the disk, creating the directory first.
func (s *Store) write(ctx context.Context, disk *storage.Disk, a avatar.Avatar, format avatar.Format, p string, opts []avatar.EncodeOption) (Stored, error) {
	data, err := s.encode(ctx, a, format, opts)
	if err != nil {
		return Stored{}, err
	}
	if err := disk.MakeDirectory(ctx, path.Dir(p)); err != nil {
		return Stored{}, err
	}
	if err := disk.Put(ctx, p, data); err != nil {
		return Stored{}, err
	}
	url, err := publicURL(ctx, disk, p)
	if err != nil {
		return Stored{}, err
	}
	return Stored{Path: p, URL: url, Hash: a.ContentHash(), Bytes: int64(len(data))}, nil
}

// resize returns a at a responsive size by name. An empty size, or one that is
// no responsive size, changes nothing, as in PHP. A size name that could not
// be part of a file name is an error, as is an unsupported format.
func (s *Store) resize(a avatar.Avatar, size string) (avatar.Avatar, error) {
	if err := checkSize(size); err != nil {
		return avatar.Avatar{}, err
	}
	for _, known := range s.svc.settings.sizes {
		if known.Name == size {
			return a.Resize(known)
		}
	}
	return a, nil
}

// checkSize refuses a size name that could not be part of a file name.
func checkSize(size string) error {
	if size != "" && !avatar.ValidSizeName(size) {
		return fmt.Errorf("%w: a size name must be 1..64 letters, digits, '-' or '_'; give the size by its configured name", avatar.ErrInvalidOption)
	}
	return nil
}

// supported reports whether format is one the encoders know.
func supported(format avatar.Format) bool {
	return format == avatar.PNGFormat || format == avatar.JPEGFormat || format == avatar.WebPFormat || format == avatar.SVGFormat
}

func (s *Store) sizeSuffix(size string) string {
	if size == "" {
		return ""
	}
	return "_" + size
}

// Put stores a as <name>_<file id>.<ext> in the storage directory, PHP's
// StorageOptimization::storeOptimized. The file id covers everything the file
// holds, so the same avatar with the same options always maps to the same file,
// and another styling or another encode option to another. When the directory
// then exceeds its cap, a cleanup runs.
func (s *Store) Put(ctx context.Context, a avatar.Avatar, format avatar.Format, opts ...avatar.EncodeOption) (Stored, error) {
	p, err := s.storedPath(a, format, opts)
	if err != nil {
		return Stored{}, err
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return Stored{}, err
	}
	st, err := s.write(ctx, disk, a, format, p, opts)
	if err != nil {
		return Stored{}, err
	}
	return st, s.keepWithinQuota(ctx, disk)
}

// storedPath is where a is stored in the storage directory.
func (s *Store) storedPath(a avatar.Avatar, format avatar.Format, opts []avatar.EncodeOption) (string, error) {
	id, err := s.fileID(a, format, opts)
	if err != nil {
		return "", err
	}
	return s.key(s.svc.settings.directory, storageName(a.Name())+"_"+id+"."+format.Extension())
}

// keepWithinQuota runs a cleanup when the storage directory is over its cap.
func (s *Store) keepWithinQuota(ctx context.Context, disk *storage.Disk) error {
	if s.svc.settings.maxBytes <= 0 {
		return nil
	}
	total, err := s.totalBytes(ctx, disk)
	if err != nil {
		return err
	}
	if total > s.svc.settings.maxBytes {
		if _, err := s.cleanup(ctx, disk); err != nil {
			return err
		}
	}
	return nil
}

// storageName is the name part of PHP's
// StorageOptimization::generateOptimizedFilename: every byte outside letters,
// digits, "-" and "_" becomes "_". Here the name is also cut to 100 bytes and
// cannot start with a dot.
func storageName(name string) string {
	var b strings.Builder
	for i := 0; i < len(name) && b.Len() < 100; i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
			b.WriteByte(c)
		default:
			b.WriteByte('_')
		}
	}
	return strings.TrimLeft(b.String(), ".")
}

// BatchItem is one name's result in a batch.
type BatchItem struct {
	Name   string
	Stored Stored
}

// PutBatch stores one avatar per name, like [Store.Put]. A repeated name is
// stored once. Every name is checked before the first file is written, and the
// storage cap holds after a batch that stops halfway, too.
func (s *Store) PutBatch(ctx context.Context, names []string, format avatar.Format, opts ...avatar.EncodeOption) ([]BatchItem, error) {
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return nil, err
	}
	items, err := s.each(ctx, names, func(ctx context.Context, a avatar.Avatar) (Stored, error) {
		p, err := s.storedPath(a, format, opts)
		if err != nil {
			return Stored{}, err
		}
		return s.write(ctx, disk, a, format, p, opts)
	})
	var quotaErr error
	if len(items) > 0 {
		quotaErr = s.keepWithinQuota(ctx, disk)
	}
	if err != nil {
		return nil, err
	}
	return items, quotaErr
}

// each creates an avatar for every distinct name, at most [avatar.MaxBatchSize]
// of them, and stores each with one. Every name is checked before the first is
// written, so a name that cannot be an avatar fails the batch before any file.
// An error that stops the batch midway comes with the files stored before it.
func (s *Store) each(ctx context.Context, names []string, one func(context.Context, avatar.Avatar) (Stored, error)) ([]BatchItem, error) {
	if len(names) > avatar.MaxBatchSize {
		return nil, fmt.Errorf("%w: %d names, the limit is %d", avatar.ErrLimitExceeded, len(names), avatar.MaxBatchSize)
	}
	for i, name := range names {
		if len(name) > avatar.MaxNameBytes {
			return nil, fmt.Errorf("%w: name %d of the batch has %d bytes, the limit is %d", avatar.ErrLimitExceeded, i+1, len(name), avatar.MaxNameBytes)
		}
	}
	items := make([]BatchItem, 0, len(names))
	seen := make(map[string]bool, len(names))
	for i, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		a, err := s.svc.base.Create(name)
		if err != nil {
			return items, err
		}
		st, err := one(ctx, a)
		if err != nil {
			return items, fmt.Errorf("avatar: name %d of the batch: %w", i+1, err)
		}
		items = append(items, BatchItem{Name: name, Stored: st})
	}
	return items, nil
}

// CachedKey returns the location of a in the responsive size: a stable
// <file id>_<size>.<ext> in the export directory, written when it is missing,
// so a second call finds the first call's file. PHP's
// HDAvatarResponse::getCachedUrl (#214). The request is checked before an
// existing file can answer it: an unsupported format or a size name that could
// not be part of a file name is an error, and an SVG must pass its safety check.
func (s *Store) CachedKey(ctx context.Context, a avatar.Avatar, format avatar.Format, size string) (string, error) {
	if !supported(format) {
		return "", fmt.Errorf("%w: %d", avatar.ErrUnsupportedFormat, format)
	}
	a, err := s.resize(a, size)
	if err != nil {
		return "", err
	}
	if format == avatar.SVGFormat {
		if err := a.ValidateSafeSVG(); err != nil {
			return "", err
		}
	}
	p, err := s.exportPath(a, format, size, nil)
	if err != nil {
		return "", err
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return "", err
	}
	exists, err := disk.Exists(ctx, p)
	if err != nil || exists {
		return p, err
	}
	_, err = s.write(ctx, disk, a, format, p, nil)
	return p, err
}

// exportPath is where a is stored in the export directory for a size name.
func (s *Store) exportPath(a avatar.Avatar, format avatar.Format, size string, opts []avatar.EncodeOption) (string, error) {
	id, err := s.fileID(a, format, opts)
	if err != nil {
		return "", err
	}
	return s.key(s.svc.settings.exportDir, id+s.sizeSuffix(size)+"."+format.Extension())
}

// CachedURL is [Store.CachedKey] as a public URL. A disk without public URLs,
// such as a private local one, returns an error wrapping errors.ErrUnsupported;
// use CachedKey there.
func (s *Store) CachedURL(ctx context.Context, a avatar.Avatar, format avatar.Format, size string) (string, error) {
	p, err := s.CachedKey(ctx, a, format, size)
	if err != nil {
		return "", err
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return "", err
	}
	return disk.URL(ctx, p)
}

// CachedOrStore stores a in the storage directory and caches its location for
// the URL lifetime, PHP's StorageOptimization::getCachedOrGenerate. The cache
// key and the file name both come from the file id, so a hit can only name the
// file this very request would store. A cached location whose file is gone
// makes it store the avatar again.
func (s *Store) CachedOrStore(ctx context.Context, a avatar.Avatar, format avatar.Format, opts ...avatar.EncodeOption) (Stored, error) {
	p, err := s.storedPath(a, format, opts)
	if err != nil {
		return Stored{}, err
	}
	key := "avatar_url_" + s.locationKey(p)
	c, err := s.svc.cache(ctx)
	if err != nil {
		return Stored{}, err
	}
	cached, found, err := c.Get[string](ctx, key)
	if err != nil {
		// An entry that is not a string is a miss; a failing store is not.
		if _, probeErr := c.Has(ctx, key); probeErr != nil {
			return Stored{}, err
		}
		found = false
	}
	if found && cached == p {
		if st, ok, err := s.stored(ctx, p, a); err != nil || ok {
			return st, err
		}
	}
	st, err := s.Put(ctx, a, format, opts...)
	if err != nil {
		return Stored{}, err
	}
	if err := c.Put(ctx, key, st.Path, s.svc.settings.urlTTL); err != nil {
		return Stored{}, err
	}
	return st, nil
}

// stored describes a file that exists on the disk, with ok false when it is gone.
func (s *Store) stored(ctx context.Context, p string, a avatar.Avatar) (st Stored, ok bool, err error) {
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return Stored{}, false, err
	}
	exists, err := disk.Exists(ctx, p)
	if err != nil || !exists {
		return Stored{}, false, err
	}
	size, err := disk.Size(ctx, p)
	if err != nil {
		return Stored{}, false, err
	}
	url, err := publicURL(ctx, disk, p)
	if err != nil {
		return Stored{}, false, err
	}
	return Stored{Path: p, URL: url, Hash: a.ContentHash(), Bytes: size}, true, nil
}

// locationKey identifies a stored file's location for the cache: its path,
// which carries the file id, with the disk and the directories.
func (s *Store) locationKey(p string) string {
	sum := sha256.Sum256([]byte(s.svc.settings.disk + "|" + s.svc.settings.directory + "|" + s.svc.settings.exportDir + "|" + p))
	return hex.EncodeToString(sum[:])
}

// BatchExport stores every name at the responsive size in the export
// directory, under the stable name [Store.CachedKey] uses,
// <file id>_<size>.<ext>, so both share one file per avatar and size.
// It is PHP's HDAvatarResponse::batchExport, without its timestamp.
func (s *Store) BatchExport(ctx context.Context, names []string, format avatar.Format, size string, opts ...avatar.EncodeOption) ([]BatchItem, error) {
	if !supported(format) {
		return nil, fmt.Errorf("%w: %d", avatar.ErrUnsupportedFormat, format)
	}
	if err := checkSize(size); err != nil {
		return nil, err
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return nil, err
	}
	return s.each(ctx, names, func(ctx context.Context, a avatar.Avatar) (Stored, error) {
		a, err := s.resize(a, size)
		if err != nil {
			return Stored{}, err
		}
		p, err := s.exportPath(a, format, size, opts)
		if err != nil {
			return Stored{}, err
		}
		return s.write(ctx, disk, a, format, p, opts)
	})
}

// ExportResponsive stores a once per responsive size, as
// <file id>_<size>.<ext> in the export directory, PHP's
// HDAvatarResponse::exportResponsive.
func (s *Store) ExportResponsive(ctx context.Context, a avatar.Avatar, format avatar.Format, opts ...avatar.EncodeOption) (map[string]Stored, error) {
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]Stored{}
	for _, size := range s.svc.settings.sizes {
		resized, err := a.Resize(size)
		if err != nil {
			return nil, err
		}
		p, err := s.exportPath(resized, format, size.Name, opts)
		if err != nil {
			return nil, err
		}
		st, err := s.write(ctx, disk, resized, format, p, opts)
		if err != nil {
			return nil, err
		}
		out[size.Name] = st
	}
	return out, nil
}

// ExportAllFormats stores a in PNG, JPEG and WebP, PHP's
// HDAvatar::exportAllFormats.
func (s *Store) ExportAllFormats(ctx context.Context, a avatar.Avatar, opts ...avatar.EncodeOption) (map[avatar.Format]Stored, error) {
	out := map[avatar.Format]Stored{}
	for _, format := range []avatar.Format{avatar.PNGFormat, avatar.JPEGFormat, avatar.WebPFormat} {
		st, err := s.Put(ctx, a, format, opts...)
		if err != nil {
			return nil, err
		}
		out[format] = st
	}
	return out, nil
}

// ExportMetadata describes the avatar an export stored.
type ExportMetadata struct {
	Width      int
	Height     int
	FontSize   float64
	Background string
	Foreground string
	Hash       string
}

// ExportResult is what [Store.CreateAndExport] returns.
type ExportResult struct {
	Name       string
	Format     avatar.Format
	Stored     Stored
	Responsive map[string]Stored
	Metadata   ExportMetadata
}

// CreateAndExport stores the avatar for name and once per responsive size,
// PHP's HDAvatar::createAndExport. Unlike PHP it leaves the base avatar's
// dimensions alone.
func (s *Store) CreateAndExport(ctx context.Context, name string, format avatar.Format, opts ...avatar.EncodeOption) (ExportResult, error) {
	a, err := s.svc.base.Create(name)
	if err != nil {
		return ExportResult{}, err
	}
	st, err := s.Put(ctx, a, format, opts...)
	if err != nil {
		return ExportResult{}, err
	}
	responsive, err := s.ExportResponsive(ctx, a, format, opts...)
	if err != nil {
		return ExportResult{}, err
	}
	return ExportResult{
		Name:       name,
		Format:     format,
		Stored:     st,
		Responsive: responsive,
		Metadata: ExportMetadata{
			Width: a.Width(), Height: a.Height(), FontSize: a.FontSize(),
			Background: a.Background(), Foreground: a.Foreground(), Hash: a.ContentHash(),
		},
	}, nil
}

// BatchExportResult is what [Store.BatchCreateAndExport] returns.
type BatchExportResult struct {
	Avatars              map[string]ExportResult
	ProcessingTime       time.Duration
	AverageTimePerAvatar time.Duration
	Format               avatar.Format
	At                   time.Time
}

// BatchCreateAndExport is [Store.CreateAndExport] for every name. An empty
// batch is allowed, and so is a repeated name, which is exported once.
func (s *Store) BatchCreateAndExport(ctx context.Context, names []string, format avatar.Format, opts ...avatar.EncodeOption) (BatchExportResult, error) {
	start := s.svc.settings.clock()
	results := map[string]ExportResult{}
	items, err := s.each(ctx, names, func(ctx context.Context, a avatar.Avatar) (Stored, error) {
		result, err := s.CreateAndExport(ctx, a.Name(), format, opts...)
		if err != nil {
			return Stored{}, err
		}
		results[a.Name()] = result
		return result.Stored, nil
	})
	if err != nil {
		return BatchExportResult{}, err
	}
	elapsed := s.svc.settings.clock().Sub(start)
	out := BatchExportResult{Avatars: results, ProcessingTime: elapsed, Format: format, At: s.svc.settings.clock()}
	if len(items) > 0 {
		out.AverageTimePerAvatar = elapsed / time.Duration(len(items))
	}
	return out, nil
}

// CreateSpriteSheet stores a horizontal strip of the variations for name, as
// <sanitized name>_sprite.<ext>, PHP's HDAvatar::createSpriteSheet.
func (s *Store) CreateSpriteSheet(ctx context.Context, name string, variations []avatar.Avatar, format avatar.Format) (Stored, error) {
	var buf bytes.Buffer
	err := s.svc.render(ctx, func() error {
		sheet, err := avatar.SpriteSheetWithWidth(len(variations), variations...)
		if err != nil {
			return err
		}
		return avatar.EncodeImage(&buf, sheet, format, avatar.Quality(s.svc.settings.quality[avatar.JPEGFormat]))
	})
	if err != nil {
		return Stored{}, err
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return Stored{}, err
	}
	p, err := s.key(s.svc.settings.exportDir, avatar.SanitizeFilename(name)+"_sprite."+format.Extension())
	if err != nil {
		return Stored{}, err
	}
	if err := disk.MakeDirectory(ctx, s.svc.settings.exportDir); err != nil {
		return Stored{}, err
	}
	if err := disk.Put(ctx, p, buf.Bytes()); err != nil {
		return Stored{}, err
	}
	url, err := publicURL(ctx, disk, p)
	if err != nil {
		return Stored{}, err
	}
	return Stored{Path: p, URL: url, Bytes: int64(buf.Len())}, nil
}
