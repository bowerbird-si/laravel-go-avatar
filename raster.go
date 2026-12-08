package avatar

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// rasterVersion tags raster output in cache keys, so a renderer change never
// reuses stale cached images.
const rasterVersion = "r2"

// Image renders the avatar as a transparent RGBA raster with a pure-Go
// anti-aliased renderer. It corresponds to PHP's Avatar::buildAvatar and
// Avatar::getImageObject. The circle follows GD's geometry, centered on
// (width/2, height/2) with a border ring borderSize pixels thick. Unlike PHP, a
// square's border radius rounds the raster corners too, and the initials "0" are
// drawn like any other text.
func (a Avatar) Image() (*image.NRGBA, error) {
	st := a.resolved()
	if err := checkDimensions(st.width, st.height); err != nil {
		return nil, err
	}

	bg, err := parseColor(st.background)
	if err != nil {
		return nil, fmt.Errorf("avatar: background: %w", err)
	}
	fg, err := parseColor(st.foreground)
	if err != nil {
		return nil, fmt.Errorf("avatar: foreground: %w", err)
	}
	border, err := parseColor(st.resolvedBorderColor())
	if err != nil {
		return nil, fmt.Errorf("avatar: border: %w", err)
	}

	img := image.NewNRGBA(image.Rect(0, 0, st.width, st.height))
	paintShape(img, st, bg, border)

	if st.initials == "" {
		return img, nil
	}
	face, err := st.font.newFace(st.fontSize)
	if err != nil {
		return nil, err
	}
	if err := drawInitials(img, face, st.fontSize, st.width, st.height, st.initials, fg); err != nil {
		return nil, err
	}
	return img, nil
}

func checkDimensions(width, height int) error {
	if width < 1 || height < 1 || width > MaxDimension || height > MaxDimension {
		return fmt.Errorf("%w: %dx%d must be within 1..%d pixels per side", ErrInvalidDimension, width, height, MaxDimension)
	}
	if width*height > MaxPixels {
		return fmt.Errorf("%w: %dx%d exceeds %d pixels", ErrLimitExceeded, width, height, MaxPixels)
	}
	return nil
}

// newFace builds a fresh font.Face sized like Intervention Image's GD driver:
// PHP passes round(size * 0.76, 6) points to GD, which lays text out at 96 DPI.
func (t Typeface) newFace(fontSize float64) (font.Face, error) {
	if t.font == nil {
		t = DefaultFont()
	}
	if fontSize <= 0 || math.IsNaN(fontSize) || math.IsInf(fontSize, 0) {
		return nil, fmt.Errorf("%w: font size %v", ErrInvalidOption, fontSize)
	}
	em := math.Round(fontSize*0.76*1e6) / 1e6 * 96.0 / 72.0
	return opentype.NewFace(t.font, &opentype.FaceOptions{
		Size:    em,
		DPI:     72,
		Hinting: font.HintingNone,
	})
}

// phpRound rounds half away from zero like PHP's round().
func phpRound(v float64) int {
	if v >= 0 {
		return int(math.Floor(v + 0.5))
	}
	return -int(math.Floor(-v + 0.5))
}

// phpTrunc truncates toward zero like PHP's intval() applied to a float.
func phpTrunc(v float64) int {
	return int(math.Trunc(v))
}

type glyphMetrics struct {
	xmin, xmax int // GD's rounded ink extents in whole pixels, relative to the baseline origin
	ymin, ymax int
	height     int
	ok         bool // the font has at least one glyph of the text
	over       bool // a glyph exceeded the raster budget

	// The ink as the font engine measures it, before rounding: 26.6 units in
	// 64 bits, so a long line cannot overflow. Placement that must stay inside
	// a margin works with these; ink says whether there is any.
	minX, maxX, minY, maxY int64
	ink                    bool

	// area is the ink of the line's glyphs together, in whole pixels.
	area int64
}

// rasterBudget bounds the glyph masks one render may allocate and rasterize,
// counted in pixels of ink: a mask is sized from its glyph's bounds, so one
// large glyph costs memory even on a small image. A glyph may cover four times
// the image, and a text four glyphs' worth. The budgets have a floor, so that
// ordinary text fits on a small image, and a ceiling of one largest image, so
// that no glyph costs more than that, whatever the font size asks for.
type rasterBudget struct {
	glyph int64 // the largest ink area of one glyph
	text  int64 // the largest ink area of one text, its lines together
}

