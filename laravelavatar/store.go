package laravelavatar

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strconv"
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
	// Hash is the avatar's content hash, eight hex characters.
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

// encode renders a with the package's JPEG quality under the caller's options.
func (s *Store) encode(ctx context.Context, a avatar.Avatar, format avatar.Format, opts []avatar.EncodeOption) ([]byte, error) {
	all := append([]avatar.EncodeOption{avatar.Quality(s.svc.settings.quality[avatar.JPEGFormat])}, opts...)
	var data []byte
	err := s.svc.render(ctx, func() (err error) {
		data, err = a.Encode(format, all...)
		return err
	})
	return data, err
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

// resize returns a at a responsive size by name. An empty size, or one that
// is no responsive size, changes nothing, as in PHP.
func (s *Store) resize(a avatar.Avatar, size string) (avatar.Avatar, error) {
	for _, known := range s.svc.settings.sizes {
		if known.Name == size {
			return a.Resize(known)
		}
	}
	return a, nil
}

func (s *Store) sizeSuffix(size string) string {
	if size == "" {
		return ""
	}
	return "_" + size
}

// Put stores a as <sanitized name>_<content hash>.<ext> in the storage
// directory, PHP's StorageOptimization::storeOptimized. The same avatar always
// maps to the same file. When the directory then exceeds its cap, a cleanup
// runs.
func (s *Store) Put(ctx context.Context, a avatar.Avatar, format avatar.Format, opts ...avatar.EncodeOption) (Stored, error) {
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return Stored{}, err
	}
	st, err := s.write(ctx, disk, a, format, path.Join(s.svc.settings.directory, s.optimizedName(a, format)), opts)
	if err != nil {
		return Stored{}, err
	}
	if s.svc.settings.maxBytes > 0 {
		total, err := s.totalBytes(ctx, disk)
		if err != nil {
			return st, err
		}
		if total > s.svc.settings.maxBytes {
			if _, err := s.cleanup(ctx, disk); err != nil {
				return st, err
			}
		}
	}
	return st, nil
}

func (s *Store) optimizedName(a avatar.Avatar, format avatar.Format) string {
	return storageName(a.Name()) + "_" + a.ContentHash() + "." + format.Extension()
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
// stored once.
func (s *Store) PutBatch(ctx context.Context, names []string, format avatar.Format, opts ...avatar.EncodeOption) ([]BatchItem, error) {
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return nil, err
	}
	return s.each(ctx, names, func(ctx context.Context, a avatar.Avatar) (Stored, error) {
		return s.write(ctx, disk, a, format, path.Join(s.svc.settings.directory, s.optimizedName(a, format)), opts)
	})
}

// each creates an avatar for every distinct name, at most [avatar.MaxBatchSize]
// of them, and stores each with one. A name that fails stops the batch; the
// files stored before it stay.
func (s *Store) each(ctx context.Context, names []string, one func(context.Context, avatar.Avatar) (Stored, error)) ([]BatchItem, error) {
	if len(names) > avatar.MaxBatchSize {
		return nil, fmt.Errorf("%w: %d names, the limit is %d", avatar.ErrLimitExceeded, len(names), avatar.MaxBatchSize)
	}
	items := make([]BatchItem, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		a, err := s.svc.base.Create(name)
		if err != nil {
			return nil, err
		}
		st, err := one(ctx, a)
		if err != nil {
			return nil, fmt.Errorf("avatar: %s: %w", name, err)
		}
		items = append(items, BatchItem{Name: name, Stored: st})
	}
	return items, nil
}

