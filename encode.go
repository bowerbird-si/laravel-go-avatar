package avatar

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/HugoSmits86/nativewebp"
)

// Format is an output format of the raster encoders, plus SVG.
type Format uint8

// The supported formats. JPEGFormat covers both the "jpg" and "jpeg" spellings.
const (
	PNGFormat Format = iota + 1
	JPEGFormat
	WebPFormat
	SVGFormat
)

// Defaults of the encoders. The JPEG default is the quality of PHP's
// Avatar::save; the PNG default is zlib's own default, as in PHP.
const (
	DefaultJPEGQuality = 90
)

// MaxFormatNameBytes is the longest format name ParseFormat reads: no format
// name is longer than four letters.
const MaxFormatNameBytes = 16

// ParseFormat parses a format name: png, jpg, jpeg, webp or svg, in any case.
// It accepts what PHP's ImageExport validates, plus svg. A name longer than
// any format is refused before it is trimmed or changed, so a long input from
// a request costs nothing.
func ParseFormat(name string) (Format, error) {
	if len(name) > MaxFormatNameBytes {
		return 0, fmt.Errorf("%w: a format name has at most %d bytes", ErrUnsupportedFormat, MaxFormatNameBytes)
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "png":
		return PNGFormat, nil
	case "jpg", "jpeg":
		return JPEGFormat, nil
	case "webp":
		return WebPFormat, nil
	case "svg":
		return SVGFormat, nil
	default:
		return 0, fmt.Errorf("%w: unknown format; expected png, jpg, jpeg, webp or svg", ErrUnsupportedFormat)
	}
}

func (f Format) valid() bool {
	return f >= PNGFormat && f <= SVGFormat
}

// String returns the canonical format name.
func (f Format) String() string {
	switch f {
	case PNGFormat:
		return "png"
	case JPEGFormat:
		return "jpeg"
	case WebPFormat:
		return "webp"
	case SVGFormat:
		return "svg"
	default:
		return "unknown"
	}
}

// Extension returns the file extension without the dot.
func (f Format) Extension() string {
	if f == JPEGFormat {
		return "jpg"
	}
	return f.String()
}

// ContentType returns the MIME type.
func (f Format) ContentType() string {
	switch f {
	case PNGFormat:
		return "image/png"
	case JPEGFormat:
		return "image/jpeg"
	case WebPFormat:
		return "image/webp"
	case SVGFormat:
		return "image/svg+xml"
	default:
		return "application/octet-stream"
	}
}

type encodeSettings struct {
	quality      int
	pngLevel     png.CompressionLevel
	watermark    Watermark
	hasWatermark bool
}

// EncodeOption tunes an encoder. Quality applies to JPEG only: WebP output is
// always lossless, and PNG is always lossless.
type EncodeOption func(*encodeSettings) error

// Quality sets the JPEG quality, 1..100. The default is 90, like PHP's
// Avatar::save. It has no effect on PNG, WebP or SVG output.
func Quality(quality int) EncodeOption {
	return func(s *encodeSettings) error {
		if quality < 1 || quality > 100 {
			return fmt.Errorf("%w: quality %d must be within 1..100", ErrInvalidOption, quality)
		}
		s.quality = quality
		return nil
	}
}

// PNGCompression sets how hard the PNG encoder compresses: png.NoCompression,
// png.BestSpeed or png.BestCompression. The default, png.DefaultCompression,
// is zlib's own choice, as in PHP.
func PNGCompression(level png.CompressionLevel) EncodeOption {
	return func(s *encodeSettings) error {
		switch level {
		case png.DefaultCompression, png.NoCompression, png.BestSpeed, png.BestCompression:
			s.pngLevel = level
			return nil
		}
		return fmt.Errorf("%w: PNG compression level %d must be one of png's four: DefaultCompression, NoCompression, BestSpeed or BestCompression", ErrInvalidOption, level)
	}
}

// WithWatermark draws a watermark over the raster before it is encoded.
func WithWatermark(w Watermark) EncodeOption {
	return func(s *encodeSettings) error {
		if !w.valid {
			return fmt.Errorf("%w: watermark was not built with NewWatermark", ErrInvalidOption)
		}
		s.watermark = w
		s.hasWatermark = true
		return nil
	}
}

func applyEncodeOptions(opts []EncodeOption) (encodeSettings, error) {
	s := encodeSettings{quality: DefaultJPEGQuality, pngLevel: png.DefaultCompression}
	for _, opt := range opts {
		if opt == nil {
			return s, fmt.Errorf("%w: nil encode option", ErrInvalidOption)
		}
		if err := opt(&s); err != nil {
			return s, err
		}
	}
	return s, nil
}

