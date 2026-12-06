# laravel-go-avatar

<!-- kit:badges -->
[![CI](https://img.shields.io/github/actions/workflow/status/bowerbird-si/laravel-go-avatar/ci.yml?branch=main&style=flat&logo=githubactions&logoColor=white&label=CI)](https://github.com/bowerbird-si/laravel-go-avatar/actions/workflows/ci.yml) [![status: pre-release](https://img.shields.io/badge/status-pre--release-orange?style=flat)](#status-and-licence) [![docs](https://img.shields.io/badge/docs-guide-blue?style=flat&logo=readthedocs)](docs/index.md) [![PHP parity: full](https://img.shields.io/badge/parity-full%20%C2%B7%20146%20fixtures-brightgreen?style=flat&logo=php)](#php-parity) [![Go 1.27](https://img.shields.io/badge/Go-1.27-blue?style=flat&logo=go)](#compatibility) [![Licence: MIT](https://img.shields.io/badge/licence-MIT-blue?style=flat)](LICENSE)
<!-- /kit:badges -->

Go port of [`laravolt/avatar`](https://github.com/laravolt/avatar): initials-based avatars as SVG, PNG, JPEG and WebP with Gravatar fallback.

It aims to produce the same output as the PHP package on Laravel for Go, and is tested against fixtures
that PHP itself generates.

**Status:** in development, not released yet.

## Quick start

```sh
go get github.com/bowerbird-si/laravel-go-avatar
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
<a href="{{ avatarGravatar "jane@example.com" }}">Profile picture</a>
```

## PHP parity

<!-- kit:parity -->
Follows [laravolt/avatar](https://github.com/laravolt/avatar) 8.0.2 (commit `321bd1858722`).

| Parity level | Abilities | Covered | Diverged | Planned | PHP fixtures | Last verified |
| --- | --- | --- | --- | --- | --- | --- |
| full | 66 | 49 | 17 | 0 | 146 | 2026-12-06 |

Every ability is listed in [`parity.toml`](parity.toml), with the tests that cover it or the reason it differs.
<!-- /kit:parity -->

## Differences from PHP

Every row that differs, with its reason.

**Images**

- Rasters come from the package's own Go renderer, not GD or Imagick, so there is no `driver` setting.
  Edges are anti-aliased where GD's are hard, and glyphs land within a few pixels of PHP's.
- Only Open Sans Bold is bundled. The PHP package also ships Rockwell, a proprietary font, and picks it
  for about half of all names; those names render in Open Sans Bold here.
- JPEG and WebP files are not byte-identical to PHP's: the encoders differ, and WebP is always lossless
  here where PHP writes lossy files by default.
- The initials `0` are drawn. PHP skips them, because `empty("0")` is true in PHP.
- A square's border radius rounds the corners of raster output. PHP's raster ignores it.
- Shapes are a closed set: an unknown shape is an error when it is set, and `Circle` is the circle. PHP's
  SVG draws no shape for either and still returns the markup.
- Gravatar query parameters are percent-encoded. PHP concatenates them raw, so a value with `&` or `=`
  can add or replace a parameter.
- A Go value has no string form for PHP's `(string)` cast. Call `Base64` or `DataURI(PNGFormat)`.

**Methods that fail on Intervention Image 4**

The PHP package depends on `Image::toPng()`, which Intervention Image 4 removed. These methods work
here; in PHP they throw an `Error`: `export`, `exportMultiple`, `exportResponsive`, `toResponse`,
`toPlaceholder`, `batchExport` and `apiResponse`. `exportImage` writes its file and returns, where
PHP's writes it and then throws a `TypeError`.

**Storage and exports**

- Stored files are named `<name>_<hash>.<ext>` without PHP's date, so one avatar maps to one file on
  every day. The hash covers the same inputs, hashed with SHA-256 instead of md5.
- Exports have no timestamp in their names, so exporting again replaces the same files.
- The watermark stays on the image, which is what the PHP method intends: PHP draws it and then rebuilds
  the avatar, which discards it. The text is aligned to its corner so it stays inside the image, and
  `opacity` is the real opacity (0.7 by default, the picture PHP's default transparency 0.3 draws).
- The store keeps no list of exported files. Every method returns the files it wrote.
- `getStorageMetrics` has no counterpart. `Store.Stats` measures the directory on every call.

**Framework**

- There are no by-name attribute getters (`getAttribute('shape')`). Use the typed getters: `Shape`,
  `Background`, `Width` and the rest.
- `config-hd.php` declares keys that no PHP code reads (`hd.antialiasing`, `hd.dpi`, `performance.*` and
  others). They have no setting here either.
- Lumen is a PHP-only framework. The package registers the same two bindings for Laravel for Go: the
  avatar and its initials generator.

## Installation and configuration

See the [guide](docs/index.md). It covers [styling](docs/styling.md), [output and SVG safety](docs/output.md),
[storage and HTTP responses](docs/storage-and-responses.md) and [the settings](docs/configuration.md).

## Compatibility

<!-- kit:compatibility -->
| Module | Framework | Go |
| --- | --- | --- |
| `github.com/bowerbird-si/laravel-go-avatar` | `go.laravel.com` v0.2.0 | 1.27 |
<!-- /kit:compatibility -->

<!-- kit:counts -->
32 tests · 146 PHP fixtures · 11 fuzz targets (counted by `kit readme`)
<!-- /kit:counts -->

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
