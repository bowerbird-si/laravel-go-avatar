# Output and SVG safety

Render an avatar as SVG, PNG, JPEG or WebP, as bytes, a data URI or a file, and tell when its SVG is safe to embed.

## Formats

| Call | Result |
| --- | --- |
| `a.SVG()` | The SVG markup, the same bytes as PHP's `Avatar::toSvg()`. |
| `a.PNG()`, `a.JPEG(quality)`, `a.WebP()` | The encoded image. JPEG takes a quality from 1 to 100. |
| `a.Encode(format, opts...)` | Any format, with [encode options](#encode-options). |
| `a.EncodeTo(w, format, opts...)` | The same, written to an `io.Writer`. |
| `a.Save(path, opts...)` | A file. The format comes from the extension. |
| `a.Base64()`, `a.DataURI(format, opts...)` | A `data:` URI. `Base64` is always PNG. |
| `a.Image()` | The raster as an `*image.NRGBA`, transparency included. |

`avatar.PNGFormat`, `avatar.JPEGFormat`, `avatar.WebPFormat` and `avatar.SVGFormat` name the formats.
`avatar.ParseFormat` reads one from `png`, `jpg`, `jpeg`, `webp` or `svg`, in any letter case.

JPEG has no transparency, so transparent pixels are composited onto white, as PHP does. WebP files
are always lossless here; PHP writes lossy ones by default. The raster renderer is the package's own,
so edges are anti-aliased where GD's are hard, and JPEG and WebP bytes differ from PHP's.

A file is written to a temporary name first and renamed into place, so a failed write leaves an
existing file as it was.

### Encode options

| Option | Effect |
| --- | --- |
| `avatar.Quality(quality)` | The JPEG quality, 1 to 100. The default is 90, PHP's `Avatar::save` default. |
| `avatar.PNGCompression(level)` | The zlib compression level of PNG output. |
| `avatar.WithWatermark(watermark)` | Draw a watermark over the raster. Raster formats only. |

Build a watermark with `avatar.NewWatermark`:

```go
w, err := avatar.NewWatermark("2026", avatar.WatermarkPosition(avatar.BottomRight))
png, err := a.Encode(avatar.PNGFormat, avatar.WithWatermark(w))
```

By default it sits bottom-right, at 8% of the width in size and 5% of the width from the edge, in
white at 70% opacity. `WatermarkPosition` takes `TopLeft`, `TopRight`, `BottomLeft`, `BottomRight` or
`Center`; `WatermarkOpacity`, `WatermarkFontSize`, `WatermarkColor` and `WatermarkMargin` set the rest.
The text is aligned to its corner, so it stays inside the image.

## Safe SVG

An SVG that embeds in a page can make every viewer's browser request an address, through a paint
such as `url(https://…)`. `a.SVG()` is PHP's exact string and always escapes the name, so a name can
never add markup or an attribute. The colors and the font family come from the application, so two
calls check them:

```go
svg, err := a.SafeSVG() // the markup, or an error when the check fails
err = a.ValidateSafeSVG() // the check alone
```

The check passes when:

- the background, foreground and border colors are colors the package can parse, or `transparent`,
  `currentcolor` or `none`: no `url(…)`, no `expression(…)`, no quotes and no braces;
- the font family is a list of plain names: letters, digits, spaces, hyphens and underscores, each
  optionally in single quotes;
- no value holds a control character that XML forbids.

A failed check returns an error that wraps `avatar.ErrUnsafeSVG` and names the value.

`a.Encode` with the SVG format, the HTTP responses of `laravelavatar` and the `avatarSVG` template
helper all return the checked SVG. Use `a.SVG()` only for output that is not embedded in a page, or
when the values come from constants.

## Gravatar

`a.Gravatar` builds the URL of the avatar's Gravatar image, for a fallback when a user has no picture:

```go
a.Gravatar(map[string]string{"d": "identicon", "r": "pg"})
// https://www.gravatar.com/avatar/86e0b9e5…?d=identicon&r=pg&s=100
```

The hash is the SHA-256 of the name, lowercased and trimmed, as PHP's `Avatar::toGravatar` builds it.
`s` is the avatar's width. Parameters are sorted by key and percent-encoded; PHP concatenates them
raw, so there a value with `&` or `=` can add or replace a parameter. `a.GravatarWithoutSize` leaves
`s` out.
