package avatar

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

//go:embed fonts/OpenSans-Bold.ttf
var openSansBoldTTF []byte

// Typeface is an immutable, parsed TrueType or OpenType font safe for concurrent use.
// Each raster render constructs a fresh opentype.Face from the underlying read-only font.
type Typeface struct {
	name   string
	digest string
	font   *sfnt.Font
}

var (
	defaultFontOnce sync.Once
	defaultFontVal  Typeface
)

// DefaultFont returns the bundled Apache-2.0 OpenSans-Bold.ttf (v1.10) typeface.
// Upstream laravolt/avatar also ships proprietary rockwell.ttf, which is not bundled.
func DefaultFont() Typeface {
	defaultFontOnce.Do(func() {
		tf, err := parseFontWithName("OpenSans-Bold.ttf", openSansBoldTTF)
		if err != nil {
			panic("avatar: failed to parse embedded OpenSans-Bold.ttf: " + err.Error())
		}
		defaultFontVal = tf
	})
	return defaultFontVal
}

// ParseFont parses a TrueType or OpenType font from raw bytes, copying the input slice
// so caller mutations cannot affect the parsed font or its cache digest.
// Corresponds to PHP's Avatar::setFont.
func ParseFont(data []byte) (Typeface, error) {
	return parseFontWithName("", data)
}

// LoadFont reads and parses a TrueType or OpenType font file from disk, enforcing
// [MaxFontBytes] before allocating the full buffer.
// Corresponds to PHP's Avatar::setFont($path).
func LoadFont(path string) (Typeface, error) {
	if path == "" {
		return Typeface{}, fmt.Errorf("%w: empty font path", ErrInvalidFont)
	}
	f, err := os.Open(path)
	if err != nil {
		// The path is not repeated: a font can be chosen by a request.
		return Typeface{}, fmt.Errorf("%w: %w", ErrInvalidFont, hidePath(err))
	}
	defer f.Close()
	data, err := readLimitedFont(f)
	if err != nil {
		return Typeface{}, err
	}
	return parseFontWithName(filepath.Base(path), data)
}

// LoadFontFS reads and parses a TrueType or OpenType font from fsys, enforcing
// [MaxFontBytes] before allocating the full buffer.
func LoadFontFS(fsys fs.FS, name string) (Typeface, error) {
	if fsys == nil {
		return Typeface{}, fmt.Errorf("%w: nil filesystem", ErrInvalidFont)
	}
	if name == "" {
		return Typeface{}, fmt.Errorf("%w: empty font name", ErrInvalidFont)
	}
	f, err := fsys.Open(name)
	if err != nil {
		return Typeface{}, fmt.Errorf("%w: %w", ErrInvalidFont, hidePath(err))
	}
	defer f.Close()
	data, err := readLimitedFont(f)
	if err != nil {
		return Typeface{}, err
	}
	return parseFontWithName(filepath.Base(name), data)
}

// readLimitedFont reads a font and checks its size. The error of a read hides
// the path: a font can be chosen by a request.
func readLimitedFont(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxFontBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidFont, hidePath(err))
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty font data", ErrInvalidFont)
	}
	if len(data) > MaxFontBytes {
		return nil, fmt.Errorf("%w: font exceeds %d bytes", ErrLimitExceeded, MaxFontBytes)
	}
	return data, nil
}

func parseFontWithName(fallbackName string, data []byte) (Typeface, error) {
	if len(data) == 0 {
		return Typeface{}, fmt.Errorf("%w: empty font data", ErrInvalidFont)
	}
	if len(data) > MaxFontBytes {
		return Typeface{}, fmt.Errorf("%w: font exceeds %d bytes", ErrLimitExceeded, MaxFontBytes)
	}
	// Copy data because sfnt.Parse retains references to its input slice.
	owned := make([]byte, len(data))
	copy(owned, data)

	parsed, err := opentype.Parse(owned)
	if err != nil {
		return Typeface{}, fmt.Errorf("%w: %w", ErrInvalidFont, err)
	}

	name := fallbackName
	if name == "" {
		var buf sfnt.Buffer
		if full, err := parsed.Name(&buf, sfnt.NameIDFull); err == nil && full != "" {
			name = full
		} else if fam, err := parsed.Name(&buf, sfnt.NameIDFamily); err == nil && fam != "" {
			name = fam
		}
	}
	sum := sha256.Sum256(owned)
	return Typeface{
		name:   name,
		digest: hex.EncodeToString(sum[:]),
		font:   parsed,
	}, nil
}

// Name returns the typeface display or file name.
func (t Typeface) Name() string {
	return t.name
}

// Digest is the SHA-256 of the typeface's bytes, hex encoded: two typefaces
// with the same digest render identically. Cache keys and file names use it.
func (t Typeface) Digest() string {
	return t.digest
}

// isZero reports whether t is an uninitialized Typeface.
func (t Typeface) isZero() bool {
	return t.font == nil
}
