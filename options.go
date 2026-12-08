package avatar

import (
	"errors"
	"fmt"
	"math"
	"unicode/utf8"
)

// Sentinel errors. Every error the package returns wraps exactly one of them;
// test with errors.Is.
var (
	// ErrInvalidOption reports an unusable option value, such as a nil option or a
	// non-finite font size.
	ErrInvalidOption = errors.New("avatar: invalid option")
	// ErrInvalidShape reports a shape other than Circle or Square.
	ErrInvalidShape = errors.New("avatar: invalid shape")
	// ErrInvalidDimension reports a width or height outside 1..MaxDimension, or
	// an image above MaxPixels.
	ErrInvalidDimension = errors.New("avatar: invalid dimension")
	// ErrInvalidColor reports a color string the raster renderer cannot parse.
	ErrInvalidColor = errors.New("avatar: invalid color")
	// ErrUnknownTheme reports a selected theme that was never registered.
	ErrUnknownTheme = errors.New("avatar: unknown theme")
	// ErrInvalidFont reports font data or a font file that could not be parsed.
	ErrInvalidFont = errors.New("avatar: invalid font")
	// ErrUnsupportedFormat reports an unknown output format or file extension.
	ErrUnsupportedFormat = errors.New("avatar: unsupported format")
	// ErrUnsafeSVG reports an avatar whose SVG is not safe to embed in HTML,
	// serve as image/svg+xml or publish, because of an attribute or a control
	// character. See [Avatar.ValidateSafeSVG].
	ErrUnsafeSVG = errors.New("avatar: unsafe svg")
	// ErrLimitExceeded reports input above one of the package's resource limits,
	// such as MaxNameBytes or MaxBatchSize.
	ErrLimitExceeded = errors.New("avatar: limit exceeded")
)

// Resource limits bound the work one call can cause.
const (
	// MaxDimension is the largest width or height in pixels.
	MaxDimension = 2048
	// MaxPixels is the largest width * height of one image or sprite sheet.
	MaxPixels = MaxDimension * MaxDimension
	// MaxNameBytes is the longest name accepted by [Avatar.Create].
	MaxNameBytes = 16 << 10
	// MaxChars caps Chars, in both directions, so the default generator's work
	// stays bounded.
	MaxChars = 64
	// MaxInitialsBytes caps the initials a custom generator may return.
	MaxInitialsBytes = 4096
	// MaxFontBytes is the largest font file loaded.
	MaxFontBytes = 16 << 20
	// MaxSpriteVariations is the largest number of avatars in one sprite sheet.
	MaxSpriteVariations = 64
	// MaxBatchSize is the largest number of names in one batch export.
	MaxBatchSize = 1000
	// MaxPoolSize is the largest number of entries in a color or font pool.
	MaxPoolSize = 1024
	// MaxColorBytes is the longest color string accepted by an option.
	MaxColorBytes = 128
	// MaxFontFamilyBytes is the longest SVG font-family accepted by an option.
	MaxFontFamilyBytes = 256
	// MaxCachedDataURIBytes is the longest PNG data URI read back from a cache.
	MaxCachedDataURIBytes = 4 << 20
	// MaxDuplicateHashBytes is the largest stored file the duplicate cleanup
	// reads to compare contents; larger files are never treated as duplicates.
	MaxDuplicateHashBytes = 8 << 20
	// MaxThemeNames is the largest number of names in one theme selection.
	MaxThemeNames = 64
)

type fieldSet uint32

const (
	fShape fieldSet = 1 << iota
	fChars
	fBackgrounds
	fForegrounds
	fFonts
	fFontSize
	fWidth
	fHeight
	fResponsive
	fASCII
	fUppercase
	fRTL
	fBorderSize
	fBorderColor
	fBorderRadius
	fFontFamily
	fBackground
	fForeground
	fFont
)

var attributeFields = []fieldSet{
	fShape, fChars, fBackgrounds, fForegrounds, fFonts, fFontSize, fWidth, fHeight, fResponsive,
	fASCII, fUppercase, fRTL, fBorderSize, fBorderColor, fBorderRadius, fFontFamily,
	fBackground, fForeground, fFont,
}

func (f fieldSet) has(other fieldSet) bool { return f&other != 0 }

