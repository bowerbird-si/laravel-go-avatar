package avatar

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SanitizeFilename turns a name into a safe file name. It does what PHP's
// ImageExport::sanitizeFilename does (replace / \ : * ? " < > | with "_",
// collapse runs of "_" and trim them, cut at 100 bytes) and, for safety, also
// replaces control bytes and invalid UTF-8 with "_", removes ".." and leading
// dots. An empty result becomes "avatar". It reads at most the first 192 bytes
// of the name: the result is at most 100 bytes, and nothing beyond them can
// change it.
func SanitizeFilename(name string) string {
	name = name[:min(len(name), 192)]
	var b strings.Builder
	b.Grow(len(name))
	for i := 0; i < len(name); {
		r, size := utf8.DecodeRuneInString(name[i:])
		switch {
		case r == utf8.RuneError && size <= 1, r < 0x20 || r == 0x7f, r == '\\', r == '/', r == ':', r == '*', r == '?', r == '"', r == '<', r == '>', r == '|':
			b.WriteByte('_')
		default:
			b.WriteString(name[i : i+size])
		}
		i += max(size, 1)
	}
	s := collapseUnderscores(b.String())
	for strings.Contains(s, "..") {
		s = strings.ReplaceAll(s, "..", ".")
	}
	s = strings.Trim(s, "_. ")
	if len(s) > 100 {
		cut := 100
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = strings.TrimRight(s[:cut], "_. ")
	}
	if s == "" {
		return "avatar"
	}
	return s
}