// minGlyphInk keeps ordinary text on a small image; maxGlyphInk is the ink of
// the largest image, the most one glyph may ever cover.
const (
	minGlyphInk = 512 * 512
	maxGlyphInk = MaxDimension * MaxDimension
)

func rasterBudgetFor(width, height int) rasterBudget {
	glyph := min(max(4*int64(width)*int64(height), minGlyphInk), maxGlyphInk)
	return rasterBudget{glyph: glyph, text: glyph * 4}
}

// inkArea is a glyph's ink in whole pixels, each side rounded up.
func inkArea(b fixed.Rectangle26_6) int64 {
	w := int64(math.Ceil(float64(b.Max.X-b.Min.X) / 64))
	h := int64(math.Ceil(float64(b.Max.Y-b.Min.Y) / 64))
	return w * h
}

// measureLine mirrors GD's imageftbbox: per-glyph metrics rounded to whole
// pixels, placed as imagefttext places them, without kerning. It also follows
// the pen as [drawMeasured] does, kerning included, to hold the exact ink.
// Every glyph counts for the raster budget, the ones the font lacks included:
// the engine draws a fallback for those.
func measureLine(face font.Face, text string, fontSize float64, budget rasterBudget) glyphMetrics {
	m := glyphMetrics{minX: math.MaxInt64, minY: math.MaxInt64, maxX: math.MinInt64, maxY: math.MinInt64}
	limit := glyphLimit(fontSize)
	pen, penX := 0, int64(0)
	prev := rune(-1)
	for _, r := range text {
		if prev >= 0 {
			penX += int64(face.Kern(prev, r))
		}
		bounds, advance, ok := face.GlyphBounds(r)
		// The ink is charged before the font says whether it has the glyph:
		// an engine can size a mask for a missing one before it answers.
		m.area += inkArea(bounds)
		if glyphOverBudget(bounds, limit) || inkArea(bounds) > budget.glyph {
			return glyphMetrics{over: true}
		}
		if !ok {
			continue // nothing is drawn for it, and it does not move the pen
		}
		prev = r
		if bounds.Max.X > bounds.Min.X || bounds.Max.Y > bounds.Min.Y {
			m.minX, m.maxX = min(m.minX, penX+int64(bounds.Min.X)), max(m.maxX, penX+int64(bounds.Max.X))
			m.minY, m.maxY = min(m.minY, int64(bounds.Min.Y)), max(m.maxY, int64(bounds.Max.Y))
			m.ink = true
		}
		bearing := phpRound(float64(bounds.Min.X) / 64)
		width := phpRound(float64(bounds.Max.X-bounds.Min.X) / 64)
		height := phpRound(float64(bounds.Max.Y-bounds.Min.Y) / 64)
		top := phpRound(float64(bounds.Min.Y) / 64)
		bottom := phpRound(float64(bounds.Max.Y) / 64)
		if !m.ok {
			m.xmin, m.ymin, m.ymax = pen+bearing, top, bottom
			m.ok = true
		}
		m.xmax = pen + bearing + width
		m.ymin = min(m.ymin, top)
		m.ymax = max(m.ymax, bottom)
		m.height = max(m.height, height)
		pen += phpRound(float64(advance) / 64)
		penX += int64(advance)
	}
	return m
}

// glyphLimit is how far a glyph's ink may reach from its origin, for a font
// size: twice the font size plus 64 pixels to each side. The limit comes from
// the font size the package validated, never from the font file, which could
// declare anything. The font engine sizes a glyph's mask from these bounds
// before it draws, so a font that declares huge glyphs is refused here, not
// allocated.
func glyphLimit(fontSize float64) fixed.Int26_6 {
	return fixed.Int26_6((2*fontSize + 64) * 64)
}

func glyphOverBudget(b fixed.Rectangle26_6, limit fixed.Int26_6) bool {
	return b.Min.X < -limit || b.Max.X > limit || b.Min.Y < -limit || b.Max.Y > limit
}