// settings is the configuration being built: attribute values, pools, and the
// package-wide choices (themes, theme selection, initials generator, random source).
// set records which fields were given, so a theme can inherit the rest.
type settings struct {
	set fieldSet

	shape       Shape
	chars       int
	backgrounds []string
	foregrounds []string
	fonts       []Typeface
	fontSize    float64
	width       int
	height      int
	responsive  bool
	ascii       bool
	uppercase   bool
	rtl         bool
	border      BorderStyle
	fontFamily  string
	background  string
	foreground  string
	font        Typeface

	themes       []namedTheme
	theme        []string
	themeSet     bool
	generator    InitialsGenerator
	generatorSet bool
	random       func() byte
	randomSet    bool
}

func emptySettings() settings {
	return settings{generator: DefaultInitials(), random: defaultRandomLetter}
}

// standaloneSettings are PHP's fallback values: what `new Avatar` uses without
// configuration.
func standaloneSettings() settings {
	s := settings{
		shape:       Circle,
		chars:       2,
		backgrounds: []string{"#CCCCCC"},
		foregrounds: []string{"#FFFFFF"},
		fonts:       []Typeface{DefaultFont()},
		fontSize:    48,
		width:       100,
		height:      100,
		border:      BorderStyle{Size: 1, Color: "foreground"},
	}
	s.set = ^fieldSet(0)
	return s
}

// values returns the attributes and pools, without the package-wide choices.
func (s *settings) values() settings {
	out := *s
	out.themes = nil
	out.theme = nil
	out.themeSet = false
	out.generatorSet = false
	out.randomSet = false
	out.set = allAttributeFields()
	return out
}

func allAttributeFields() fieldSet {
	var f fieldSet
	for _, a := range attributeFields {
		f |= a
	}
	return f
}

func (s *settings) clone() settings {
	out := *s
	out.backgrounds = cloneStrings(s.backgrounds)
	out.foregrounds = cloneStrings(s.foregrounds)
	out.fonts = cloneFonts(s.fonts)
	out.themes = cloneThemes(s.themes)
	out.theme = cloneStrings(s.theme)
	return out
}

// overlay returns s with every field set in delta replaced: the theme inheritance
// of PHP's validateConfig.
func (s *settings) overlay(delta settings) settings {
	out := s.clone()
	for _, f := range attributeFields {
		if delta.set.has(f) {
			settingsField(&out, &delta, f)
		}
	}
	out.set = allAttributeFields()
	return out
}

func settingsField(dst, src *settings, f fieldSet) {
	switch f {
	case fShape:
		dst.shape = src.shape
	case fChars:
		dst.chars = src.chars
	case fBackgrounds:
		dst.backgrounds = cloneStrings(src.backgrounds)
	case fForegrounds:
		dst.foregrounds = cloneStrings(src.foregrounds)
	case fFonts:
		dst.fonts = cloneFonts(src.fonts)
	case fFontSize:
		dst.fontSize = src.fontSize
	case fWidth:
		dst.width = src.width
	case fHeight:
		dst.height = src.height
	case fResponsive:
		dst.responsive = src.responsive
	case fASCII:
		dst.ascii = src.ascii
	case fUppercase:
		dst.uppercase = src.uppercase
	case fRTL:
		dst.rtl = src.rtl
	case fBorderSize:
		dst.border.Size = src.border.Size
	case fBorderColor:
		dst.border.Color = src.border.Color
	case fBorderRadius:
		dst.border.Radius = src.border.Radius
	case fFontFamily:
		dst.fontFamily = src.fontFamily
	case fBackground:
		dst.background = src.background
	case fForeground:
		dst.foreground = src.foreground
	case fFont:
		dst.font = src.font
	}
}

func stateField(dst *state, src *settings, f fieldSet) {
	switch f {
	case fShape:
		dst.shape = src.shape
	case fChars:
		dst.chars = src.chars
	case fBackgrounds:
		dst.backgrounds = cloneStrings(src.backgrounds)
	case fForegrounds:
		dst.foregrounds = cloneStrings(src.foregrounds)
	case fFonts:
		dst.fonts = cloneFonts(src.fonts)
	case fFontSize:
		dst.fontSize = src.fontSize
	case fWidth:
		dst.width = src.width
	case fHeight:
		dst.height = src.height
	case fResponsive:
		dst.responsive = src.responsive
	case fASCII:
		dst.ascii = src.ascii
	case fUppercase:
		dst.uppercase = src.uppercase
	case fRTL:
		dst.rtl = src.rtl
	case fBorderSize:
		dst.border.Size = src.border.Size
	case fBorderColor:
		dst.border.Color = src.border.Color
	case fBorderRadius:
		dst.border.Radius = src.border.Radius
	case fFontFamily:
		dst.fontFamily = src.fontFamily
	case fBackground:
		dst.background = src.background
	case fForeground:
		dst.foreground = src.foreground
	case fFont:
		dst.font = src.font
	}
}