// CachedKey returns the location of a in the responsive size: a stable
// <content hash>_<size>.<ext> in the export directory, written when it is
// missing, so a second call finds the first call's file. PHP's
// HDAvatarResponse::getCachedUrl (#214).
func (s *Store) CachedKey(ctx context.Context, a avatar.Avatar, format avatar.Format, size string) (string, error) {
	a, err := s.resize(a, size)
	if err != nil {
		return "", err
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return "", err
	}
	p := path.Join(s.svc.settings.exportDir, a.ContentHash()+s.sizeSuffix(size)+"."+format.Extension())
	exists, err := disk.Exists(ctx, p)
	if err != nil || exists {
		return p, err
	}
	_, err = s.write(ctx, disk, a, format, p, nil)
	return p, err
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
// the URL lifetime, PHP's StorageOptimization::getCachedOrGenerate. A cached
// location whose file is gone makes it store the avatar again. The location
// key covers the avatar, the format, the encode options and the disk and
// directory, so a changed color or option stores a new file.
func (s *Store) CachedOrStore(ctx context.Context, a avatar.Avatar, format avatar.Format, opts ...avatar.EncodeOption) (Stored, error) {
	fingerprint, err := avatar.EncodeFingerprint(opts...)
	if err != nil {
		return Stored{}, err
	}
	key := "avatar_url_" + s.locationKey(a, format, fingerprint)
	c, err := s.svc.cache(ctx)
	if err != nil {
		return Stored{}, err
	}
	generate := func() (Stored, error) {
		st, err := s.Put(ctx, a, format, opts...)
		if err != nil {
			return Stored{}, err
		}
		if err := c.Put(ctx, key, st.Path, s.svc.settings.urlTTL); err != nil {
			return Stored{}, err
		}
		return st, nil
	}

	cached, found, err := c.Get[string](ctx, key)
	if err != nil {
		// An entry that is not a string is a miss; a failing store is not.
		if _, probeErr := c.Has(ctx, key); probeErr != nil {
			return Stored{}, err
		}
		found = false
	}
	if found && strings.HasPrefix(cached, s.svc.settings.directory+"/") {
		disk, err := s.svc.disk(ctx)
		if err != nil {
			return Stored{}, err
		}
		exists, err := disk.Exists(ctx, cached)
		if err != nil {
			return Stored{}, err
		}
		if exists {
			size, err := disk.Size(ctx, cached)
			if err != nil {
				return Stored{}, err
			}
			url, err := publicURL(ctx, disk, cached)
			if err != nil {
				return Stored{}, err
			}
			return Stored{Path: cached, URL: url, Hash: a.ContentHash(), Bytes: size}, nil
		}
	}
	return generate()
}

// locationKey identifies a stored file: the avatar, the format, the encode
// options, and the disk and directory it lives on.
func (s *Store) locationKey(a avatar.Avatar, format avatar.Format, fingerprint string) string {
	border := a.Border()
	h := sha256.New()
	fmt.Fprintf(h, "%q|%s|%d|%d|%s|%q|%q|%s|%s|%s|%d|%d|%q|%q|%q",
		a.Name(), format, a.Width(), a.Height(), fingerprint, a.Background(), a.Foreground(),
		a.Shape(), a.Font().Digest(), strconv.FormatFloat(a.FontSize(), 'g', -1, 64),
		border.Size, border.Radius, border.Color, s.svc.settings.disk, s.svc.settings.directory)
	return hex.EncodeToString(h.Sum(nil))
}

// BatchExport stores every name at the responsive size in the export
// directory, under the stable name [Store.CachedKey] uses,
// <content hash>_<size>.<ext>, so both share one file per avatar and size.
// It is PHP's HDAvatarResponse::batchExport, without its timestamp.
func (s *Store) BatchExport(ctx context.Context, names []string, format avatar.Format, size string, opts ...avatar.EncodeOption) ([]BatchItem, error) {
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return nil, err
	}
	return s.each(ctx, names, func(ctx context.Context, a avatar.Avatar) (Stored, error) {
		a, err := s.resize(a, size)
		if err != nil {
			return Stored{}, err
		}
		return s.write(ctx, disk, a, format, path.Join(s.svc.settings.exportDir, a.ContentHash()+s.sizeSuffix(size)+"."+format.Extension()), opts)
	})
}

// ExportResponsive stores a once per responsive size, as
// <content hash>_<size>.<ext> in the export directory, PHP's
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
		st, err := s.write(ctx, disk, resized, format, path.Join(s.svc.settings.exportDir, resized.ContentHash()+"_"+size.Name+"."+format.Extension()), opts)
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
	sheet, err := avatar.SpriteSheetWithWidth(len(variations), variations...)
	if err != nil {
		return Stored{}, err
	}
	var buf bytes.Buffer
	err = s.svc.render(ctx, func() error {
		return avatar.EncodeImage(&buf, sheet, format, avatar.Quality(s.svc.settings.quality[avatar.JPEGFormat]))
	})
	if err != nil {
		return Stored{}, err
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return Stored{}, err
	}
	p := path.Join(s.svc.settings.exportDir, avatar.SanitizeFilename(name)+"_sprite."+format.Extension())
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
