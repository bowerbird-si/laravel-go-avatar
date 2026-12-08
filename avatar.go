package avatar

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"strconv"
	"sync"
)

// Version is the version of this module.
const Version = "0.1.0"

// Shape is the avatar's background form.
type Shape string

// The supported shapes, matching PHP's config key shape.
const (
	Circle Shape = "circle"
	Square Shape = "square"
)

// BorderStyle is the border of the shape, as configured.
type BorderStyle struct {
	// Size is the stroke width in pixels.
	Size int
	// Color is "foreground", "background", or any color string.
	Color string
	// Radius rounds the corners of a square.
	Radius int
}

// Avatar is an immutable, concurrency-safe avatar for one name. Its zero value is
// ready to use and matches PHP's `new Avatar` standalone defaults. Build one with
// [New] and [Create]; change attributes on a copy with [Avatar.With].
//
// It corresponds to PHP's Laravolt\Avatar\Avatar, minus its mutable state: every
// method returns a copy, so one Avatar can be shared between goroutines and used
// as the base for many names.
type Avatar struct {
	cfg   *config
	state state
}

// Option configures an [Avatar]. Options are applied in order by [New],
// [Avatar.With] and [AddTheme]. Attribute options correspond to PHP's fluent
// setters; pool and theme options correspond to its config array.
type Option func(*settings) error

// state holds the resolved attributes, mirroring the PHP object's properties.
type state struct {
	name       string
	initials   string
	pinned     fieldSet
	shape      Shape
	chars      int
	width      int
	height     int
	responsive bool
	fontSize   float64
	fontFamily string
	background string
	foreground string
	font       Typeface
	border     BorderStyle
	ascii      bool
	uppercase  bool
	rtl        bool

	backgrounds []string
	foregrounds []string
	fonts       []Typeface
}

// config is immutable after New; With clones it before changing anything.
type config struct {
	base      settings
	themes    []namedTheme
	theme     []string
	generator InitialsGenerator
	random    func() byte
}

type namedTheme struct {
	name string
	s    settings
}

var (
	defaultConfigOnce sync.Once
	defaultConfig     *config
	defaultState      state
)

func standalone() (*config, state) {
	defaultConfigOnce.Do(func() {
		cfg := &config{base: standaloneSettings(), generator: DefaultInitials(), random: defaultRandomLetter}
		st := zeroState(cfg.base)
		initTheme(&st, cfg, 0)
		defaultConfig, defaultState = cfg, st
	})
	return defaultConfig, defaultState
}

func defaultRandomLetter() byte {
	return byte('A' + rand.IntN(26))
}

func zeroState(base settings) state {
	return state{
		shape:       base.shape,
		chars:       base.chars,
		width:       base.width,
		height:      base.height,
		responsive:  base.responsive,
		fontSize:    base.fontSize,
		border:      base.border,
		ascii:       base.ascii,
		uppercase:   base.uppercase,
		rtl:         base.rtl,
		backgrounds: cloneStrings(base.backgrounds),
		foregrounds: cloneStrings(base.foregrounds),
		fonts:       cloneFonts(base.fonts),
		background:  "#CCCCCC",
		foreground:  "#FFFFFF",
		font:        DefaultFont(),
	}
}

// resolved returns a copy of the avatar's state, with standalone defaults for the
// zero Avatar.
func (a Avatar) resolved() *state {
	if a.cfg != nil {
		st := a.state
		return &st
	}
	cfg, st := standalone()
	_ = cfg
	return &st
}

// New creates an avatar from PHP's standalone defaults plus the given options.
// It corresponds to PHP's `new Avatar($config)`: options passed here are the
// config array, and they also form the base every theme inherits from.
func New(opts ...Option) (Avatar, error) {
	s := standaloneSettings()
	s.generator = DefaultInitials()
	s.random = defaultRandomLetter
	if err := applyOptions(opts, &s, true); err != nil {
		return Avatar{}, err
	}
	cfg := &config{
		base:      s.values(),
		theme:     s.theme,
		generator: s.generator,
		random:    s.random,
	}
	cfg.themes = finalizeThemes(s.themes, cfg.base)
	if err := checkThemeNames(cfg.theme, cfg.themes); err != nil {
		return Avatar{}, err
	}
	a := Avatar{cfg: cfg}
	zero := zeroState(cfg.base)
	a.state = zero
	initTheme(&a.state, cfg, 0)
	a.recomputeInitials()
	if err := a.checkInitials(); err != nil {
		return Avatar{}, err
	}
	return a, nil
}