func applyOptions(opts []Option, s *settings, allowConfig bool) error {
	for _, opt := range opts {
		if opt == nil {
			return fmt.Errorf("%w: nil option", ErrInvalidOption)
		}
		if err := opt(s); err != nil {
			return err
		}
	}
	if !allowConfig && (s.themeSet || len(s.themes) > 0 || s.generatorSet || s.randomSet) {
		return fmt.Errorf("%w: themes, the theme selection, the generator and the random source cannot be set inside a theme or ApplyTheme", ErrInvalidOption)
	}
	return nil
}

func checkColor(role, c string) error {
	// The value is not repeated in the error: a color can come from a request.
	if len(c) > MaxColorBytes {
		return fmt.Errorf("%w: %s color has %d bytes, the limit is %d", ErrInvalidOption, role, len(c), MaxColorBytes)
	}
	if !utf8.ValidString(c) {
		return fmt.Errorf("%w: %s color is not valid UTF-8", ErrInvalidOption, role)
	}
	return nil
}

func checkDimension(width, height int) error {
	if height == 0 {
		height = width
	}
	err := checkDimensions(width, height)
	if err != nil {
		return fmt.Errorf("%w: %dx%d", ErrInvalidDimension, width, height)
	}
	return nil
}

func checkBorderSize(size int) error {
	if size < 0 || size > MaxDimension {
		return fmt.Errorf("%w: border size %d must be within 0..%d", ErrInvalidOption, size, MaxDimension)
	}
	return nil
}

func checkFontSize(size float64) error {
	if size <= 0 || size > MaxDimension || math.IsNaN(size) || math.IsInf(size, 0) {
		return fmt.Errorf("%w: font size %v must be finite and within (0, %d]", ErrInvalidOption, size, MaxDimension)
	}
	return nil
}

// Options groups options into one [Option].
func Options(opts ...Option) Option {
	return func(s *settings) error { return applyOptions(opts, s, true) }
}

// ConfigDefaults applies the defaults of PHP's config/config.php: the four
// built-in themes with "colorful" selected, its color palettes, a border in the
// background color and the bundled Open Sans Bold. Without it, [New] uses PHP's
// standalone defaults (gray background, border in the foreground color).
func ConfigDefaults() Option {
	return Options(
		Backgrounds("#f44336", "#E91E63", "#9C27B0", "#673AB7", "#3F51B5", "#2196F3", "#03A9F4",
			"#00BCD4", "#009688", "#4CAF50", "#8BC34A", "#CDDC39", "#FFC107", "#FF9800", "#FF5722"),
		Foregrounds("#FFFFFF"),
		Fonts(DefaultFont()),
		BorderColor("background"),
		BuiltinThemes(),
		Theme("colorful"),
	)
}

// HDDefaults applies the HD dimensions of PHP's config/config-hd.php: 512x512
// pixels with font size 192.
func HDDefaults() Option {
	return Options(Dimension(512, 512), FontSize(192))
}

// Backgrounds sets the pool background colors are picked from, PHP's `backgrounds`.
// An empty pool keeps the current background.
func Backgrounds(colors ...string) Option {
	return func(s *settings) error {
		if len(colors) > MaxPoolSize {
			return fmt.Errorf("%w: more than %d colors in a pool", ErrLimitExceeded, MaxPoolSize)
		}
		for _, c := range colors {
			if err := checkColor("background", c); err != nil {
				return err
			}
		}
		s.backgrounds = cloneStrings(colors)
		s.set |= fBackgrounds
		return nil
	}
}

// Foregrounds sets the pool foreground colors are picked from, PHP's `foregrounds`.
// An empty pool keeps the current foreground.
func Foregrounds(colors ...string) Option {
	return func(s *settings) error {
		if len(colors) > MaxPoolSize {
			return fmt.Errorf("%w: more than %d colors in a pool", ErrLimitExceeded, MaxPoolSize)
		}
		for _, c := range colors {
			if err := checkColor("foreground", c); err != nil {
				return err
			}
		}
		s.foregrounds = cloneStrings(colors)
		s.set |= fForegrounds
		return nil
	}
}

// Fonts sets the pool typefaces are picked from, PHP's `fonts`.
func Fonts(fonts ...Typeface) Option {
	return func(s *settings) error {
		if len(fonts) > MaxPoolSize {
			return fmt.Errorf("%w: more than %d fonts in a pool", ErrLimitExceeded, MaxPoolSize)
		}
		for i, f := range fonts {
			if f.isZero() {
				return fmt.Errorf("%w: font %d is not a parsed typeface", ErrInvalidFont, i)
			}
		}
		s.fonts = cloneFonts(fonts)
		s.set |= fFonts
		return nil
	}
}

