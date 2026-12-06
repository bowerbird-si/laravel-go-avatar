package avatar

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// SanitizeFilename turns a name into a safe file name. It does what PHP's
// ImageExport::sanitizeFilename does (replace / \ : * ? " < > | with "_",
// collapse runs of "_" and trim them, cut at 100 bytes) and, for safety, also
// replaces control bytes and invalid UTF-8 with "_", removes ".." and leading
// dots. An empty result becomes "avatar".
func SanitizeFilename(name string) string {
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
// takes 37.5% of its width, as in PHP's ImageExport::exportResponsiveSizes.
// Every file is written to a temporary name first and renamed into place, and
// nothing is written outside dir.
func (a Avatar) ExportResponsive(dir, base string, sizes []ResponsiveSize, format Format, opts ...EncodeOption) ([]ExportedFile, error) {
	if !format.valid() {
		return nil, fmt.Errorf("%w: %d", ErrUnsupportedFormat, format)
	}
	base = SanitizeFilename(base)
	plan := make([]exportPlan, 0, len(sizes))
	for _, size := range sizes {
		if !validSizeName(size.Name) {
			return nil, fmt.Errorf("%w: size name %q must be 1..64 letters, digits, '-' or '_'", ErrInvalidOption, size.Name)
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
// exporting again replaces the same files.
func (a Avatar) ExportFormats(dir, base string, formats []Format, opts ...EncodeOption) ([]ExportedFile, error) {
	base = SanitizeFilename(base)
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
// any file is written.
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
	// Encode everything before touching the directory, so an invalid option
	// leaves it as it was.
	data := make([][]byte, len(plan))
	var err error
	for i, p := range plan {
		data[i], err = p.avatar.Encode(p.format, opts...)
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("avatar: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("avatar: %w", err)
	}
	defer root.Close()

	files := make([]ExportedFile, len(plan))
	for i, p := range plan {
		files[i] = p.file
		if err := writeFileAtomic(root, filepath.Base(p.file.Path), data[i]); err != nil {
			return nil, fmt.Errorf("avatar: write %s: %w", p.file.Path, err)
		}
	}
	return files, nil
}

// writeFileAtomic writes data to a temporary file inside root and renames it
// over name. A failed write leaves an existing file as it was.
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
	if err := writeAll(f, data); err != nil {
		f.Close()
		root.Remove(tmp)
		return err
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

// ContentHash returns eight hex characters that identify the avatar's content:
// the inputs PHP's HDAvatarResponse::generateContentHash covers (name,
// dimensions, font size, colors, shape, border and font), hashed with SHA-256
// instead of PHP's md5 over a serialized array. Stable file names are built
// from it.
func (a Avatar) ContentHash() string {
	st := a.resolved()
	h := sha256.New()
	fmt.Fprintf(h, "%s|%d|%d|%s|%s|%s|%s|%d|%s|%s",
		st.name, st.width, st.height, phpFloat(st.fontSize), st.background, st.foreground,
		st.shape, st.border.Size, st.border.Color, st.font.digest)
	return hex.EncodeToString(h.Sum(nil))[:8]
}