// Create returns the avatar for name. It resolves the selected theme and picks
// the foreground, background and font from their pools by a hash of the name's
// bytes, as PHP's `Avatar::create` does. Attributes fixed with [Avatar.With] on
// the receiver stay fixed on every avatar created from it.
func (a Avatar) Create(name string) (Avatar, error) {
	if a.cfg == nil {
		fresh, err := New()
		if err != nil {
			return Avatar{}, err
		}
		a = fresh
	}
	if len(name) > MaxNameBytes {
		return Avatar{}, fmt.Errorf("%w: name has %d bytes, the limit is %d", ErrLimitExceeded, len(name), MaxNameBytes)
	}
	st := cloneState(&a.state)
	st.name = name
	initTheme(st, a.cfg, st.pinned)
	a.state = *st
	a.recomputeInitials()
	if err := a.checkInitials(); err != nil {
		return Avatar{}, err
	}
	return a, nil
}

// With returns a copy with the given options applied. Attribute options fix that
// attribute on the copy, also for later [Avatar.Create] calls; pool and theme
// options resolve the selection again. It corresponds to PHP's fluent setters.
func (a Avatar) With(opts ...Option) (Avatar, error) {
	if a.cfg == nil {
		fresh, err := New()
		if err != nil {
			return Avatar{}, err
		}
		a = fresh
	}
	if len(opts) == 0 {
		return a, nil
	}
	delta := emptySettings()
	if err := applyOptions(opts, &delta, true); err != nil {
		return Avatar{}, err
	}

	resolveAgain := false
	if delta.themeSet || len(delta.themes) > 0 || delta.generatorSet || delta.randomSet {
		cfg := &config{base: a.cfg.base, themes: a.cfg.themes, theme: a.cfg.theme, generator: a.cfg.generator, random: a.cfg.random}
		if delta.themeSet {
			// PHP's setTheme returns early for a string that names no theme, so
			// "*" alone does nothing on an avatar there, while a list with "*" in
			// it is expanded as in the configuration. The port reports the lone
			// wildcard, like any unknown name, and expands the list.
			if _, ok := lookupTheme(cfg.themes, "*"); !ok && len(delta.theme) == 1 && delta.theme[0] == "*" {
				return Avatar{}, fmt.Errorf(`%w: "*" selects themes in the options for New and inside a list; PHP's setTheme ignores it alone on an avatar`, ErrUnknownTheme)
			}
			cfg.theme = delta.theme
			resolveAgain = true
		}
		if len(delta.themes) > 0 {
			cfg.themes = upsertThemes(cfg.themes, finalizeThemes(delta.themes, cfg.base))
		}
		if delta.generatorSet {
			cfg.generator = delta.generator
		}
		if delta.randomSet {
			cfg.random = delta.random
		}
		if err := checkThemeNames(cfg.theme, cfg.themes); err != nil {
			return Avatar{}, err
		}
		a.cfg = cfg
	}

	st := cloneState(&a.state)
	pools := fBackgrounds | fForegrounds | fFonts
	for _, field := range attributeFields {
		if delta.set.has(field) {
			stateField(st, &delta, field)
			st.pinned |= field
			if field&pools != 0 {
				resolveAgain = true
			}
		}
	}
	a.state = *st
	if resolveAgain {
		initTheme(&a.state, a.cfg, a.state.pinned)
	}
	a.recomputeInitials()
	if err := a.checkInitials(); err != nil {
		return Avatar{}, err
	}
	return a, nil
}

// ApplyTheme overlays a partial configuration on the avatar's base settings and
// applies it, like PHP's `Avatar::applyTheme($config)`. It resets the shape,
// dimensions, pools, font and border to the configuration's values; the name,
// foreground, background and font family stay until the next [Avatar.Create] or
// theme change. Attributes fixed with [Avatar.With] are left alone.
func (a Avatar) ApplyTheme(opts ...Option) (Avatar, error) {
	if a.cfg == nil {
		fresh, err := New()
		if err != nil {
			return Avatar{}, err
		}
		a = fresh
	}
	delta := emptySettings()
	if err := applyOptions(opts, &delta, false); err != nil {
		return Avatar{}, err
	}
	full := a.cfg.base.overlay(delta)
	applySettings(&a.state, &full, a.state.pinned)
	a.recomputeInitials()
	if err := a.checkInitials(); err != nil {
		return Avatar{}, err
	}
	return a, nil
}

// Resize returns the avatar at a responsive size: its dimensions and font size
// change, the picked colors and font stay. A zero height means the width and a
// zero font size 37.5% of the width, as in PHP's responsive export.
func (a Avatar) Resize(size ResponsiveSize) (Avatar, error) {
	if size.Height == 0 {
		size.Height = size.Width
	}
	if size.FontSize == 0 {
		size.FontSize = float64(int(float64(size.Width) * 0.375))
	}
	return a.With(Dimension(size.Width, size.Height), FontSize(size.FontSize))
}

// Name returns the name the avatar was created for.
func (a Avatar) Name() string { return a.resolved().name }

// Initials returns the text drawn on the avatar.
func (a Avatar) Initials() string { return a.resolved().initials }