// AddTheme registers a named theme built from the given options, PHP's
// `Avatar::addTheme`. Every attribute the options leave out is inherited from the
// base configuration when the theme is applied.
func AddTheme(name string, opts ...Option) Option {
	return func(s *settings) error {
		if !validThemeName(name) {
			return fmt.Errorf("%w: a theme name must be 1..64 letters, digits, '-', '_' or '.'", ErrInvalidOption)
		}
		partial := emptySettings()
		if err := applyOptions(opts, &partial, false); err != nil {
			return err
		}
		partial.theme, partial.themeSet, partial.generatorSet, partial.randomSet = nil, false, false, false
		s.themes = append(s.themes, namedTheme{name: name, s: partial})
		return nil
	}
}

// Theme selects the themes one is picked from by the name's hash, PHP's
// `config.theme` and `Avatar::setTheme`. Pass one name or several, at most
// [MaxThemeNames], each a registered theme's name or "*". In the options for
// [New], "*" selects every registered theme; inside a list on an avatar it is
// expanded the same way, while a lone "*" on an avatar is an error, because
// PHP's setTheme ignores it there. A name that is not registered is an error
// when the options are applied, unlike PHP's no-op.
func Theme(names ...string) Option {
	return func(s *settings) error {
		if len(names) == 0 {
			return fmt.Errorf("%w: theme selection is empty", ErrInvalidOption)
		}
		if len(names) > MaxThemeNames {
			return fmt.Errorf("%w: %d theme names, the limit is %d", ErrLimitExceeded, len(names), MaxThemeNames)
		}
		for i, name := range names {
			// The name is not repeated in the error: a theme can be chosen by a request.
			if name != "*" && !validThemeName(name) {
				return fmt.Errorf("%w: theme %d of the selection is not a theme name: expected 1..64 letters, digits, '-', '_', '.' or \"*\"", ErrUnknownTheme, i+1)
			}
		}
		s.theme = cloneStrings(names)
		s.themeSet = true
		return nil
	}
}

// Generator replaces the initials generator, PHP's `Avatar::setGenerator`.
// The generator must be safe for concurrent use.
func Generator(g InitialsGenerator) Option {
	return func(s *settings) error {
		if isTypedNil(g) {
			return fmt.Errorf("%w: nil initials generator", ErrInvalidOption)
		}
		s.generator = g
		s.generatorSet = true
		return nil
	}
}

// RandomLetter supplies the letter drawn when the name is empty, which then
// selects the colors like any other name. PHP draws a random A..Z; the default
// here does the same with math/rand/v2. Use it for deterministic tests.
func RandomLetter(fn func() byte) Option {
	return func(s *settings) error {
		if fn == nil {
			return fmt.Errorf("%w: nil random letter function", ErrInvalidOption)
		}
		s.random = fn
		s.randomSet = true
		return nil
	}
}

// Background fixes the background color, PHP's `setBackground`.
func Background(color string) Option {
	return func(s *settings) error {
		if err := checkColor("background", color); err != nil {
			return err
		}
		s.background = color
		s.set |= fBackground
		return nil
	}
}

// Foreground fixes the foreground color, PHP's `setForeground`.
func Foreground(color string) Option {
	return func(s *settings) error {
		if err := checkColor("foreground", color); err != nil {
			return err
		}
		s.foreground = color
		s.set |= fForeground
		return nil
	}
}

// Font fixes the typeface, PHP's `setFont`. Unlike PHP, an unparsed (zero)
// Typeface is an error rather than silently ignored.
func Font(f Typeface) Option {
	return func(s *settings) error {
		if f.isZero() {
			return fmt.Errorf("%w: font is not a parsed typeface", ErrInvalidFont)
		}
		s.font = f
		s.set |= fFont
		return nil
	}
}

// FontFamily sets the SVG font-family attribute, PHP's `setFontFamily`. It has
// no effect on raster output. "" and "0" omit the attribute.
func FontFamily(family string) Option {
	return func(s *settings) error {
		if len(family) > MaxFontFamilyBytes || !utf8.ValidString(family) {
			return fmt.Errorf("%w: font family must be valid UTF-8 of at most %d bytes", ErrInvalidOption, MaxFontFamilyBytes)
		}
		s.fontFamily = family
		s.set |= fFontFamily
		return nil
	}
}