// capHeight is the height of the capital T, from the font's fallback metrics
// when it has none.
func capHeight(face font.Face, fontSize float64, budget rasterBudget) (int, error) {
	m := measureLine(face, "T", fontSize, budget)
	if m.over {
		return 0, fmt.Errorf("%w: a glyph of the font is larger than the raster budget", ErrLimitExceeded)
	}
	if m.ok {
		return m.height, nil
	}
	metrics := face.Metrics()
	return phpRound(float64(metrics.Ascent-metrics.Descent) / 64 * 0.71), nil
}

// drawInitials places the text like Intervention Image's GD driver with
// Alignment::CENTER in both directions: the capital-letter box is centered on
// (width/2, height/2) and each line is centered by its ink extents. Every line
// is measured, and the whole text checked against the raster budget, before
// the first glyph is drawn; over the budget nothing is drawn.
func drawInitials(img *image.NRGBA, face font.Face, fontSize float64, width, height int, text string, fg color.NRGBA) error {
	budget := rasterBudgetFor(width, height)
	capH, err := capHeight(face, fontSize, budget)
	if err != nil {
		return err
	}
	lines := splitLines(text)
	measured := make([]glyphMetrics, len(lines))
	blockWidth := 0
	var ink int64
	for i, line := range lines {
		m := measureLine(face, line, fontSize, budget)
		if m.over {
			return fmt.Errorf("%w: a glyph of the initials is larger than the raster budget", ErrLimitExceeded)
		}
		ink += m.area
		if ink > budget.text {
			return fmt.Errorf("%w: the initials need more raster work than the budget of %d pixels of ink", ErrLimitExceeded, budget.text)
		}
		measured[i] = m
		if m.ok && m.xmax-m.xmin > blockWidth {
			blockWidth = m.xmax - m.xmin
		}
	}
	typo := measureLine(face, "Hy", fontSize, budget)
	if typo.over {
		return fmt.Errorf("%w: a glyph of the font is larger than the raster budget", ErrLimitExceeded)
	}
	leading := phpRound(float64(phpRound(float64(typo.height)*1.25)) * 0.8)

	cx, cy := width/2, height/2
	x0 := phpTrunc(float64(cx) - float64(blockWidth)/2)
	y := phpTrunc(float64(cy)-float64(capH)/2) + capH

	src := image.NewUniform(fg)
	for i, line := range lines {
		m := measured[i]
		if !m.ok {
			continue
		}
		// PHP: xAdjustment = intval(round((blockWidth - lineWidth) / 2)), lineWidth = xmax.
		xAdjust := phpRound(float64(blockWidth-m.xmax) / 2)
		origin := fixed.P(x0+xAdjust, y+i*leading)
		drawMeasured(img, face, line, int64(origin.X), int64(origin.Y), src)
	}
	return nil
}

// drawMeasured draws text glyph by glyph at the pen positions [measureLine]
// followed: the same kerning, the same advances, added in the same order, so
// the ink lands where the margins were computed for it. A glyph the font
// lacks is passed over before its mask is asked for, since an engine can
// rasterize a fallback before it reports the glyph missing.
func drawMeasured(img *image.NRGBA, face font.Face, text string, originX, originY int64, src *image.Uniform) {
	pen, prev := int64(0), rune(-1)
	for _, r := range text {
		if prev >= 0 {
			pen += int64(face.Kern(prev, r))
		}
		if _, ok := face.GlyphAdvance(r); !ok {
			continue
		}
		dr, mask, maskp, advance, ok := face.Glyph(fixed.Point26_6{X: fixed.Int26_6(originX + pen), Y: fixed.Int26_6(originY)}, r)
		if !ok {
			continue
		}
		prev = r
		draw.DrawMask(img, dr, src, image.Point{}, mask, maskp, draw.Over)
		pen += int64(advance)
	}
}

func splitLines(text string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			lines = append(lines, text[start:i])
			start = i + 1
		}
	}
	return append(lines, text[start:])
}

// signedDistance is negative inside a convex shape and positive outside.
type signedDistance func(px, py float64) float64

const sqrt2 = 1.4142135623730951

