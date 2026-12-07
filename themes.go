package avatar

// BuiltinThemes registers the four themes of PHP's config/config.php:
// grayscale-light, grayscale-dark, colorful and pastel.
func BuiltinThemes() Option {
	return Options(
		AddTheme("grayscale-light",
			Backgrounds("#edf2f7", "#e2e8f0", "#cbd5e0"),
			Foregrounds("#a0aec0"),
		),
		AddTheme("grayscale-dark",
			Backgrounds("#2d3748", "#4a5568", "#718096"),
			Foregrounds("#e2e8f0"),
		),
		AddTheme("colorful",
			Backgrounds("#f44336", "#E91E63", "#9C27B0", "#673AB7", "#3F51B5", "#2196F3", "#03A9F4",
				"#00BCD4", "#009688", "#4CAF50", "#8BC34A", "#CDDC39", "#FFC107", "#FF9800", "#FF5722"),
			Foregrounds("#FFFFFF"),
		),
		AddTheme("pastel",
			Backgrounds("#ef9a9a", "#F48FB1", "#CE93D8", "#B39DDB", "#9FA8DA", "#90CAF9", "#81D4FA",
				"#80DEEA", "#80CBC4", "#A5D6A7", "#E6EE9C", "#FFAB91", "#FFCCBC", "#D7CCC8"),
			Foregrounds("#FFF"),
		),
	)
}

// HDThemes registers the three themes of PHP's config/config-hd.php: ultra-hd,
// retina and material-hd. PHP declares them without using them; here they are
// ordinary themes to select with [Theme].
func HDThemes() Option {
	return Options(
		AddTheme("ultra-hd",
			Dimension(1024, 1024),
			FontSize(384),
			Backgrounds("#667eea", "#764ba2", "#f093fb", "#f5576c", "#4facfe", "#00f2fe", "#43e97b",
				"#38f9d7", "#ffecd2", "#fcb69f", "#a8edea", "#fed6e3"),
			Foregrounds("#FFFFFF"),
			Border(4, "foreground", 8),
		),
		AddTheme("retina",
			Dimension(512, 512),
			FontSize(192),
			Backgrounds("#667eea", "#764ba2", "#f093fb", "#f5576c", "#4facfe", "#00f2fe", "#43e97b",
				"#38f9d7"),
			Foregrounds("#FFFFFF"),
		),
		AddTheme("material-hd",
			Dimension(384, 384),
			FontSize(144),
			WithShape(Circle),
			Backgrounds("#1976D2", "#388E3C", "#F57C00", "#7B1FA2", "#5D4037", "#455A64", "#E64A19",
				"#00796B"),
			Foregrounds("#FFFFFF"),
			Border(2, "background", 0),
		),
	)
}

// ResponsiveSize is a named size: the dimensions and font size an avatar takes
// when exported for it, PHP's `responsive_sizes` entries.
type ResponsiveSize struct {
	Name     string
	Width    int
	Height   int
	FontSize float64
}

// DefaultResponsiveSizes returns a copy of PHP's config/config-hd.php sizes:
// thumbnail, small, medium, large, xl and xxl.
func DefaultResponsiveSizes() []ResponsiveSize {
	return []ResponsiveSize{
		{Name: "thumbnail", Width: 64, Height: 64, FontSize: 24},
		{Name: "small", Width: 128, Height: 128, FontSize: 48},
		{Name: "medium", Width: 256, Height: 256, FontSize: 96},
		{Name: "large", Width: 512, Height: 512, FontSize: 192},
		{Name: "xl", Width: 768, Height: 768, FontSize: 288},
		{Name: "xxl", Width: 1024, Height: 1024, FontSize: 384},
	}
}

// ValidSizeName reports whether name can name a responsive size: 1 to 64
// letters, digits, "-" or "_". Such a name also becomes part of a file name,
// so settings and calls that take a size name check it.
func ValidSizeName(name string) bool { return validSizeName(name) }

func validSizeName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