// Background returns the background color as configured.
func (a Avatar) Background() string { return a.resolved().background }

// Foreground returns the foreground color as configured.
func (a Avatar) Foreground() string { return a.resolved().foreground }

// Shape returns the background shape.
func (a Avatar) Shape() Shape { return a.resolved().shape }

// Width returns the image width in pixels.
func (a Avatar) Width() int { return a.resolved().width }

// Height returns the image height in pixels.
func (a Avatar) Height() int { return a.resolved().height }

// Chars returns the number of characters the initials have at most.
func (a Avatar) Chars() int { return a.resolved().chars }

// FontSize returns the font size in pixels.
func (a Avatar) FontSize() float64 { return a.resolved().fontSize }

// FontFamily returns the SVG font-family attribute, or "" for the browser default.
// "0" is treated as unset, as in PHP.
func (a Avatar) FontFamily() string { return a.resolved().fontFamily }

// Font returns the typeface used by raster output.
func (a Avatar) Font() Typeface { return a.resolved().font }

// Border returns the border as configured.
func (a Avatar) Border() BorderStyle { return a.resolved().border }

// BorderColor returns the border color with "foreground" and "background"
// resolved to the current colors.
func (a Avatar) BorderColor() string {
	st := a.resolved()
	return st.resolvedBorderColor()
}

// Responsive reports whether the SVG omits its width and height attributes.
func (a Avatar) Responsive() bool { return a.resolved().responsive }

// Backgrounds returns a copy of the background pool.
func (a Avatar) Backgrounds() []string { return cloneStrings(a.resolved().backgrounds) }

// Foregrounds returns a copy of the foreground pool.
func (a Avatar) Foregrounds() []string { return cloneStrings(a.resolved().foregrounds) }

// CacheKey identifies the rendered avatar: the same key means the same SVG and
// (for one renderer version) the same raster. It hashes every attribute PHP's
// Avatar::cacheKey covers, with the font size's exact bits, plus the font's
// content digest and the renderer version.
func (a Avatar) CacheKey() string {
	st := a.resolved()
	h := sha256.New()
	hashFields(h, "avatar:"+rasterVersion, st.name, st.initials, string(st.shape), strconv.Itoa(st.chars),
		st.font.digest, strconv.FormatUint(math.Float64bits(st.fontSize), 16), strconv.Itoa(st.width),
		strconv.Itoa(st.height), strconv.Itoa(st.border.Size), st.border.Color, strconv.Itoa(st.border.Radius),
		st.background, st.foreground, st.fontFamily, strconv.FormatBool(st.responsive))
	return hex.EncodeToString(h.Sum(nil))
}

func (st *state) resolvedBorderColor() string {
	switch st.border.Color {
	case "foreground":
		return st.foreground
	case "background":
		return st.background
	default:
		return st.border.Color
	}
}

func (a *Avatar) recomputeInitials() {
	st := &a.state
	st.initials = a.cfg.generator.Initials(st.name, InitialsOptions{
		Length:    st.chars,
		Uppercase: st.uppercase,
		ASCII:     st.ascii,
		RTL:       st.rtl,
	})
}

func (a *Avatar) checkInitials() error {
	if n := len(a.state.initials); n > MaxInitialsBytes {
		return fmt.Errorf("%w: initials have %d bytes, the limit is %d", ErrLimitExceeded, n, MaxInitialsBytes)
	}
	return nil
}

// initTheme mirrors PHP's initTheme: apply the selected theme, then pick the
// foreground, background and font from their pools. Pinned fields are left as
// they are.
func initTheme(st *state, cfg *config, pinned fieldSet) {
	if len(cfg.theme) > 0 {
		themes := resolveThemes(cfg.theme, cfg.themes)
		if len(themes) > 0 {
			full := cfg.base.overlay(themes[nameHash(st.name, cfg.random)%len(themes)])
			applySettings(st, &full, pinned)
		}
	}
	if !pinned.has(fForeground) {
		st.foreground = pick(st.foregrounds, st.foreground, st.name, cfg.random)
	}
	if !pinned.has(fBackground) {
		st.background = pick(st.backgrounds, st.background, st.name, cfg.random)
	}
	if !pinned.has(fFont) {
		if chosen := pickFont(st.fonts, st.name, cfg.random); !chosen.isZero() {
			st.font = chosen
		}
	}
}

