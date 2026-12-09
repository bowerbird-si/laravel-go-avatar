package laravelavatar

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
	"go.laravel.com/storage"
)

// ErrCleanupInProgress is returned when another cleanup or a capped write
// with an opt-in maintenance budget holds the cleanup lock.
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
//
// Every method that writes files keeps one contract. It validates and places
// everything it can before the first file. An error that stops it midway
// comes with the files it wrote before. The storage cap is enforced once for
// all the files of the call, and a file the cap removed is an error that wraps
// [avatar.ErrLimitExceeded]: a result without an error names a file that was
// on the disk when the call returned.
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

// hidePath returns a disk error with its text left out, so that a file name
// built from a name is not repeated in it: a local error carries its path, and
// a remote disk can put an object's key into its message, or into a nested
// one. The error is shown as a fixed sentence with a short note for a common
// cause; the original stays reachable with errors.Is and errors.As.
func hidePath(err error) error {
	if err == nil {
		return nil
	}
	return &hiddenError{cause: err, note: causeNote(err)}
}

// hiddenError is a disk error whose text is left out. Its cause stays reachable.
type hiddenError struct {
	cause error
	note  string
}

func (e *hiddenError) Error() string {
	if e.note == "" {
		return "avatar: the storage operation failed; its cause is kept for errors.Is and errors.As"
	}
	return "avatar: the storage operation failed: " + e.note
}

func (e *hiddenError) Unwrap() error { return e.cause }

// causeNote names a cause a caller can act on, without repeating the error's
// own text.
func causeNote(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "the file is not there"
	case errors.Is(err, fs.ErrExist):
		return "the file is already there"
	case errors.Is(err, fs.ErrPermission):
		return "permission was denied"
	case errors.Is(err, context.Canceled):
		return "the request was cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "it timed out"
	case errors.Is(err, storage.ErrTooLarge):
		return "the file is over the limit"
	}
	return ""
}

// putEncoded writes the bytes after creating the directory. Recheck a
// capped writer's lease after any directory I/O, just before sending Put.
func putEncoded(ctx context.Context, disk *storage.Disk, p string, data []byte, lease *cleanupLease) error {
	if err := disk.MakeDirectory(ctx, path.Dir(p)); err != nil {
		return hidePath(err)
	}
	if lease != nil && !lease.stillOwned(ctx) {
		return ErrCleanupInProgress
	}
	return hidePath(disk.Put(ctx, p, data))
}