// EncodeFingerprint identifies encode options by their settings: two option
// lists with the same settings have the same fingerprint, whatever their order
// and however they were built. A watermark's fields are hashed with their
// length and the exact float bits. The fingerprint does not stand for the
// bytes: two settings can render the same bytes and still differ, as two JPEG
// qualities do for a PNG. Caches keyed by rendered bytes include it.
func EncodeFingerprint(opts ...EncodeOption) (string, error) {
	set, err := applyEncodeOptions(opts)
	if err != nil {
		return "", err
	}
	if set.hasWatermark {
		w := set.watermark
		margin := w.margin
		if !w.marginSet {
			margin = -1 // 5% of the width, which the avatar supplies
		}
		h := sha256.New()
		// w2 replaces the original color alpha instead of multiplying it.
		// Encode exact float bits and prefix every field with its length.
		hashFields(h, "w2", strconv.Itoa(set.quality), strconv.Itoa(int(set.pngLevel)), w.text,
			string(w.position), w.color, strconv.FormatUint(math.Float64bits(w.opacity), 16),
			strconv.FormatUint(math.Float64bits(w.fontSize), 16), strconv.Itoa(margin))
		return hex.EncodeToString(h.Sum(nil))[:32], nil
	}
	return fmt.Sprintf("q%d;p%d", set.quality, set.pngLevel), nil
}

// rendered draws the avatar, with its watermark when one is set.
func (a Avatar) rendered(opts []EncodeOption) (image.Image, encodeSettings, error) {
	set, err := applyEncodeOptions(opts)
	if err != nil {
		return nil, set, err
	}
	img, err := a.Image()
	if err != nil {
		return nil, set, err
	}
	if set.hasWatermark {
		if err := drawWatermark(img, set.watermark, a.resolved()); err != nil {
			return nil, set, err
		}
	}
	return img, set, nil
}

// Encode returns the avatar in the given format. SVG output is validated with
// [Avatar.ValidateSafeSVG] first; use [Avatar.SVG] for the exact PHP string.
// JPEG output composites transparency onto white, as PHP does.
func (a Avatar) Encode(format Format, opts ...EncodeOption) ([]byte, error) {
	var buf bytes.Buffer
	if err := a.EncodeTo(&buf, format, opts...); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// EncodeTo writes the avatar in the given format to w. It reports every write
// error, including for WebP, whose encoder ignores them.
func (a Avatar) EncodeTo(w io.Writer, format Format, opts ...EncodeOption) error {
	if !format.valid() {
		return fmt.Errorf("%w: %d", ErrUnsupportedFormat, format)
	}
	if err := ValidateEncode(format, opts...); err != nil {
		return err
	}
	if format == SVGFormat {
		svg, err := a.SafeSVG()
		if err != nil {
			return err
		}
		return writeAll(w, []byte(svg))
	}
	img, set, err := a.rendered(opts)
	if err != nil {
		return err
	}
	return encodeRaster(w, img, format, set)
}

// ValidateEncode reports whether format can be encoded with opts, before
// anything is rendered or written: an unknown format, an option that cannot
// be used, or a watermark with SVG, is an error.
func ValidateEncode(format Format, opts ...EncodeOption) error {
	if !format.valid() {
		return fmt.Errorf("%w: %d", ErrUnsupportedFormat, format)
	}
	set, err := applyEncodeOptions(opts)
	if err != nil {
		return err
	}
	if format == SVGFormat && set.hasWatermark {
		return fmt.Errorf("%w: watermarks apply to raster formats only", ErrInvalidOption)
	}
	return nil
}

func encodeRaster(w io.Writer, img image.Image, format Format, set encodeSettings) error {
	switch format {
	case PNGFormat:
		enc := png.Encoder{CompressionLevel: set.pngLevel}
		if err := enc.Encode(w, img); err != nil {
			return fmt.Errorf("avatar: png encode: %w", err)
		}
		return nil
	case JPEGFormat:
		if err := jpeg.Encode(w, flattenOnWhite(img), &jpeg.Options{Quality: set.quality}); err != nil {
			return fmt.Errorf("avatar: jpeg encode: %w", err)
		}
		return nil
	case WebPFormat:
		// nativewebp ignores its writer's errors, so encode in memory and copy.
		var buf bytes.Buffer
		if err := nativewebp.Encode(&buf, img, nil); err != nil {
			return fmt.Errorf("avatar: webp encode: %w", err)
		}
		return writeAll(w, buf.Bytes())
	default:
		return fmt.Errorf("%w: %d", ErrUnsupportedFormat, format)
	}
}

// EncodeImage writes any image in PNG, JPEG or WebP format with the same
// encoders the avatar methods use. The image may hold at most [MaxDimension]
// pixels per side and [MaxPixels] in total, like an avatar.
func EncodeImage(w io.Writer, img image.Image, format Format, opts ...EncodeOption) error {
	set, err := applyEncodeOptions(opts)
	if err != nil {
		return err
	}
	if format == SVGFormat {
		return fmt.Errorf("%w: EncodeImage encodes rasters only", ErrUnsupportedFormat)
	}
	b := img.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 {
		return fmt.Errorf("%w: an empty %dx%d image", ErrInvalidDimension, b.Dx(), b.Dy())
	}
	if b.Dx() > MaxDimension || b.Dy() > MaxDimension || b.Dx()*b.Dy() > MaxPixels {
		return fmt.Errorf("%w: a %dx%d image exceeds %d pixels a side and %d in total",
			ErrLimitExceeded, b.Dx(), b.Dy(), MaxDimension, MaxPixels)
	}
	return encodeRaster(w, img, format, set)
}

// flattenOnWhite composites an image onto a white background, for JPEG output.
// The source's colors are premultiplied, so each channel gains the share the
// transparency leaves open.
func flattenOnWhite(src image.Image) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	const max = uint32(0xffff)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bb, a := src.At(x, y).RGBA()
			off := dst.PixOffset(x-b.Min.X, y-b.Min.Y)
			dst.Pix[off+0] = uint8((r + max - a) >> 8)
			dst.Pix[off+1] = uint8((g + max - a) >> 8)
			dst.Pix[off+2] = uint8((bb + max - a) >> 8)
			dst.Pix[off+3] = 0xff
		}
	}
	return dst
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// PNG returns the avatar as a PNG image.
func (a Avatar) PNG() ([]byte, error) { return a.Encode(PNGFormat) }

