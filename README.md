# laravel-go-avatar

<!-- kit:badges -->
[![CI](https://img.shields.io/github/actions/workflow/status/bowerbird-si/laravel-go-avatar/ci.yml?branch=main&style=flat&logo=githubactions&logoColor=white&label=CI)](https://github.com/bowerbird-si/laravel-go-avatar/actions/workflows/ci.yml) [![status: alpha](https://img.shields.io/badge/status-alpha-orange?style=flat)](#status-and-licence) [![Go reference](https://img.shields.io/badge/pkg.go.dev-reference-blue?style=flat&logo=go)](https://pkg.go.dev/github.com/bowerbird-si/laravel-go-avatar) [![docs](https://img.shields.io/badge/docs-guide-blue?style=flat&logo=readthedocs)](https://oss.bowerbird.si/go-avatar/) [![PHP parity: full](https://img.shields.io/badge/parity-full%20%C2%B7%20154%20fixtures-brightgreen?style=flat&logo=php)](#php-parity) [![Go 1.27](https://img.shields.io/badge/Go-1.27-blue?style=flat&logo=go)](#compatibility) [![Licence: MIT](https://img.shields.io/badge/licence-MIT-blue?style=flat)](LICENSE) [![Discord](https://img.shields.io/badge/community-Discord-5865F2?style=flat&logo=discord)](https://bowerbird.si/community)
<!-- /kit:badges -->

Go port of [`laravolt/avatar`](https://github.com/laravolt/avatar): initials-based avatars as SVG, PNG, JPEG and WebP with Gravatar fallback.

It aims to produce the same output as the PHP package on Laravel for Go, and is tested against fixtures
that PHP itself generates.

**Status:** in development, not released yet.

## Quick start

```sh
go get github.com/bowerbird-si/laravel-go-avatar@v0.5.0
```

```go
package main

import (
	"fmt"
	"log"

	"github.com/bowerbird-si/laravel-go-avatar"
)

func main() {
	base, err := avatar.New(avatar.ConfigDefaults())
	if err != nil {
		log.Fatal(err)
	}
	a, err := base.Create("Jane Doe")
	if err != nil {
		log.Fatal(err)
	}

	// The same SVG as PHP's Avatar::toSvg().
	fmt.Println(a.SVG())

	// A PNG as a data URI, for an <img src>.
	png, err := a.Base64()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(png[:22] + "...")
}
```

It writes:

```html
<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" viewBox="0 0 100 100"><circle cx="50" cy="50" r="49.5" stroke="#3F51B5" stroke-width="1" fill="#3F51B5" /><text font-size="48" fill="#FFFFFF" x="50%" y="50%" dy=".1em" style="line-height:1" alignment-baseline="middle" text-anchor="middle" dominant-baseline="central">JD</text></svg>
data:image/png;base64,...
```

The same calls are in [`example_test.go`](example_test.go), and CI runs them.

In a Laravel for Go application, add the package and ask it for the base avatar:

```go
Packages: []laravel.Package{
	laravelavatar.New(),
},
```

```go
a, err := laravelavatar.From(ctx).Create("Jane Doe")
if err != nil {
	return web.Fail(err)
}
src, err := laravelavatar.Base64(ctx, a) // a PNG data URI, cached for a day
```

In a template:

```html
{{ avatarSVG "Jane Doe" (avatarSize 64) (avatarShape "square") }}
<img src="{{ avatarBase64 "Jane Doe" (avatarDimension 64 64) }}" alt="Jane Doe">
<a href="{{ avatarGravatar "Jane Doe" }}">Profile picture</a>
```

## PHP parity

<!-- kit:parity -->
Follows [laravolt/avatar](https://github.com/laravolt/avatar) 8.0.2 (commit `321bd1858722`).

| Parity level | Abilities | Covered | Diverged | Planned | PHP fixtures | Last verified |
| --- | --- | --- | --- | --- | --- | --- |
| full | 72 | 34 | 38 | 0 | 154 | 2026-12-09 |

Every ability is listed in [`parity.toml`](https://github.com/bowerbird-si/laravel-go-avatar/blob/main/parity.toml), with the tests that cover it or the reason it differs.
<!-- /kit:parity -->

The last verified date follows the Rust fixture owner's regeneration of the shared PHP fixtures.

## Differences from PHP

Every ability that differs, with its reason. The parity table counts the covered and the diverged rows.

**Images**

- Rasters come from the package's own Go renderer, not GD or Imagick, so there is no `driver` setting.
  The format, the size, the colors and the position of the initials match the fixtures; edges are
  anti-aliased where GD's are hard, and the initials' box lies within 15% of PHP's.
- The initials `0` are drawn. PHP skips them, because `empty("0")` is true in PHP.
- A square's border radius rounds the corners of raster output. PHP's raster ignores it.
- Only Open Sans Bold is bundled. The PHP package also ships Rockwell, a proprietary font, and picks it
  for about half of all names; those names render in Open Sans Bold here.
- JPEG and WebP files are not byte-identical to PHP's: the encoders differ, and WebP is always lossless
  here where PHP writes lossy files by default. PHP's PNG interlacing, WebP quality and progressive
  JPEG options have no counterpart; `PNGCompression` offers Go's four levels.
- A glyph's ink is bounded: at most twice the font size plus 64 pixels from its origin, and at most
  four times the image in area. Over the budget the raster is an error; GD draws what the font declares.
- Shapes are a closed set: an unknown shape is an error when it is set, and so is `Circle` in another
  letter case, which PHP's raster accepts. PHP's SVG draws no shape for either and still returns the
  markup.
- Gravatar query parameters are percent-encoded. PHP concatenates them raw, so a value with `&` or `=`
  can add or replace a parameter. A map with more than 128 keys adds no parameter; otherwise at most
  32 parameters within 4096 bytes are kept, including `s`. PHP keeps all.
  Go sorts keys using PHP's numeric-string comparisons without coercing canonical decimal keys to
  integer array keys. For equal numeric keys and contradictory comparisons, Go uses stable insertion
  sort starting in byte order. PHP has an insertion order and uses its own sort for contradictory
  keys, so those queries can differ.
- Dimensions are whole pixels within the render limits, and font sizes must be positive, finite and
  at most 2048 pixels. PHP accepts fractional or non-positive dimensions and emits SVG with font
  sizes outside that range. Zero height means the width in both.
- Raw `SVG()` preserves XML-forbidden characters as PHP does. `SafeSVG()` and the Laravel adapter
  refuse to embed or serve them.
- There is no string conversion for PHP's `(string)` cast. Call `Base64` or `DataURI(PNGFormat)`.

**Themes, getters and fonts**

- A theme that was never registered is an error, also as one name of a list where PHP falls back.
  A list with `"*"` in it is expanded, as in PHP's configuration; a lone `"*"` on an avatar is an
  error, because PHP's `setTheme` ignores it there.
- Attributes fixed with `With` stay fixed when a theme is applied or selected later, and on `Create`.
  PHP's `applyTheme`, `setTheme` and `create` replace every attribute a theme defines, including the
  ones set before.
- `Initials()` returns the initials of the current name as soon as the avatar is created. PHP's
  `getInitial()` holds what the last render built: empty before one, and stale after another
  `create()`.
- A font file that cannot be read is an error when it is loaded. PHP ignores the path and keeps the
  previous font, which can still render.
- No error repeats a refused value, such as a name, a color, a watermark text or a size, nor a path
  with a name in it, because those can come from a request. They give the position, the format and
  the rule instead; an error from a file or a disk is a fixed sentence that keeps its cause
  reachable with `errors.Is` and `errors.As`.
- There are no by-name attribute getters (`getAttribute('shape')`). Use the typed getters: `Shape`,
  `Background`, `Width` and the rest.

**Methods that fail on Intervention Image 4**

The HD methods of the PHP package call `Image::toPng()`, which Intervention Image 4 removed: `export`,
`exportMultiple`, `exportResponsive`, `toResponse`, `getCachedUrl` (when the file is missing),
`toPlaceholder`, `batchExport` and `apiResponse` throw an `Error` there. The image exports
`exportImage`, `exportResponsiveSizes`, `bulkExport` and `exportWithWatermark` write their first file
and then throw a `TypeError`, because `save()` returns void. All of them work here.

**Storage, exports and responses**

- Stored files are named `<name>_<file id>.<ext>` without PHP's date, so one avatar maps to one file on
  every day. The file id derives from everything the avatar renders and from the encode options,
  hashed with SHA-256 into sixteen characters; PHP hashes fewer inputs with md5 and keeps eight.
- The responsive and batch exports have no timestamp in their names, so exporting again replaces the
  same files. PHP's `exportResponsive`, `batchExport` and `createAndExport` add a timestamp.
  `getCachedUrl` has none in PHP either. It leaves the avatar resized when the requested size is
  known. Go's `CachedKey` and `CachedURL` resize a copy.
- Cleanup and `Stats` see only files with a name the package gives its own files; any other file in
  the directory is never counted or removed. PHP's `performCleanup` and `cleanup` take every file.
  Maintenance scans are unbounded by default. Set an optional budget, such as 4096 listed entries,
  to bound each scan. Over the budget, cleanup makes no deletions and stats return no totals. See [cleanup and statistics](docs/storage-and-responses.md#cleanup-and-statistics).
- A max age of zero removes nothing, where PHP's `setMaxFileAge(0)` and `cleanup(0)` use now as the
  cutoff and remove every file older than that moment. Of duplicate files with one modification
  time, the first in path order stays, where PHP keeps the later one.
- The store keeps no list of exported files: `getExportedFiles` and `clearExportedFiles` have no
  counterpart, and every method returns the files it wrote.
- `getStorageMetrics` has no counterpart. `Store.Stats` measures the storage directory, the one the cap
  holds, on every call. PHP's `getStorageStats` measures the export directory and reports an average
  file size.
- `getCachedOrGenerate` caches a URL in PHP and the exact object key here. PHP returns the cached
  URL after checking that a file exists at the path derived from it; here a cached location is
  accepted only when it is the path the request itself would store.
- A cached base64 entry is served only when it is a complete PNG that decodes; PHP serves any
  nonempty cached string. With a cache lifetime of zero or less the cache is off here, where PHP
  still writes each value.
- A stored SVG is read back before `CachedKey` or `CachedOrStore` answers, and must hold the avatar's
  own safe markup; the hit gets the checks a write gets. Raster files are not read back.
- Every writer creates what it can before the first file, and returns the files it wrote with an
  error that stops it midway. A file the storage cap removes at once is an error that wraps
  `ErrLimitExceeded`. PHP runs its cap check after a write too, and returns the path whatever the
  check removed.
- `createAndExport` and `batchCreateAndExport` store a repeated name once and accept an empty batch.
  PHP counts every entry and divides by zero on an empty batch. PHP's `createAndExport` stores each
  responsive size under a file name with a suffixed name, in the storage directory; here the same
  avatar is resized into the export directory. `exportAllFormats` returns one `Stored` per format;
  PHP returns a URL and a cached URL.
- Responses default to `Cache-Control: private, no-store`, where PHP's HD response would send
  `public, max-age=31536000`; public caching is an option. The ETag is the SHA-256 of the body, where
  PHP's is its md5. `Response` also serves SVG. `If-None-Match` is read as a list of entity tags that
  must be well formed as a whole: `*` matches only as the whole field, more than 16 lines or 4096 bytes
  never match, and a present field always takes precedence over `If-Modified-Since`, which counts
  only as a single field line.
- The watermark stays on the image, which is what the PHP method intends: PHP draws it and then
  rebuilds the avatar, which discards it. The text is aligned to its corner, and an image too small
  for it is an error. As in PHP, `opacity` replaces the color's alpha and defaults to 0.3.
  Go rejects zero opacity, which PHP accepts.
- PHP's `exportSpriteSheet` leaks the last variation's style into the avatar it was called on. The Go
  avatars keep theirs, and the sheet is stored as `<name>_sprite.<ext>` in the export directory.
  PHP's `createSpriteSheet` returns a URL. Go's `CreateSpriteSheet` returns a `Stored` result with
  the path and the URL when the disk has one.

**Framework and settings**

- The package registers one service, which provides the avatar; its initials generator is the
  avatar's. PHP's provider also binds `avatar.generator` separately, publishes two configuration
  files and is discovered by Composer. There is nothing to publish or discover here: the settings are
  the `AVATAR_*` variables and the options of `laravelavatar.New`.
- Every SVG output of `laravelavatar`, and every SVG file the store writes, is checked with the
  rules of `avatar.SafeSVG`: an avatar whose SVG is not safe to embed is refused with
  `ErrUnsafeSVG`. Raster output is not held to that check, and PHP embeds whatever its attributes
  hold.
- The HD size, font size, JPEG quality and responsive sizes are options of the package when the
  application boots. PHP's setters change an existing avatar instead, and its HD constructor forces
  the Imagick driver.
- HD is off by default here and files go to the application's disk. PHP's HD configuration turns HD
  on and stores on `local`. It declares `hd_themes` but never activates them; here they are
  selectable with `avatar.HDThemes()` and `avatar.Theme`.
- `config-hd.php` declares keys that no PHP code reads: `hd.antialiasing`, `hd.dpi`, `export.format`,
  `export.filename_pattern`, `export.multiple_formats`, `export.progressive_jpeg`,
  `export.webp_lossless`, `performance.*`, `features.*`, `api.*`, `storage.auto_cleanup`,
  `storage.cdn_url` and `storage.metrics`. They have no setting here either. The PNG and WebP quality
  keys are read by PHP but have no setting here, because PNG is lossless and WebP is always lossless.
- Lumen is a PHP-only framework; there is no Lumen package.

## Installation and configuration

See the [guide](docs/index.md). It covers [styling](docs/styling.md), [output and SVG safety](docs/output.md),
[storage and HTTP responses](docs/storage-and-responses.md) and [the settings](docs/configuration.md).

## Compatibility

<!-- kit:compatibility -->
| Module | Framework | Lowest supported | Latest tested | Go |
| --- | --- | --- | --- | --- |
| `github.com/bowerbird-si/laravel-go-avatar` | `go.laravel.com` v0.7.0 | v0.7.0 | v0.7.0 | 1.27 |
<!-- /kit:compatibility -->

<!-- kit:counts -->
122 tests · 154 PHP fixtures · 13 fuzz targets (counted by `kit readme`)
<!-- /kit:counts -->

<!-- kit:related -->
## Related packages

- [`laravel-rust-avatar`](https://github.com/bowerbird-si/laravel-rust-avatar): the Rust version of this package.
<!-- /kit:related -->

## Contributing

Issues and pull requests are welcome, of any size: bug reports, failing test cases, docs fixes, new
features. Contributions written with AI coding agents are welcome too; please say what you checked. Run
`scripts/kit ci` before opening a pull request, and see [CONTRIBUTING.md](CONTRIBUTING.md). If you aren't
sure, open an issue first.

## Credits

Based on [laravolt/avatar](https://github.com/laravolt/avatar). Its licence notice is in [NOTICE](NOTICE).

## Status and licence

Maintenance status: active. MIT licensed, see [LICENSE](LICENSE).

Community package, not affiliated with Laravel.