// withURL adds the public URL to a stored file: "" on a disk without public
// URLs, and an error when the disk cannot give one.
func withURL(ctx context.Context, disk *storage.Disk, st Stored) (Stored, error) {
	url, err := publicURL(ctx, disk, st.Path)
	st.URL = url
	return st, hidePath(err)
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

// placement is a file an operation is about to write: the avatar, its format,
// where it goes, and the label the caller reports it under.
type placement struct {
	label  string
	a      avatar.Avatar
	format avatar.Format
	p      string
}

// written is a file an operation wrote, until the operation is closed.
type written struct {
	label  string
	stored Stored
	gone   bool // the cap removed it
	fresh  bool // absent when this operation wrote it under the cleanup lock
}

func (s *Store) needsWriteLease(capped bool) bool {
	return capped && s.svc.settings.maxBytes > 0 && s.svc.settings.scanLimit > 0
}

// beginCappedWrite takes the cleanup lock only when a capped write might
// need rollback. Other writes use their usual quota check after writing.
func (s *Store) beginCappedWrite(ctx context.Context, capped bool) (*cleanupLease, error) {
	if !s.needsWriteLease(capped) {
		return nil, nil
	}
	return s.acquireCleanupLock(ctx)
}

// rollbackCandidate checks a key only under an owned lease. Separate export
// directories are not part of the storage cap.
func (s *Store) rollbackCandidate(ctx context.Context, disk *storage.Disk, p string, lease *cleanupLease) (bool, error) {
	if lease == nil || !s.ownFile(s.svc.settings.directory, p) {
		return false, nil
	}
	if !lease.stillOwned(ctx) {
		return false, ErrCleanupInProgress
	}
	exists, err := disk.Exists(ctx, p)
	return !exists && err == nil, hidePath(err)
}

func (s *Store) writeAndClose(ctx context.Context, disk *storage.Disk, placements []placement, opts []avatar.EncodeOption, capped bool) ([]*written, error) {
	if len(placements) == 0 {
		return nil, nil
	}
	// Render one image before locking. Larger operations still stream one
	// encoded image at a time instead of retaining a whole batch in memory.
	var first []byte
	if s.needsWriteLease(capped) {
		pl := placements[0]
		var err error
		first, err = s.encode(ctx, pl.a, pl.format, opts)
		if err != nil {
			return nil, fmt.Errorf("avatar: file 1 of %d: %w", len(placements), err)
		}
	}
	lease, err := s.beginCappedWrite(ctx, capped)
	if err != nil {
		return nil, err
	}
	defer lease.release(ctx)
	files, err := s.write(ctx, disk, placements, opts, lease, first)
	return s.close(ctx, disk, files, err, capped, lease)
}

// write stores every placement in order, rendering one at a time unless
// first already holds the first image. It returns partial results on error.
func (s *Store) write(ctx context.Context, disk *storage.Disk, placements []placement, opts []avatar.EncodeOption, lease *cleanupLease, first []byte) ([]*written, error) {
	files := make([]*written, 0, len(placements))
	for i, pl := range placements {
		data := first
		first = nil
		var err error
		if data == nil {
			data, err = s.encode(ctx, pl.a, pl.format, opts)
			if err != nil {
				return files, fmt.Errorf("avatar: file %d of %d: %w", i+1, len(placements), err)
			}
		}
		fresh, err := s.rollbackCandidate(ctx, disk, pl.p, lease)
		if err == nil {
			err = putEncoded(ctx, disk, pl.p, data, lease)
		}
		if err != nil {
			return files, fmt.Errorf("avatar: file %d of %d: %w", i+1, len(placements), err)
		}
		st := Stored{Path: pl.p, Hash: pl.a.ContentHash(), Bytes: int64(len(data))}
		files = append(files, &written{label: pl.label, stored: st, fresh: fresh})
	}
	return files, nil
}

// close finishes an operation that wrote files. When capped is set, the cap is
// enforced once for all of them, and the files it removed are marked and
// reported as an error that wraps [avatar.ErrLimitExceeded]. Then the public
// URLs of the files left are added. It returns the files with every error
// joined; a file that is not gone was on the disk when the call ended.
func (s *Store) close(ctx context.Context, disk *storage.Disk, files []*written, err error, capped bool, lease *cleanupLease) ([]*written, error) {
	if len(files) == 0 {
		return files, err
	}
	var quotaErr, urlErr error
	if capped {
		paths := make([]string, len(files))
		var rollback []string
		for i, f := range files {
			paths[i] = f.stored.Path
			if f.fresh {
				rollback = append(rollback, f.stored.Path)
			}
		}
		var gone []string
		gone, quotaErr = s.enforceQuota(ctx, disk, paths, rollback, lease)
		if len(gone) > 0 {
			removed := make(map[string]bool, len(gone))
			for _, p := range gone {
				removed[p] = true
			}
			for _, f := range files {
				f.gone = removed[f.stored.Path]
			}
		}
	}
	for i, f := range files {
		if f.gone {
			continue
		}
		st, err := withURL(ctx, disk, f.stored)
		f.stored = st
		if err != nil {
			urlErr = fmt.Errorf("avatar: file %d: %w", i+1, err)
			break
		}
	}
	return files, errors.Join(err, quotaErr, urlErr)
}

// kept returns the files the cap left.
func kept(files []*written) []*written {
	out := files[:0]
	for _, f := range files {
		if !f.gone {
			out = append(out, f)
		}
	}
	return out
}

// items is the batch result of files the cap left.
func items(files []*written) []BatchItem {
	out := make([]BatchItem, 0, len(files))
	for _, f := range kept(files) {
		out = append(out, BatchItem{Name: f.label, Stored: f.stored})
	}
	return out
}

// cleanupTimeout bounds the cleanup a write starts. It runs under a context of
// its own, so it finishes when the request is cancelled.
const cleanupTimeout = 30 * time.Second

type quotaDisk interface {
	maintenanceDisk
	Exists(context.Context, string) (bool, error)
}

// enforceQuota runs a cleanup when the storage directory is over its cap, and
// reports which of the named files it removed. Only rollback keys created
// under the same lock can be removed on a scan limit error. Without a cap,
// or under it, nothing happens. A failed cleanup and a removed file are both
// reported. Every step runs under a context of its own: a request cancelled
// after its file was written must not stop the cleanup, nor hide what it
// removed.
func (s *Store) enforceQuota(ctx context.Context, disk quotaDisk, files, rollback []string, lease *cleanupLease) ([]string, error) {
	if s.svc.settings.maxBytes <= 0 || len(files) == 0 {
		return nil, nil
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	total, err := s.totalBytes(cleanupCtx, disk)
	if err != nil {
		return nil, hidePath(err)
	}
	if total <= s.svc.settings.maxBytes {
		return nil, nil
	}
	var cleanupErr error
	if lease.stillOwned(cleanupCtx) {
		_, cleanupErr = s.cleanupLocked(cleanupCtx, disk)
		if errors.Is(cleanupErr, errMaintenanceScanLimit) {
			// A partial scan cannot establish which old files should go.
			// Only undo keys we know this operation created under the lock.
			for _, p := range rollback {
				if !lease.stillOwned(cleanupCtx) {
					break
				}
				if _, err := deleteFile(cleanupCtx, disk, p); err != nil {
					cleanupErr = errors.Join(cleanupErr, err)
				}
			}
		}
	} else {
		_, cleanupErr = s.cleanup(cleanupCtx, disk)
	}
	var gone []string
	for _, p := range files {
		exists, err := disk.Exists(cleanupCtx, p)
		if err != nil {
			return gone, errors.Join(cleanupErr, hidePath(err))
		}
		if !exists {
			gone = append(gone, p)
		}
	}
	if len(gone) > 0 {
		cleanupErr = errors.Join(cleanupErr, fmt.Errorf("%w: the storage cap removed %d of the %d files this call named; raise the cap or store smaller files", avatar.ErrLimitExceeded, len(gone), len(files)))
	}
	return gone, cleanupErr
}

// shareDirectories reports whether the export directory and the storage
// directory overlap, one holding the other or both the same: a file written to
// one then counts for the other's cap.
func (s *Store) shareDirectories() bool {
	storageDir, exportDir := path.Clean(s.svc.settings.directory), path.Clean(s.svc.settings.exportDir)
	return storageDir == exportDir || strings.HasPrefix(storageDir, exportDir+"/") || strings.HasPrefix(exportDir, storageDir+"/")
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

// Put stores a as <name>_<file id>.<ext> in the storage directory, PHP's
// StorageOptimization::storeOptimized. The file id covers everything the file
// holds, so the same avatar with the same options always maps to the same file,
// and another styling or another encode option to another. The contract of
// [Store] holds: an error after the file was written, such as a URL the disk
// cannot give, comes with the [Stored].
func (s *Store) Put(ctx context.Context, a avatar.Avatar, format avatar.Format, opts ...avatar.EncodeOption) (Stored, error) {
	p, err := s.storedPath(a, format, opts)
	if err != nil {
		return Stored{}, err
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return Stored{}, err
	}
	files, err := s.writeAndClose(ctx, disk, []placement{{a: a, format: format, p: p}}, opts, true)
	if err != nil {
		if len(files) == 1 && !files[0].gone {
			return files[0].stored, err
		}
		return Stored{}, err
	}
	return files[0].stored, nil
}

// storedPath is where a is stored in the storage directory.
func (s *Store) storedPath(a avatar.Avatar, format avatar.Format, opts []avatar.EncodeOption) (string, error) {
	id, err := s.fileID(a, format, opts)
	if err != nil {
		return "", err
	}
	return s.key(s.svc.settings.directory, storageName(a.Name())+"_"+id+"."+format.Extension())
}

// BatchItem is one name's result in a batch.
type BatchItem struct {
	Name   string
	Stored Stored
}

// pending is a distinct name of a batch, with its position in the batch and
// its avatar.
type pending struct {
	name  string
	index int
	a     avatar.Avatar
}

// prepare creates an avatar for every distinct name, at most
// [avatar.MaxBatchSize] of them, before any file is written. A name that
// cannot be an avatar fails the batch before any file. No error of the package
// carries a name or a path with one.
func (s *Store) prepare(ctx context.Context, names []string) ([]pending, error) {
	if len(names) > avatar.MaxBatchSize {
		return nil, fmt.Errorf("%w: %d names, the limit is %d", avatar.ErrLimitExceeded, len(names), avatar.MaxBatchSize)
	}
	for i, name := range names {
		if len(name) > avatar.MaxNameBytes {
			return nil, fmt.Errorf("%w: name %d of the batch has %d bytes, the limit is %d", avatar.ErrLimitExceeded, i+1, len(name), avatar.MaxNameBytes)
		}
	}
	seen := make(map[string]bool, len(names))
	queue := make([]pending, 0, len(names))
	for i, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		a, err := s.svc.base.Create(name)
		if err != nil {
			return nil, fmt.Errorf("avatar: name %d of the batch: %w", i+1, err)
		}
		queue = append(queue, pending{name: name, index: i + 1, a: a})
	}
	return queue, nil
}

// PutBatch stores one avatar per name, like [Store.Put]. A repeated name is
// stored once. Every avatar is created and placed before the first file is
// written, so a name that cannot be an avatar fails the batch before any file.
// The contract of [Store] holds.
func (s *Store) PutBatch(ctx context.Context, names []string, format avatar.Format, opts ...avatar.EncodeOption) ([]BatchItem, error) {
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return nil, err
	}
	queue, err := s.prepare(ctx, names)
	if err != nil {
		return nil, err
	}
	placements := make([]placement, 0, len(queue))
	for _, p := range queue {
		at, err := s.storedPath(p.a, format, opts)
		if err != nil {
			return nil, fmt.Errorf("avatar: name %d of the batch: %w", p.index, err)
		}
		placements = append(placements, placement{label: p.name, a: p.a, format: format, p: at})
	}
	files, err := s.writeAndClose(ctx, disk, placements, opts, true)
	return items(files), err
}

// CachedKey returns the location of a in the responsive size: a stable
// <file id>_<size>.<ext> in the export directory, written when it is missing,
// so a second call finds the first call's file. PHP's
// HDAvatarResponse::getCachedUrl (#214). The request is checked before an
// existing file can answer it, with the checks a write would get: an
// unsupported format or a size name that could not be part of a file name is
// an error, and an SVG must pass its safety check. A stored SVG is read back
// and must hold the avatar's own markup; rasters are not read back. When the
// export directory lies in the capped storage directory, the contract of
// [Store] holds for the write.
func (s *Store) CachedKey(ctx context.Context, a avatar.Avatar, format avatar.Format, size string) (string, error) {
	if !supported(format) {
		return "", fmt.Errorf("%w: %d", avatar.ErrUnsupportedFormat, format)
	}
	if err := avatar.ValidateEncode(format); err != nil {
		return "", err
	}
	a, err := s.resize(a, size)
	if err != nil {
		return "", err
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
		if exists && format == avatar.SVGFormat {
			if err := checkStoredSVG(ctx, disk, p, a); err != nil {
				return "", err
			}
		}
		return p, hidePath(err)
	}
	files, err := s.writeAndClose(ctx, disk, []placement{{a: a, format: format, p: p}}, nil, s.shareDirectories())
	if err != nil {
		return "", err
	}
	return files[0].stored.Path, nil
}

// checkStoredSVG reads a stored SVG back and refuses it when the avatar's SVG
// is not safe to serve or the file does not hold exactly that markup, as a
// file replaced on the disk does not. A hit then answers only what a write
// could. Raster files are not read back: they cannot carry a script, and
// comparing their bytes would need a render.
func checkStoredSVG(ctx context.Context, disk *storage.Disk, p string, a avatar.Avatar) error {
	expected, err := a.SafeSVG()
	if err != nil {
		return err
	}
	data, err := disk.GetWithLimit(ctx, p, int64(len(expected))+1)
	if errors.Is(err, storage.ErrTooLarge) {
		err, data = nil, nil // larger than the avatar's markup: not that markup
	}
	if err != nil {
		return fmt.Errorf("avatar: reading the stored file: %w", hidePath(err))
	}
	if !bytes.Equal(data, []byte(expected)) {
		return fmt.Errorf("%w: the stored file does not hold this avatar's SVG; delete it to have it written again", avatar.ErrUnsafeSVG)
	}
	return nil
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
// file this very request would store. A hit gets the checks a write would
// get, and a stored SVG is read back as for [Store.CachedKey]. A cached
// location whose file is gone makes it store the avatar again. The contract
// of [Store] holds.
func (s *Store) CachedOrStore(ctx context.Context, a avatar.Avatar, format avatar.Format, opts ...avatar.EncodeOption) (Stored, error) {
	if !supported(format) {
		return Stored{}, fmt.Errorf("%w: %d", avatar.ErrUnsupportedFormat, format)
	}
	if err := avatar.ValidateEncode(format, opts...); err != nil {
		return Stored{}, err
	}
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
		if st, ok, err := s.stored(ctx, p, a, format); err != nil || ok {
			return st, err
		}
	}
	st, err := s.Put(ctx, a, format, opts...)
	if err != nil {
		return st, err
	}
	if err := c.Put(ctx, key, st.Path, s.svc.settings.urlTTL); err != nil {
		return st, err
	}
	return st, nil
}

// stored describes a file that exists on the disk, with ok false when it is
// gone. An SVG must hold the avatar's own safe markup.
func (s *Store) stored(ctx context.Context, p string, a avatar.Avatar, format avatar.Format) (st Stored, ok bool, err error) {
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return Stored{}, false, err
	}
	exists, err := disk.Exists(ctx, p)
	if err != nil || !exists {
		return Stored{}, false, hidePath(err)
	}
	if format == avatar.SVGFormat {
		if err := checkStoredSVG(ctx, disk, p, a); err != nil {
			return Stored{}, false, err
		}
	}
	size, err := disk.Size(ctx, p)
	if err != nil {
		return Stored{}, false, hidePath(err)
	}
	url, err := publicURL(ctx, disk, p)
	if err != nil {
		return Stored{}, false, hidePath(err)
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
// It is PHP's HDAvatarResponse::batchExport, without its timestamp. Every
// avatar is created and placed before the first file is written. When the
// export directory lies in the capped storage directory, the contract of
// [Store] holds for the cap too.
func (s *Store) BatchExport(ctx context.Context, names []string, format avatar.Format, size string, opts ...avatar.EncodeOption) ([]BatchItem, error) {
	if !supported(format) {
		return nil, fmt.Errorf("%w: %d", avatar.ErrUnsupportedFormat, format)
	}
	if err := checkSize(size); err != nil {
		return nil, err
	}
	if err := avatar.ValidateEncode(format, opts...); err != nil {
		return nil, err
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return nil, err
	}
	queue, err := s.prepare(ctx, names)
	if err != nil {
		return nil, err
	}
	placements := make([]placement, 0, len(queue))
	for _, p := range queue {
		resized, err := s.resize(p.a, size)
		if err != nil {
			return nil, fmt.Errorf("avatar: name %d of the batch: %w", p.index, err)
		}
		at, err := s.exportPath(resized, format, size, opts)
		if err != nil {
			return nil, fmt.Errorf("avatar: name %d of the batch: %w", p.index, err)
		}
		placements = append(placements, placement{label: p.name, a: resized, format: format, p: at})
	}
	files, err := s.writeAndClose(ctx, disk, placements, opts, s.shareDirectories())
	return items(files), err
}

// responsivePlacements places a once per responsive size, as
// <file id>_<size>.<ext> in the export directory: every size is resized and
// placed before any file is written.
func (s *Store) responsivePlacements(a avatar.Avatar, format avatar.Format, opts []avatar.EncodeOption) ([]placement, error) {
	out := make([]placement, 0, len(s.svc.settings.sizes))
	for _, size := range s.svc.settings.sizes {
		resized, err := a.Resize(size)
		if err != nil {
			return nil, err
		}
		p, err := s.exportPath(resized, format, size.Name, opts)
		if err != nil {
			return nil, err
		}
		out = append(out, placement{label: size.Name, a: resized, format: format, p: p})
	}
	return out, nil
}

// ExportResponsive stores a once per responsive size, PHP's
// HDAvatarResponse::exportResponsive. It returns the files by size name. When
// the export directory lies in the capped storage directory, the contract of
// [Store] holds for the cap too.
func (s *Store) ExportResponsive(ctx context.Context, a avatar.Avatar, format avatar.Format, opts ...avatar.EncodeOption) (map[string]Stored, error) {
	out := map[string]Stored{}
	if !supported(format) {
		return out, fmt.Errorf("%w: %d", avatar.ErrUnsupportedFormat, format)
	}
	if err := avatar.ValidateEncode(format, opts...); err != nil {
		return out, err
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return out, err
	}
	placements, err := s.responsivePlacements(a, format, opts)
	if err != nil {
		return out, err
	}
	files, err := s.writeAndClose(ctx, disk, placements, opts, s.shareDirectories())
	for _, f := range kept(files) {
		out[f.label] = f.stored
	}
	return out, err
}

// ExportAllFormats stores a in PNG, JPEG and WebP, PHP's
// HDAvatar::exportAllFormats. It returns the files by format. The contract of
// [Store] holds for the three files together.
func (s *Store) ExportAllFormats(ctx context.Context, a avatar.Avatar, opts ...avatar.EncodeOption) (map[avatar.Format]Stored, error) {
	out := map[avatar.Format]Stored{}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return out, err
	}
	placements := make([]placement, 0, 3)
	for _, format := range []avatar.Format{avatar.PNGFormat, avatar.JPEGFormat, avatar.WebPFormat} {
		p, err := s.storedPath(a, format, opts)
		if err != nil {
			return out, err
		}
		placements = append(placements, placement{label: format.String(), a: a, format: format, p: p})
	}
	files, err := s.writeAndClose(ctx, disk, placements, opts, true)
	for _, f := range kept(files) {
		format, _ := avatar.ParseFormat(f.label)
		out[format] = f.stored
	}
	return out, err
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

// baseLabel is the label of the avatar's own file among the files of a
// createAndExport; a responsive size name is never empty.
const baseLabel = ""

// createAndExportPlacements places the avatar in the storage directory and
// once per responsive size in the export directory.
func (s *Store) createAndExportPlacements(a avatar.Avatar, format avatar.Format, opts []avatar.EncodeOption) ([]placement, error) {
	p, err := s.storedPath(a, format, opts)
	if err != nil {
		return nil, err
	}
	responsive, err := s.responsivePlacements(a, format, opts)
	if err != nil {
		return nil, err
	}
	return append([]placement{{label: baseLabel, a: a, format: format, p: p}}, responsive...), nil
}

// reportCreateAndExport fills result with the files of a createAndExport that
// the cap left.
func reportCreateAndExport(result *ExportResult, files []*written) {
	result.Stored, result.Responsive = Stored{}, map[string]Stored{}
	for _, f := range kept(files) {
		if f.label == baseLabel {
			result.Stored = f.stored
		} else {
			result.Responsive[f.label] = f.stored
		}
	}
}

// CreateAndExport stores the avatar for name and once per responsive size,
// PHP's HDAvatar::createAndExport. Unlike PHP it leaves the base avatar's
// dimensions alone. The contract of [Store] holds for all its files together.
func (s *Store) CreateAndExport(ctx context.Context, name string, format avatar.Format, opts ...avatar.EncodeOption) (ExportResult, error) {
	result := ExportResult{Name: name, Format: format}
	if !supported(format) {
		return result, fmt.Errorf("%w: %d", avatar.ErrUnsupportedFormat, format)
	}
	if err := avatar.ValidateEncode(format, opts...); err != nil {
		return result, err
	}
	a, err := s.svc.base.Create(name)
	if err != nil {
		return result, err
	}
	result.Metadata = ExportMetadata{
		Width: a.Width(), Height: a.Height(), FontSize: a.FontSize(),
		Background: a.Background(), Foreground: a.Foreground(), Hash: a.ContentHash(),
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return result, err
	}
	placements, err := s.createAndExportPlacements(a, format, opts)
	if err != nil {
		return result, err
	}
	files, err := s.writeAndClose(ctx, disk, placements, opts, true)
	reportCreateAndExport(&result, files)
	return result, err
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
// batch is allowed, and so is a repeated name, which is exported once. It
// reports an avatar while any of its files is on the disk. The contract of
// [Store] holds for all the files of the batch together.
func (s *Store) BatchCreateAndExport(ctx context.Context, names []string, format avatar.Format, opts ...avatar.EncodeOption) (BatchExportResult, error) {
	start := s.svc.settings.clock()
	out := BatchExportResult{Avatars: map[string]ExportResult{}, Format: format}
	if !supported(format) {
		return out, fmt.Errorf("%w: %d", avatar.ErrUnsupportedFormat, format)
	}
	if err := avatar.ValidateEncode(format, opts...); err != nil {
		return out, err
	}
	disk, err := s.svc.disk(ctx)
	if err != nil {
		return out, err
	}
	queue, err := s.prepare(ctx, names)
	if err != nil {
		return out, err
	}
	var lease *cleanupLease
	defer func() { lease.release(ctx) }()
	type group struct {
		result ExportResult
		files  []*written
	}
	groups := make([]group, 0, len(queue))
	var all []*written
	var writeErr error
	for _, p := range queue {
		result := ExportResult{Name: p.name, Format: format}
		result.Metadata = ExportMetadata{
			Width: p.a.Width(), Height: p.a.Height(), FontSize: p.a.FontSize(),
			Background: p.a.Background(), Foreground: p.a.Foreground(), Hash: p.a.ContentHash(),
		}
		placements, err := s.createAndExportPlacements(p.a, format, opts)
		var files []*written
		var first []byte
		if err == nil && lease == nil && s.needsWriteLease(true) {
			pl := placements[0]
			first, err = s.encode(ctx, pl.a, pl.format, opts)
			if err == nil {
				lease, err = s.beginCappedWrite(ctx, true)
			}
		}
		if err == nil {
			files, err = s.write(ctx, disk, placements, opts, lease, first)
		}
		if err != nil {
			writeErr = fmt.Errorf("avatar: name %d of the batch: %w", p.index, err)
		}
		all = append(all, files...)
		groups = append(groups, group{result: result, files: files})
		if err != nil {
			break
		}
	}
	_, err = s.close(ctx, disk, all, writeErr, true, lease) // the files are marked in place
	stored := 0
	for _, g := range groups {
		reportCreateAndExport(&g.result, g.files)
		// A result stays when any of its files is on the disk: the cap can
		// take the avatar's own file and leave a responsive one.
		if g.result.Stored.Path != "" || len(g.result.Responsive) > 0 {
			out.Avatars[g.result.Name] = g.result
			stored++
		}
	}
	elapsed := s.svc.settings.clock().Sub(start)
	out.ProcessingTime, out.At = elapsed, s.svc.settings.clock()
	if stored > 0 {
		out.AverageTimePerAvatar = elapsed / time.Duration(stored)
	}
	return out, err
}

// CreateSpriteSheet stores a horizontal strip of the variations for name, as
// <sanitized name>_sprite.<ext>, PHP's HDAvatar::createSpriteSheet. When the
// export directory lies in the capped storage directory, the contract of
// [Store] holds for the cap too.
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
	capped := s.shareDirectories()
	lease, err := s.beginCappedWrite(ctx, capped)
	if err != nil {
		return Stored{}, err
	}
	defer lease.release(ctx)
	fresh, err := s.rollbackCandidate(ctx, disk, p, lease)
	if err != nil {
		return Stored{}, err
	}
	if err := putEncoded(ctx, disk, p, buf.Bytes(), lease); err != nil {
		return Stored{}, err
	}
	files, err := s.close(ctx, disk, []*written{{stored: Stored{Path: p, Bytes: int64(buf.Len())}, fresh: fresh}}, nil, capped, lease)
	if err != nil {
		return Stored{}, err
	}
	return files[0].stored, nil
}
