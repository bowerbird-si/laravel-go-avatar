# Output and SVG safety

Render an avatar as SVG, PNG, JPEG or WebP, as bytes, a data URI or a file, and tell when its SVG is safe to embed.

## Formats

| Call | Result |
| --- | --- |
| `a.SVG()` | The SVG markup, the same bytes as PHP's `Avatar::toSvg()`. |
| `a.PNG()`, `a.JPEG(quality)`, `a.WebP()` | The encoded image. JPEG takes a quality from 1 to 100. |
| `a.Encode(format, opts...)` | Any format, with [encode options](#encode-options). The SVG format returns the [checked](#safe-svg) markup. |
| `a.EncodeTo(w, format, opts...)` | The same, written to an `io.Writer`. |
| `a.Save(path, opts...)` | A file. The format comes from the extension. |
| `a.Base64()`, `a.DataURI(format, opts...)` | A `data:` URI. `Base64` is always PNG. |
| `a.Image()` | The raster as an `*image.NRGBA`, transparency included. |

`avatar.PNGFormat`, `avatar.JPEGFormat`, `avatar.WebPFormat` and `avatar.SVGFormat` name the formats.
`avatar.ParseFormat` reads one from `png`, `jpg`, `jpeg`, `webp` or `svg`, in any letter case.

JPEG has no transparency, so transparent pixels are composited onto white, as PHP does. WebP files
are always lossless here; PHP writes lossy ones by default. The raster renderer is the package's own,
so edges are anti-aliased where GD's are hard, and JPEG and WebP bytes differ from PHP's.

## Files

`a.Save` and the exports (`ExportResponsive`, `ExportFormats`, `BulkExport`) write on the local file
system. Each file goes to a temporary name in its directory first, is flushed to the disk and is
renamed into place, so a failed write leaves an existing file as it was. An invalid encode option fails
before the directory is touched; an avatar that fails to encode leaves the files before it written.
`Save` takes the path the application chooses: pass a constant or a path built with
`avatar.SanitizeFilename`, never a request's value.

The methods of `laravelavatar.Store` write through the application's storage disk instead; see
[Storage and HTTP responses](storage-and-responses.md).

### Encode options

| Option | Effect |
| --- | --- |
| `avatar.Quality(quality)` | The JPEG quality, 1 to 100. The default is 90, PHP's `Avatar::save` default. |
| `avatar.PNGCompression(level)` | How hard the PNG encoder compresses: `png.NoCompression`, `png.BestSpeed` or `png.BestCompression`. The default, `png.DefaultCompression`, is zlib's own choice. |
| `avatar.WithWatermark(watermark)` | Draw a watermark over the raster. Raster formats only. |

Build a watermark with `avatar.NewWatermark`:

```go
w, err := avatar.NewWatermark("2026", avatar.WatermarkPosition(avatar.BottomRight))
png, err := a.Encode(avatar.PNGFormat, avatar.WithWatermark(w))
```

By default it sits bottom-right, at 8% of the width in size and 5% of the width from the edge, in
white at 30% opacity. `WatermarkPosition` takes `TopLeft`, `TopRight`, `BottomLeft`, `BottomRight` or
`Center`. Use `WatermarkOpacity`, `WatermarkFontSize`, `WatermarkColor` and `WatermarkMargin` to set the
rest. Opacity replaces the color's alpha, as Intervention's `withTransparency()` does in PHP.
Both `#FFFFFF` and `#ffffff80` use alpha 77/255 at opacity 0.3 and 128/255 at 0.5.
Go requires `(0, 1]`. PHP also accepts zero. To keep the v0.1.0 default appearance with an opaque
color, pass `avatar.WatermarkOpacity(0.7)`. Watermarked stored files get new keys on upgrade.
The text is aligned to its corner, so it stays inside the image when it fits. An image too small for
the watermark, or text that does not fit between the margins, is an error that wraps
`avatar.ErrLimitExceeded`.

## Safe SVG

An SVG that embeds in a page can make every viewer's browser request an address, through a paint
such as `url(https://…)`. `a.SVG()` is PHP's exact string and always escapes the name, so a name can
never add markup or an attribute. The colors and the font family come from the application, so two
calls check them:

```go
svg, err := a.SafeSVG() // the markup, or an error that wraps avatar.ErrUnsafeSVG
err = a.ValidateSafeSVG() // the check alone
```

The check passes when:

- the background, foreground and border colors are in this CSS subset: a hex color; `rgb()`,
  `rgba()`, `hsl()` or `hsla()` with decimal numbers and an optional `%`; a named color such as `red`
  or `rebeccapurple`; or `transparent`, `currentcolor` or `none`. Nothing with `url(…)`,
  `expression(…)`, quotes, semicolons, braces or angle brackets is a color;
- the font family is a list of plain names: letters, digits, spaces, hyphens and underscores, each
  optionally in single quotes. A name can still select a web font the page itself declares;
- no value holds a control character that XML forbids, nor U+FFFE or U+FFFF.

A failed check returns an error that wraps `avatar.ErrUnsafeSVG` and names the value.

`a.Encode` with the SVG format, `laravelavatar`'s SVG responses and stored SVG files, and the
`avatarSVG` template helper all return the checked SVG. Use `a.SVG()` only for output that is not
embedded in a page, or when every value comes from constants.

## Gravatar

`a.Gravatar` builds the URL of the avatar's Gravatar image, for a fallback when a user has no picture:

```go
a.Gravatar(map[string]string{"d": "identicon", "r": "pg"})
// https://www.gravatar.com/avatar/86e0b9e5…?d=identicon&r=pg&s=100
```

The hash is the SHA-256 of the name, lowercased and trimmed, as PHP's `Avatar::toGravatar` builds it.
Keys sort using PHP's string-key rules. Numeric strings such as `9` and `10` compare numerically.
Non-numeric keys, including `s`, compare bytewise. Go keeps decimal keys as strings where PHP may
coerce them to integer array keys. For equal numeric comparisons or a contradictory set of keys, Go
uses a stable insertion sort starting in byte order. That can differ from PHP, which has an
insertion order and uses its own sort algorithm.

Go percent-encodes keys and values. PHP concatenates them raw, so there a value with `&` or `=` can
add or replace a parameter. `a.Gravatar` adds `s`, the avatar's width, unless the map already sets
`s`. `a.GravatarWithoutSize` never adds a default. In either call, an explicit `s` is subject to the
same limits as any other entry. A map over 128 keys contributes no parameters, and the query retains
at most 32 entries within 4096 encoded bytes.