// JPEG returns the avatar as a JPEG image at the given quality (1..100).
func (a Avatar) JPEG(quality int) ([]byte, error) { return a.Encode(JPEGFormat, Quality(quality)) }

// WebP returns the avatar as a lossless WebP image. PHP writes lossy WebP
// unless the quality is 100.
func (a Avatar) WebP() ([]byte, error) { return a.Encode(WebPFormat) }

// Base64 returns the avatar as a PNG data URI, "data:image/png;base64,...",
// PHP's Avatar::toBase64 without its cache. It corresponds to PHP's __toString too.
func (a Avatar) Base64() (string, error) { return a.DataURI(PNGFormat) }

// DataURI returns the avatar encoded in the given format as a data URI.
func (a Avatar) DataURI(format Format, opts ...EncodeOption) (string, error) {
	data, err := a.Encode(format, opts...)
	if err != nil {
		return "", err
	}
	return "data:" + format.ContentType() + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// Save writes the avatar to path, with the format taken from the file
// extension (png, jpg, jpeg, webp or svg). It is PHP's Avatar::save, where the
// quality argument corresponds to [Quality]. The file is written to a temporary
// file first, flushed to the disk and renamed into place, so a failed write
// never damages an existing one. path is the application's to choose: pass a
// constant or a path built with [SanitizeFilename], never a request's value.
func (a Avatar) Save(path string, opts ...EncodeOption) error {
	// The extension goes to the parser as it is: the parser bounds it before it
	// changes anything, so a long one from a request is refused unread.
	ext := strings.TrimPrefix(filepath.Ext(path), ".")
	format, err := ParseFormat(ext)
	if err != nil {
		// The path is not repeated: its file name can come from a request.
		return fmt.Errorf("%w: cannot read the format from the file extension", err)
	}
	// An invalid option, or a watermark with SVG, fails before anything is created.
	if err := ValidateEncode(format, opts...); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".avatar-*.tmp")
	if err != nil {
		return fmt.Errorf("avatar: %w", hidePath(err))
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := a.EncodeTo(tmp, format, opts...); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("avatar: %w", hidePath(err))
	}
	// The mode is set through the open file, not by a second lookup of its name.
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("avatar: %w", hidePath(err))
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("avatar: %w", hidePath(err))
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("avatar: %w", hidePath(err))
	}
	return nil
}
