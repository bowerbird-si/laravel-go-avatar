package avatar

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"math"
)

// Position is where a watermark sits on the avatar. The zero value is BottomRight.
type Position string

// The watermark positions of PHP's ImageExport.
const (
	TopLeft     Position = "top-left"
	TopRight    Position = "top-right"
	BottomLeft  Position = "bottom-left"
	BottomRight Position = "bottom-right"
	Center      Position = "center"
)

// Watermark is a translucent text drawn over a raster with [WithWatermark].
// Build one with [NewWatermark].
type Watermark struct {
	text      string
	position  Position
	opacity   float64
	fontSize  float64
	color     string
	margin    int
	marginSet bool
	valid     bool
}

// WatermarkOption tunes a [Watermark].
type WatermarkOption func(*Watermark) error

// NewWatermark builds a watermark that draws text in the avatar's typeface.
// By default it sits bottom-right, at 8% of the width in size, 5% of the width
// from the edge, in white at 30% opacity, the picture PHP's defaults draw.
// Unlike PHP, the text is aligned to its corner, so it stays on the image.
func NewWatermark(text string, opts ...WatermarkOption) (Watermark, error) {
	if len(text) > MaxNameBytes {
		return Watermark{}, fmt.Errorf("%w: watermark text has %d bytes, the limit is %d", ErrLimitExceeded, len(text), MaxNameBytes)
	}
	w := Watermark{text: text, position: BottomRight, opacity: 0.3, color: "#FFFFFF"}
	for _, opt := range opts {
		if opt == nil {
			return Watermark{}, fmt.Errorf("%w: nil watermark option", ErrInvalidOption)
		}
		if err := opt(&w); err != nil {
			return Watermark{}, err
		}
	}
	w.valid = true
	return w, nil
}

// WatermarkPosition places the watermark. Any other position means bottom-right,
// as in PHP; only that is kept, so the text of an unknown one is not retained.
func WatermarkPosition(p Position) WatermarkOption {
	return func(w *Watermark) error {
		w.position = knownPosition(p)
		return nil
	}
}

// knownPosition is p when it names a position, and BottomRight otherwise.
func knownPosition(p Position) Position {
	switch p {
	case TopLeft, TopRight, BottomLeft, BottomRight, Center:
		return p
	}
	return BottomRight
}

// WatermarkOpacity multiplies the watermark color's alpha by opacity, which
// must be greater than 0 and at most 1. The default 0.3 matches PHP for an
// opaque color. PHP replaces the color's alpha instead and accepts zero.
func WatermarkOpacity(opacity float64) WatermarkOption {
	return func(w *Watermark) error {
		if opacity <= 0 || opacity > 1 || math.IsNaN(opacity) {
			return fmt.Errorf("%w: watermark opacity %v must be within (0, 1]", ErrInvalidOption, opacity)
		}
		w.opacity = opacity
		return nil
	}
}

// WatermarkFontSize sets the font size in pixels. Zero, the default, is 8% of the
// image width.
func WatermarkFontSize(pixels float64) WatermarkOption {
	return func(w *Watermark) error {
		if pixels < 0 || pixels > MaxDimension || math.IsNaN(pixels) || math.IsInf(pixels, 0) {
			return fmt.Errorf("%w: watermark font size %v must be within 0..%d", ErrInvalidOption, pixels, MaxDimension)
		}
		w.fontSize = pixels
		return nil
	}
}

// WatermarkColor sets the watermark color. The default is white.
func WatermarkColor(color string) WatermarkOption {
	return func(w *Watermark) error {
		if err := checkColor("watermark", color); err != nil {
			return err
		}
		w.color = color
		return nil
	}
}

// WatermarkMargin sets the distance from the image edge in pixels. Without it
// the margin is 5% of the image width, PHP's default.
func WatermarkMargin(pixels int) WatermarkOption {
	return func(w *Watermark) error {
		if pixels < 0 || pixels > MaxDimension {
			return fmt.Errorf("%w: watermark margin %d must be within 0..%d", ErrInvalidOption, pixels, MaxDimension)
		}
		w.margin, w.marginSet = pixels, true
		return nil
	}
}

// watermarkAnchor is PHP's calculateWatermarkPosition: the baseline start point
// of a left- and bottom-aligned watermark of the given font size.
func watermarkAnchor(position Position, width, height int, fontSize float64) (x, y int) {
	margin := int(float64(width) * 0.05) // PHP intval()
	switch position {
	case TopLeft:
		return margin, margin + int(fontSize)
	case TopRight:
		return width - margin, margin + int(fontSize)
	case BottomLeft:
		return margin, height - margin
	case Center:
		return width / 2, height / 2
	default:
		return width - margin, height - margin
	}
}