// applySettings mirrors PHP's applyTheme for an already validated configuration.
func applySettings(st *state, s *settings, pinned fieldSet) {
	set := func(field fieldSet, assign func()) {
		if !pinned.has(field) {
			assign()
		}
	}
	set(fShape, func() { st.shape = s.shape })
	set(fChars, func() { st.chars = s.chars })
	set(fBackgrounds, func() { st.backgrounds = cloneStrings(s.backgrounds) })
	set(fForegrounds, func() { st.foregrounds = cloneStrings(s.foregrounds) })
	set(fFonts, func() { st.fonts = cloneFonts(s.fonts) })
	set(fFont, func() { st.font = DefaultFont() })
	set(fFontSize, func() { st.fontSize = s.fontSize })
	set(fWidth, func() { st.width = s.width })
	set(fHeight, func() { st.height = s.height })
	set(fResponsive, func() { st.responsive = s.responsive })
	set(fASCII, func() { st.ascii = s.ascii })
	set(fUppercase, func() { st.uppercase = s.uppercase })
	set(fRTL, func() { st.rtl = s.rtl })
	set(fBorderSize, func() { st.border.Size = s.border.Size })
	set(fBorderColor, func() { st.border.Color = s.border.Color })
	set(fBorderRadius, func() { st.border.Radius = s.border.Radius })
}

// nameHash is PHP's getRandomElement index source: the sum of the name's bytes.
// An empty name draws a fresh random uppercase letter first.
func nameHash(name string, random func() byte) int {
	if name == "" {
		name = string(random())
	}
	n := 0
	for i := 0; i < len(name); i++ {
		n += int(name[i])
	}
	return n
}

func pick(pool []string, fallback string, name string, random func() byte) string {
	n := nameHash(name, random)
	if len(pool) == 0 {
		return fallback
	}
	return pool[n%len(pool)]
}

func pickFont(pool []Typeface, name string, random func() byte) Typeface {
	n := nameHash(name, random)
	if len(pool) == 0 {
		return Typeface{}
	}
	return pool[n%len(pool)]
}

// resolveThemes expands a theme selection into an ordered list of partial
// configurations, as PHP's resolveTheme does: "*" is every registered theme, and
// an unknown name resolves to an empty configuration, which falls back to the
// base defaults.
func resolveThemes(names []string, themes []namedTheme) []settings {
	var out []settings
	seen := map[string]int{}
	for _, name := range names {
		var expanded []namedTheme
		if name == "*" {
			expanded = themes
		} else if t, ok := lookupTheme(themes, name); ok {
			expanded = []namedTheme{t}
		} else {
			expanded = []namedTheme{{name: name}}
		}
		for _, t := range expanded {
			if idx, ok := seen[t.name]; ok {
				out[idx] = t.s
				continue
			}
			seen[t.name] = len(out)
			out = append(out, t.s)
		}
	}
	return out
}

func lookupTheme(themes []namedTheme, name string) (namedTheme, bool) {
	for _, t := range themes {
		if t.name == name {
			return t, true
		}
	}
	return namedTheme{}, false
}

func upsertThemes(themes []namedTheme, additions []namedTheme) []namedTheme {
	out := cloneThemes(themes)
	for _, add := range additions {
		replaced := false
		for i := range out {
			if out[i].name == add.name {
				out[i] = add
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, add)
		}
	}
	return out
}

// finalizeThemes validates each theme against the base, as PHP's addTheme does.
func finalizeThemes(partials []namedTheme, base settings) []namedTheme {
	out := make([]namedTheme, len(partials))
	for i, t := range partials {
		out[i] = namedTheme{name: t.name, s: base.overlay(t.s)}
	}
	return out
}

func checkThemeNames(selected []string, themes []namedTheme) error {
	for i, name := range selected {
		if name == "" {
			return fmt.Errorf("%w: theme %d of the selection is empty", ErrUnknownTheme, i+1)
		}
		if name == "*" {
			continue
		}
		// The name is not repeated in the error: a theme can be chosen by a request.
		if _, ok := lookupTheme(themes, name); !ok {
			return fmt.Errorf("%w: theme %d of the selection is not registered", ErrUnknownTheme, i+1)
		}
	}
	return nil
}

func cloneState(src *state) *state {
	dst := *src
	dst.backgrounds = cloneStrings(src.backgrounds)
	dst.foregrounds = cloneStrings(src.foregrounds)
	dst.fonts = cloneFonts(src.fonts)
	return &dst
}

func cloneStrings(s []string) []string {
	if s == nil {
		return nil
	}
	return append([]string(nil), s...)
}

func cloneFonts(s []Typeface) []Typeface {
	if s == nil {
		return nil
	}
	return append([]Typeface(nil), s...)
}

func cloneThemes(s []namedTheme) []namedTheme {
	if s == nil {
		return nil
	}
	out := make([]namedTheme, len(s))
	for i, t := range s {
		out[i] = namedTheme{name: t.name, s: t.s.clone()}
	}
	return out
}

// isTypedNil reports whether g is an interface holding a nil pointer or another
// nilable kind.
func isTypedNil(g any) bool {
	if g == nil {
		return true
	}
	v := reflect.ValueOf(g)
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return v.IsNil()
	default:
		return false
	}
}