// FontSize sets the font size in pixels, PHP's `setFontSize`. It must be finite
// and within (0, MaxDimension].
func FontSize(size float64) Option {
	return func(s *settings) error {
		if err := checkFontSize(size); err != nil {
			return err
		}
		s.fontSize = size
		s.set |= fFontSize
		return nil
	}
}

// Size sets both the width and the height in pixels, PHP's `setDimension($width)`.
func Size(pixels int) Option {
	return Dimension(pixels, pixels)
}

// Dimension sets the width and height in pixels, PHP's `setDimension($width, $height)`.
// A height of 0 means the width. Both must be within 1..MaxDimension and their
// product at most MaxPixels.
func Dimension(width, height int) Option {
	return func(s *settings) error {
		if err := checkDimension(width, height); err != nil {
			return err
		}
		if height == 0 {
			height = width
		}
		s.width, s.height = width, height
		s.set |= fWidth | fHeight
		return nil
	}
}

// WithShape sets the background shape, PHP's `setShape`. Only [Circle] and
// [Square] are accepted; PHP throws only when a raster is rendered.
func WithShape(shape Shape) Option {
	return func(s *settings) error {
		if shape != Circle && shape != Square {
			return fmt.Errorf("%w: shape must be circle or square", ErrInvalidShape)
		}
		s.shape = shape
		s.set |= fShape
		return nil
	}
}

// Chars sets how many characters the initials have at most, PHP's `setChars`.
// A negative value drops characters from the end, as in PHP's mb_substr.
func Chars(n int) Option {
	return func(s *settings) error {
		if n > MaxChars || n < -MaxChars {
			return fmt.Errorf("%w: chars %d must be within -%d..%d", ErrInvalidOption, n, MaxChars, MaxChars)
		}
		s.chars = n
		s.set |= fChars
		return nil
	}
}

// Responsive makes the SVG omit its width and height attributes, PHP's `setResponsive`.
func Responsive(on bool) Option {
	return func(s *settings) error {
		s.responsive = on
		s.set |= fResponsive
		return nil
	}
}

// ASCII transliterates the name to ASCII before taking initials, PHP's `ascii`.
func ASCII(on bool) Option {
	return func(s *settings) error {
		s.ascii = on
		s.set |= fASCII
		return nil
	}
}

// Uppercase uppercases the initials. Like PHP's strtoupper, it only changes a..z.
func Uppercase(on bool) Option {
	return func(s *settings) error {
		s.uppercase = on
		s.set |= fUppercase
		return nil
	}
}

// RTL reverses the initials for right-to-left scripts, PHP's `rtl`.
func RTL(on bool) Option {
	return func(s *settings) error {
		s.rtl = on
		s.set |= fRTL
		return nil
	}
}

// Border replaces the whole border: size in pixels, color ("foreground",
// "background" or a color string) and the corner radius of a square. It is
// PHP's `setBorder($size, $color, $radius)`.
func Border(size int, color string, radius int) Option {
	return func(s *settings) error {
		if err := checkBorderSize(size); err != nil {
			return err
		}
		if err := checkColor("border", color); err != nil {
			return err
		}
		if radius < 0 || radius > MaxDimension {
			return fmt.Errorf("%w: border radius %d must be within 0..%d", ErrInvalidOption, radius, MaxDimension)
		}
		s.border = BorderStyle{Size: size, Color: color, Radius: radius}
		s.set |= fBorderSize | fBorderColor | fBorderRadius
		return nil
	}
}

// BorderSize sets the border width in pixels, leaving its color and radius.
func BorderSize(pixels int) Option {
	return func(s *settings) error {
		if err := checkBorderSize(pixels); err != nil {
			return err
		}
		s.border.Size = pixels
		s.set |= fBorderSize
		return nil
	}
}

// BorderColor sets the border color: "foreground", "background" or a color string.
// It is PHP's `setBorder` color argument.
func BorderColor(color string) Option {
	return func(s *settings) error {
		if err := checkColor("border", color); err != nil {
			return err
		}
		s.border.Color = color
		s.set |= fBorderColor
		return nil
	}
}

// BorderRadius rounds the corners of a square, PHP's `setBorderRadius`.
func BorderRadius(pixels int) Option {
	return func(s *settings) error {
		if pixels < 0 || pixels > MaxDimension {
			return fmt.Errorf("%w: border radius %d must be within 0..%d", ErrInvalidOption, pixels, MaxDimension)
		}
		s.border.Radius = pixels
		s.set |= fBorderRadius
		return nil
	}
}

func validThemeName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}
