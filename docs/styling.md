# Styling

Options change how an avatar looks: its size, shape, colors, border, font and the initials it shows.

Options are functions of the `avatar` package. Pass them to `avatar.New` for the base avatar, or to
`Avatar.With` for one avatar. Both return a copy and an error; an option that fails says which one.

```go
a, err := avatar.New(avatar.ConfigDefaults())
if err != nil {
	log.Fatal(err)
}
if a, err = a.Create("Jane Doe"); err != nil {
	log.Fatal(err)
}
if a, err = a.With(
	avatar.Dimension(64, 64),
	avatar.FontSize(24),
	avatar.WithShape(avatar.Square),
	avatar.Background("#2196F3"),
	avatar.Border(0, "foreground", 8),
); err != nil {
	log.Fatal(err)
}
fmt.Println(a.SVG())
```

```html
<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64"><rect x="0" y="0" width="64" height="64" stroke="#FFFFFF" stroke-width="0" rx="8" fill="#2196F3" /><text font-size="24" fill="#FFFFFF" x="50%" y="50%" dy=".1em" style="line-height:1" alignment-baseline="middle" text-anchor="middle" dominant-baseline="central">JD</text></svg>
```

An option that fixes an attribute, such as `avatar.Background`, keeps it fixed on that avatar and on
every avatar created from it later. Options given to `avatar.New` are the configuration: colors and
fonts are still picked from their pools for each name, as in PHP's configuration.

## Size

| Option | Effect |
| --- | --- |
| `avatar.Size(pixels)` | A square of that many pixels. |
| `avatar.Dimension(width, height)` | A rectangle. The default is 100 by 100. |
| `avatar.FontSize(pixels)` | The size of the initials. The default is 48. |
| `avatar.Responsive(true)` | The SVG has no `width` and `height`, so it fills its container. |

The font size does not follow the size. When you change the size, set the font size too; a ratio of
0.375 keeps PHP's proportions (64 pixels take 24, 512 take 192). The largest size is 2048 pixels a
side.

## Shape and border

| Option | Effect |
| --- | --- |
| `avatar.WithShape(avatar.Circle)` or `avatar.WithShape(avatar.Square)` | The shape of the background. Any other value is an error. |
| `avatar.Border(size, color, radius)` | The border's width in pixels, its color and the corner radius of a square. |
| `avatar.BorderSize(pixels)`, `avatar.BorderColor(color)`, `avatar.BorderRadius(pixels)` | Change one of the three. |

The border color is `"foreground"`, `"background"` or any CSS color. With the PHP configuration's
defaults the border is one pixel in the background color; a bare avatar has a white border.

## Colors

`avatar.Background(color)` and `avatar.Foreground(color)` fix the two colors. Without them, the avatar
picks one from each pool by a hash of the name: the same name always gets the same colors. The empty
name is the exception: it draws a random letter first, as in PHP, so its colors vary.

`avatar.Backgrounds(colors...)` and `avatar.Foregrounds(colors...)` replace the pools.

## Font

| Option | Effect |
| --- | --- |
| `avatar.FontFamily(name)` | The `font-family` of the SVG's text. Raster output ignores it. |
| `avatar.Font(typeface)` | One typeface for the initials, in raster output. |
| `avatar.Fonts(typefaces...)` | The pool a raster picks one from, by the name's hash. |

A typeface comes from a TrueType or OpenType file:

```go
opensans, err := avatar.ParseFont(data)      // the file's bytes
rockwell, err := avatar.LoadFont(path)       // a file on disk; an unreadable one is an error
custom, err := avatar.LoadFontFS(fsys, name) // a file in an fs.FS, such as an embed.FS
```

The package bundles Open Sans Bold, under the Apache License 2.0. `avatar.DefaultFont()` returns it, and
it is the only font in the pool unless you add others. PHP's default pool also holds Rockwell, which is
proprietary and is not redistributed here.

## Initials

| Option | Effect |
| --- | --- |
| `avatar.Chars(n)` | How many characters to take. The default is 2. |
| `avatar.Uppercase(true)` | Uppercase the ASCII letters. |
| `avatar.ASCII(true)` | Transliterate the name first, as Laravel's `Str::ascii` does. |
| `avatar.RTL(true)` | Reverse the characters, for right-to-left scripts. |

The default generator takes the initials of an email address from the words of its local part:
`jane.doe` there gives `jd`. One word gives its first characters (`Andi` gives `An`), several words give
each word's first character (`John Doe` gives `JD`). The initials keep the name's letter case unless
`avatar.Uppercase(true)` is set.

`a.Initials()` has the initials as soon as the avatar is created. PHP's `getInitial()` is empty until
something renders.

To derive initials your own way, implement `avatar.InitialsGenerator` or wrap a function with
`avatar.InitialsFunc`, and pass it with `avatar.Generator`:

```go
initials := avatar.InitialsFunc(func(name string, opts avatar.InitialsOptions) string {
	for _, r := range name {
		return strings.ToUpper(string(r)) // one uppercase character
	}
	return ""
})
base, err := avatar.New(avatar.ConfigDefaults(), avatar.Generator(initials))
```

A generator must be safe for concurrent use.

## Themes

A theme is a named set of options. The PHP configuration ships four, and `avatar.ConfigDefaults()`
registers them: `colorful` (selected by default), `grayscale-light`, `grayscale-dark` and `pastel`.

| Option | Effect |
| --- | --- |
| `avatar.Theme(names...)` | The themes one is picked from by a hash of the name, as in PHP. |
| `avatar.AddTheme(name, opts...)` | Register a theme. |
| `a.ApplyTheme(opts...)` | Apply options to one avatar, as PHP's `applyTheme` does. |

```go
base, err := avatar.New(avatar.ConfigDefaults(), avatar.Theme("grayscale-dark"))
```

A name that was never registered is an error when the options are applied, also as one name of a list
where PHP falls back; PHP ignores it. `"*"` selects every registered theme in the options for
`avatar.New`, as in PHP's configuration, and inside a list on an avatar, which is expanded the same
way. A lone `"*"` on an avatar (`a.With(avatar.Theme("*"))`) is an error, because PHP's `setTheme`
ignores it there.

`avatar.BuiltinThemes()` registers the four without selecting one. `avatar.HDThemes()` registers the
three HD themes of the PHP package's HD configuration: `ultra-hd`, `retina` and `material-hd`. Each
sets a size and a font size as well as colors; apply one with `avatar.Theme`.

Attributes fixed with `Avatar.With` stay fixed when a theme is selected later. PHP replaces them
with the theme's values. See the [README's differences from PHP](../README.md#differences-from-php).

## In a template

The template helpers take the same options through small wrappers:

| Helper | Option |
| --- | --- |
| `(avatarSize 64)`, `(avatarDimension 64 64)` | `Size`, `Dimension` |
| `(avatarShape "square")` | `WithShape` |
| `(avatarTheme "pastel")` | `Theme` |
| `(avatarChars 3)` | `Chars` |
| `(avatarBackground "#2196F3")`, `(avatarForeground "#fff")` | `Background`, `Foreground` |
| `(avatarFontSize 24)`, `(avatarFontFamily "serif")` | `FontSize`, `FontFamily` |
| `(avatarBorder 2 "foreground")`, `(avatarBorderRadius 8)` | `Border`, `BorderRadius` |
| `(avatarResponsive true)`, `(avatarUppercase true)`, `(avatarASCII true)`, `(avatarRTL true)` | `Responsive`, `Uppercase`, `ASCII`, `RTL` |

Only pass constants to the color and font-family helpers from a template. A value that comes from a
request can make the SVG fail its [safety check](output.md#safe-svg).