func (w Watermark) resolve(st *state) (fontSize float64, margin int) {
	fontSize = w.fontSize
	if fontSize == 0 {
		fontSize = float64(int(float64(st.width) * 0.08))
	}
	margin = w.margin
	if !w.marginSet {
		margin = int(float64(st.width) * 0.05)
	}
	return fontSize, margin
}

func drawWatermark(img *image.NRGBA, wm Watermark, st *state) (err error) {
	if wm.text == "" {
		return nil
	}
	fontSize, margin := wm.resolve(st)
	if fontSize < 1 {
		return fmt.Errorf("%w: the image is %d pixels wide, too small for a watermark (its font size would be %v)", ErrLimitExceeded, st.width, fontSize)
	}
	c, err := parseColor(wm.color)
	if err != nil {
		return fmt.Errorf("avatar: watermark: %w", err)
	}
	c.A = uint8(math.Round(wm.opacity * float64(c.A)))
	face, err := st.font.newFace(fontSize)
	if err != nil {
		return fmt.Errorf("avatar: watermark: %w", err)
	}
	budget := rasterBudgetFor(st.width, st.height)
	m := measureLine(face, wm.text, fontSize, budget)
	if m.over {
		return fmt.Errorf("%w: a glyph of the watermark is larger than the raster budget", ErrLimitExceeded)
	}
	if !m.ink {
		return nil // nothing to draw, as for blank text
	}
	if err := watermarkFits(m, budget, st.width, st.height, margin); err != nil {
		return err
	}

	// The baseline origin that puts the ink at its corner's margin, in the font
	// engine's own measurements; the text is then drawn at the measured positions.
	edge, wide, tall := int64(margin)<<6, int64(st.width)<<6, int64(st.height)<<6
	var x, y int64
	switch wm.position {
	case TopLeft:
		x, y = edge-m.minX, edge-m.minY
	case TopRight:
		x, y = wide-edge-m.maxX, edge-m.minY
	case BottomLeft:
		x, y = edge-m.minX, tall-edge-m.maxY
	case Center:
		x, y = int64(st.width/2)<<6-(m.minX+m.maxX)/2, int64(st.height/2)<<6-(m.minY+m.maxY)/2
	default:
		x, y = wide-edge-m.maxX, tall-edge-m.maxY
	}
	drawMeasured(img, face, wm.text, x, y, image.NewUniform(c))
	return nil
}

// watermarkFits reports whether a measured watermark can be drawn on an image
// of width x height inside its margin. Its glyphs are bounded as a sum, since
// they can overlap and still fit the image, and its ink must lie between the
// margins, measured as the font engine measures it: an image too small for it
// is an error, not a clipped watermark.
func watermarkFits(m glyphMetrics, budget rasterBudget, width, height, margin int) error {
	if m.area > budget.text {
		return fmt.Errorf("%w: the watermark needs more raster work than the budget of %d pixels of ink", ErrLimitExceeded, budget.text)
	}
	inkW, inkH := m.maxX-m.minX, m.maxY-m.minY
	if inkW > int64(width-2*margin)*64 || inkH > int64(height-2*margin)*64 {
		return fmt.Errorf("%w: a watermark of %dx%d pixels does not fit a %dx%d image inside a %d pixel margin",
			ErrLimitExceeded, (inkW+63)/64, (inkH+63)/64, width, height, margin)
	}
	return nil
}

