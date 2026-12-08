# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

### Added

- The `avatar` package: initials from names and email addresses, PHP's themes with colors and fonts picked by the name, SVG that matches PHP byte for byte, PNG, JPEG and WebP from a pure-Go renderer, Gravatar URLs, file exports, watermarks and sprite sheets.
- `avatar.SafeSVG`, a check that an avatar's SVG is safe to embed: colors and font family from an allowlist, and no character XML forbids.
- The `laravelavatar` package for Laravel for Go: the `AVATAR_*` settings, cached base64 data URIs, HTTP responses with ETags and conditional requests, storage on a disk with cleanup and statistics, and the `avatarSVG`, `avatarBase64` and `avatarGravatar` template helpers.
- Conformance tests against the 146 PHP fixtures that the Rust port owns, through the exported API as well as the package's internals, and twelve fuzz targets for every parser of untrusted input, the cache's included.

### Fixed

- A theme list with `"*"` in it is expanded as in the configuration; only a lone `"*"` on an avatar is an error, as PHP ignores it there.
- The base64 cache accepts only a complete PNG that decodes to the bytes its header announces, with a bounded inflate; before, a crafted entry could end without image data.
- `If-None-Match` is read as a list of entity tags, so a comma inside a quoted tag no longer splits it.
- `EncodeFingerprint` hashes every field with its length and the exact float bits, and `ContentHash` its fields with their lengths, so two settings never share one.
- A watermark is measured in the font engine's own units and placed at its corner's margin; a glyph the font lacks counts for the raster budget, which now comes from the font size, not from the font file.
- `EncodeImage` refuses an empty image, and `Save` an invalid option before it creates the file.
- `PutBatch` and `BatchExport` check every name and the size before the first file is written, `WithSizes` and the settings refuse more than `MaxBatchSize` sizes, and the storage cap holds after a batch that stops halfway.
- `Store.CachedKey` runs the SVG safety check for SVG only, as the raster formats need none.
- No error repeats a refused value, such as a name, a color, a watermark text or a size, and a color is valid CSS only when a decimal point is followed by a digit.