func collapseUnderscores(s string) string {
	if !strings.Contains(s, "__") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	underscore := false
	for i := 0; i < len(s); i++ {
		if s[i] == '_' {
			if underscore {
				continue
			}
			underscore = true
		} else {
			underscore = false
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ExportedFile is one file written by an export.
type ExportedFile struct {
	// Name is the responsive size name, the format, or the avatar's name.
	Name string
	// Path is the file's path, with forward slashes.
	Path string
}

type exportPlan struct {
	file   ExportedFile
	format Format
	avatar Avatar
}

// ExportResponsive writes one file per responsive size into dir, named
// base_<size>.<ext>. A size with height 0 is square and a size with font size 0
// takes 37.5% of its width, as in PHP's ImageExport::exportResponsiveSizes. At
// most MaxBatchSize sizes are accepted. Every file is written to a temporary
// name first and renamed into place, nothing is written outside dir, and an
// invalid option fails before the directory is touched. A file that fails to
// encode leaves the files before it written.
func (a Avatar) ExportResponsive(dir, base string, sizes []ResponsiveSize, format Format, opts ...EncodeOption) ([]ExportedFile, error) {
	if !format.valid() {
		return nil, fmt.Errorf("%w: %d", ErrUnsupportedFormat, format)
	}
	base = SanitizeFilename(base)
	if len(sizes) > MaxBatchSize {
		return nil, fmt.Errorf("%w: %d sizes, the limit is %d", ErrLimitExceeded, len(sizes), MaxBatchSize)
	}
	plan := make([]exportPlan, 0, len(sizes))
	for i, size := range sizes {
		if !validSizeName(size.Name) {
			return nil, fmt.Errorf("%w: size %d has a name that is not 1..64 letters, digits, '-' or '_'; give each size by its configured name", ErrInvalidOption, i+1)
		}
		resized, err := a.Resize(size)
		if err != nil {
			return nil, err
		}
		path := fmt.Sprintf("%s_%s.%s", base, size.Name, format.Extension())
		plan = append(plan, exportPlan{ExportedFile{Name: size.Name, Path: joinPath(dir, path)}, format, resized})
	}
	return runExports(dir, plan, opts)
}

// ExportFormats writes one file per format into dir, named base.<ext>. It is
// PHP's HDAvatarResponse::exportMultiple, without the timestamp in the name, so
// exporting again replaces the same files. As in [Avatar.ExportResponsive], the
// files are written one at a time.
func (a Avatar) ExportFormats(dir, base string, formats []Format, opts ...EncodeOption) ([]ExportedFile, error) {
	base = SanitizeFilename(base)
	if len(formats) > MaxBatchSize {
		return nil, fmt.Errorf("%w: %d formats, the limit is %d", ErrLimitExceeded, len(formats), MaxBatchSize)
	}
	plan := make([]exportPlan, 0, len(formats))
	for _, format := range formats {
		if !format.valid() {
			return nil, fmt.Errorf("%w: %d", ErrUnsupportedFormat, format)
		}
		path := base + "." + format.Extension()
		plan = append(plan, exportPlan{ExportedFile{Name: format.Extension(), Path: joinPath(dir, path)}, format, a})
	}
	return runExports(dir, plan, opts)
}

// BulkExport writes one file per name into dir, named
// <sanitized name>_<content hash>.<ext>, so the same avatar always maps to the
// same file. It is PHP's ImageExport::bulkExport. At most MaxBatchSize names are
// accepted, and they are encoded in order; a name that is too long fails before
// any file is written. As in [Avatar.ExportResponsive], the files are written
// one at a time.
func (a Avatar) BulkExport(dir string, names []string, format Format, opts ...EncodeOption) ([]ExportedFile, error) {
	if len(names) > MaxBatchSize {
		return nil, fmt.Errorf("%w: %d names, the limit is %d", ErrLimitExceeded, len(names), MaxBatchSize)
	}
	if !format.valid() {
		return nil, fmt.Errorf("%w: %d", ErrUnsupportedFormat, format)
	}
	plan := make([]exportPlan, 0, len(names))
	for _, name := range names {
		one, err := a.Create(name)
		if err != nil {
			return nil, err
		}
		path := fmt.Sprintf("%s_%s.%s", SanitizeFilename(name), one.ContentHash(), format.Extension())
		plan = append(plan, exportPlan{ExportedFile{Name: name, Path: joinPath(dir, path)}, format, one})
	}
	return runExports(dir, plan, opts)
}

func runExports(dir string, plan []exportPlan, opts []EncodeOption) ([]ExportedFile, error) {
	if len(plan) == 0 {
		return nil, nil
	}
	// An invalid option fails before the directory is touched.
	if _, err := applyEncodeOptions(opts); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("avatar: %w", hidePath(err))
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("avatar: %w", hidePath(err))
	}
	defer root.Close()

	// One file is encoded and written at a time, so memory holds one image.
	files := make([]ExportedFile, len(plan))
	for i, p := range plan {
		data, err := p.avatar.Encode(p.format, opts...)
		if err != nil {
			return files[:i], fmt.Errorf("avatar: export %d (%s): %w", i, p.format, err)
		}
		files[i] = p.file
		if err := writeFileAtomic(root, filepath.Base(p.file.Path), data); err != nil {
			return files[:i], fmt.Errorf("avatar: writing export %d (%s): %w", i, p.format, hidePath(err))
		}
	}
	return files, nil
}

// writeFileAtomic writes data to a temporary file inside root, flushes it to
// the disk and renames it over name. A failed write leaves an existing file as
// it was.
func writeFileAtomic(root *os.Root, name string, data []byte) error {
	var nonce [6]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	tmp := ".avatar-" + hex.EncodeToString(nonce[:]) + ".tmp"
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		f.Close()
		root.Remove(tmp)
		return err
	}
	if err := writeAll(f, data); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		root.Remove(tmp)
		return err
	}
	if err := root.Rename(tmp, name); err != nil {
		root.Remove(tmp)
		return err
	}
	return nil
}

func joinPath(dir, name string) string {
	return filepath.ToSlash(filepath.Join(dir, name))
}

// ContentHash returns sixteen hex characters that identify everything the
// avatar renders: the name and its initials, the dimensions, the responsive
// flag, the font size and family, the colors, the shape, the border and the
// font. PHP's HDAvatarResponse::generateContentHash hashes a shorter list with
// md5 and keeps eight characters; stable file names are built from it here.
func (a Avatar) ContentHash() string {
	st := a.resolved()
	h := sha256.New()
	hashFields(h,
		st.name, st.initials, string(st.shape), strconv.Itoa(st.width), strconv.Itoa(st.height),
		strconv.FormatBool(st.responsive), strconv.FormatUint(math.Float64bits(st.fontSize), 16),
		st.fontFamily, st.background, st.foreground, strconv.Itoa(st.border.Size), st.border.Color,
		strconv.Itoa(st.border.Radius), st.font.digest)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// hashFields writes each field with its length, so that two field lists with
// the same bytes in other places never hash the same.
func hashFields(h io.Writer, fields ...string) {
	for _, f := range fields {
		fmt.Fprintf(h, "%d:%s", len(f), f)
	}
}