// Placeholder returns a blurred PNG data URI of the avatar at width x height,
// for lazy loading. It is PHP's HDAvatarResponse::toPlaceholder, which fails on
// Intervention Image 4: the font size is a quarter of the width, and the avatar
// itself is not changed.
func (a Avatar) Placeholder(width, height int) (string, error) {
	small, err := a.With(Dimension(width, height), FontSize(float64(width)/4))
	if err != nil {
		return "", err
	}
	img, err := small.Image()
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := encodeRaster(&buf, blur(img, 5), PNGFormat, encodeSettings{quality: DefaultJPEGQuality, pngLevel: png.DefaultCompression}); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// blur applies rounds of a 3x3 Gaussian blur, like GD's IMG_FILTER_GAUSSIAN_BLUR
// called rounds times. Blending happens on premultiplied colors, so transparent
// edges do not darken.
func blur(src *image.NRGBA, rounds int) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if rounds <= 0 || w < 3 || h < 3 {
		return src
	}
	planes := make([]float64, w*h*4)
	for y := range h {
		for x := range w {
			i := src.PixOffset(x, y)
			alpha := float64(src.Pix[i+3]) / 255
			for c := range 4 {
				v := float64(src.Pix[i+c])
				if c < 3 {
					v *= alpha
				}
				planes[(y*w+x)*4+c] = v
			}
		}
	}

	tmp := make([]float64, len(planes))
	// One GD call convolves with the 3x3 [1 2 1; 2 4 2; 1 2 1] / 16 kernel,
	// which is the separable [1 2 1] / 4 kernel applied on both axes.
	convolve := func(from, to []float64, horizontal bool) {
		for y := range h {
			for x := range w {
				i := (y*w + x) * 4
				var neg, pos int
				if horizontal {
					neg, pos = clampi(x-1, w)-x, clampi(x+1, w)-x
				} else {
					neg, pos = (clampi(y-1, h)-y)*w, (clampi(y+1, h)-y)*w
				}
				for c := range 4 {
					to[i+c] = (from[i+neg*4+c] + 2*from[i+c] + from[i+pos*4+c]) / 4
				}
			}
		}
	}
	for range rounds {
		convolve(planes, tmp, true)
		convolve(tmp, planes, false)
	}

	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		a := planes[i*4+3]
		if a > 0 {
			for c := range 3 {
				out.Pix[i*4+c] = uint8(min(planes[i*4+c]/a*255+0.5, 255))
			}
		}
		out.Pix[i*4+3] = uint8(min(a+0.5, 255))
	}
	return out
}

func clampi(v, n int) int {
	if v < 0 {
		return 0
	}
	if v >= n {
		return n - 1
	}
	return v
}

// SpriteSheet lays avatars out side by side on one transparent image, left to
// right, each at the top of its slot. It is PHP's ImageExport::exportSpriteSheet
// without its bug that lets each variation's colors leak into the next: every
// avatar keeps its own style.
func SpriteSheet(avatars ...Avatar) (*image.NRGBA, error) {
	return SpriteSheetWithWidth(len(avatars), avatars...)
}

// SpriteSheetWithWidth is [SpriteSheet] with a fixed number of columns, PHP's
// sprite_width option. columns must be at least the number of avatars; unused
// columns stay transparent.
func SpriteSheetWithWidth(columns int, avatars ...Avatar) (*image.NRGBA, error) {
	if len(avatars) == 0 || len(avatars) > MaxSpriteVariations {
		return nil, fmt.Errorf("%w: a sprite sheet needs 1..%d avatars, got %d", ErrLimitExceeded, MaxSpriteVariations, len(avatars))
	}
	if columns < len(avatars) || columns > MaxSpriteVariations {
		return nil, fmt.Errorf("%w: %d columns must hold the %d avatars and be at most %d", ErrInvalidOption, columns, len(avatars), MaxSpriteVariations)
	}
	slot, row := 0, 0
	for _, a := range avatars {
		st := a.resolved()
		slot = max(slot, st.width)
		row = max(row, st.height)
	}
	if err := checkDimensions(slot*columns, row); err != nil {
		return nil, err
	}

	sheet := image.NewNRGBA(image.Rect(0, 0, slot*columns, row))
	for i, a := range avatars {
		img, err := a.Image()
		if err != nil {
			return nil, fmt.Errorf("avatar: sprite variation %d: %w", i, err)
		}
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				sheet.Set(i*slot+x, y, img.NRGBAAt(x, y))
			}
		}
	}
	return sheet, nil
}

// FileSizeEstimates holds PHP's rough byte estimates for the three raster formats.
type FileSizeEstimates struct {
	PNG  int
	JPEG int
	WebP int
}

// EstimateFileSizes returns PHP's rough estimates of the encoded sizes in
// bytes: 3.5 bytes per pixel for PNG, 0.5 for JPEG and 0.4 for WebP. It
// corresponds to ImageExport::estimateFileSizes.
func (a Avatar) EstimateFileSizes() FileSizeEstimates {
	st := a.resolved()
	pixels := float64(st.width) * float64(st.height)
	return FileSizeEstimates{
		PNG:  int(pixels * 3.5),
		JPEG: int(pixels * 0.5),
		WebP: int(pixels * 0.4),
	}
}