// coverage returns the fraction of pixel (x, y) covered by a convex shape given
// its signed distance function. Convexity decides the common cases exactly: all
// four corners inside means fully covered, and all four at least a diagonal's
// length outside means empty. Boundary pixels are supersampled 4x4.
func coverage(x, y int, sdf signedDistance) float64 {
	d0 := sdf(float64(x), float64(y))
	d1 := sdf(float64(x+1), float64(y))
	d2 := sdf(float64(x), float64(y+1))
	d3 := sdf(float64(x+1), float64(y+1))
	if d0 <= 0 && d1 <= 0 && d2 <= 0 && d3 <= 0 {
		return 1
	}
	if d0 >= sqrt2 && d1 >= sqrt2 && d2 >= sqrt2 && d3 >= sqrt2 {
		return 0
	}

	inside := 0
	for i := range 4 {
		for j := range 4 {
			px := float64(x) + (float64(i)+0.5)/4
			py := float64(y) + (float64(j)+0.5)/4
			if sdf(px, py) <= 0 {
				inside++
			}
		}
	}
	return float64(inside) / 16
}

func paintShape(img *image.NRGBA, st *state, bg, border color.NRGBA) {
	var outer, inner signedDistance
	switch st.shape {
	case Circle:
		cx := float64(st.width/2) + 0.5
		cy := float64(st.height/2) + 0.5
		disc := func(radius float64) signedDistance {
			return func(px, py float64) float64 { return math.Hypot(px-cx, py-cy) - radius }
		}
		if st.border.Size <= 0 {
			outer = disc(float64(st.width>>1) + 0.5)
		} else {
			// GD draws the fill with diameter width - border - 1 and strokes an
			// arc of diameter width - border with a borderSize thick brush.
			path := (st.width - st.border.Size) >> 1
			outer = disc(float64(path+(st.border.Size-1)>>1) + 0.5)
			if path-st.border.Size>>1 > 0 {
				inner = disc(float64(path-st.border.Size>>1) - 0.5)
			}
		}
	case Square:
		rounded := func(inset, radius float64) signedDistance {
			halfW := float64(st.width)/2 - inset
			halfH := float64(st.height)/2 - inset
			return func(px, py float64) float64 {
				qx := math.Abs(px-float64(st.width)/2) - (halfW - radius)
				qy := math.Abs(py-float64(st.height)/2) - (halfH - radius)
				return math.Min(math.Max(qx, qy), 0) + math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) - radius
			}
		}
		radius := float64(min(max(st.border.Radius, 0), st.width/2, st.height/2))
		outer = rounded(0, radius)
		if st.border.Size > 0 && 2*st.border.Size < st.width && 2*st.border.Size < st.height {
			inner = rounded(float64(st.border.Size), max(radius-float64(st.border.Size), 0))
		}
	default:
		return
	}

	b := img.Bounds()
	if inner == nil {
		// No ring of its own: a borderless shape, or one the border fills entirely.
		solid := bg
		if st.border.Size > 0 {
			solid = border
		}
		paintRegion(img, b, outer, solid)
		return
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			ring := coverage(x, y, outer)
			if ring <= 0 {
				continue
			}
			fill := coverage(x, y, inner)
			off := img.PixOffset(x, y)
			overShape(img.Pix, off, bg, fill)
			overShape(img.Pix, off, border, ring-fill)
		}
	}
}

func paintRegion(img *image.NRGBA, b image.Rectangle, sdf signedDistance, c color.NRGBA) {
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			cov := coverage(x, y, sdf)
			if cov > 0 {
				overShape(img.Pix, img.PixOffset(x, y), c, cov)
			}
		}
	}
}

// overShape composites color c onto the pixel at offset off with coverage cov.
func overShape(pix []byte, off int, c color.NRGBA, cov float64) {
	if cov <= 0 || c.A == 0 {
		return
	}
	cov = min(cov, 1)
	srcA := uint32(math.Round(cov * float64(c.A)))
	dstA := uint32(pix[off+3])
	outA := srcA + dstA*(255-srcA)/255
	if outA == 0 {
		return
	}
	blend := func(sc, dc uint8) uint8 {
		v := (uint32(sc)*srcA + uint32(dc)*dstA*(255-srcA)/255) / outA
		return uint8(min(v, 255))
	}
	pix[off] = blend(c.R, pix[off])
	pix[off+1] = blend(c.G, pix[off+1])
	pix[off+2] = blend(c.B, pix[off+2])
	pix[off+3] = uint8(outA)
}
