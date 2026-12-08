# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

### Added

- The `avatar` package: initials from names and email addresses, PHP's themes with colors and fonts picked by the name, SVG that matches PHP byte for byte, PNG, JPEG and WebP from a pure-Go renderer, Gravatar URLs, file exports, watermarks and sprite sheets.
- `avatar.SafeSVG`, a check that an avatar's SVG is safe to embed: colors and font family from an allowlist, and no character XML forbids.
- The `laravelavatar` package for Laravel for Go: the `AVATAR_*` settings, cached base64 data URIs, HTTP responses with ETags and conditional requests, storage on a disk with cleanup and statistics, and the `avatarSVG`, `avatarBase64` and `avatarGravatar` template helpers.
- Conformance tests against the 146 PHP fixtures that the Rust port owns, through the exported API as well as the package's internals, and thirteen fuzz targets for every parser of untrusted input, the cache's included.

### Fixed

- A theme list with `"*"` in it is expanded as in the configuration; only a lone `"*"` on an avatar is an error, as PHP ignores it there.
- The base64 cache accepts only a complete PNG that decodes to the bytes its header announces, with a bounded inflate; before, a crafted entry could end without image data.
- `If-None-Match` is read as a list of entity tags, so a comma inside a quoted tag no longer splits it.
- `EncodeFingerprint` hashes every field with its length and the exact float bits, and `ContentHash` its fields with their lengths, which removes the collisions two settings had.
- A watermark is measured in the font engine's own units and placed at its corner's margin; a glyph the font lacks counts for the raster budget, which now comes from the font size, not from the font file.
- `EncodeImage` refuses an empty image, and `Save` an invalid option before it creates the file.
- `PutBatch` and `BatchExport` check every name and the size before the first file is written, `WithSizes` and the settings refuse more than `MaxBatchSize` sizes, and the storage cap holds after a batch that stops halfway.
- `Store.CachedKey` runs the SVG safety check for SVG only, as the raster formats need none.
- No error repeats a refused value, such as a name, a color, a watermark text or a size, and a color is valid CSS only when a decimal point is followed by a digit.
- `If-None-Match` takes precedence over `If-Modified-Since` whenever it is present, even when empty; its list must be well formed as a whole, `*` matches only as the whole field, and more than 16 lines or 4096 bytes never match.
- The base64 cache checks the filter byte of every row, admits only the encoder's chunk layout, requires the zlib stream to end with its checksum and nothing after it, and compares chunk lengths before narrowing them.
- A watermark is drawn at the pen positions it was measured with, kerning included, so it stays inside its margin.
- A glyph's ink is bounded in area by four times the image, and the glyphs of one text together by four times that, so a large font size costs no more on a small image than the image allows.
- Every writer of the store creates or places everything it can before the first file, and returns the files it wrote with an error that stops it midway. A file the storage cap removes at once is an error that wraps `ErrLimitExceeded`; exports into an export directory that overlaps the storage directory count for the cap; the cleanup a write starts no longer ends with the request.
- Cleanup and `Stats` see only files with a name the package gives its own files.
- A stored SVG is read back before `CachedKey` or `CachedOrStore` answers, and must hold the avatar's own markup.
- No error repeats a path with a name in it either, and no refused value in any syntax: colors, shapes, themes, size and format names, SVG paints and font families.
- `CacheKey` hashes the font size's exact bits, as `ContentHash` does.
- The Gravatar query keeps at most 32 parameters within 4096 bytes, a theme selection at most 64 names, and `SanitizeFilename` reads at most the first 192 bytes of a name.
- `Save` refuses a watermark with SVG before it creates a file, and sets the file's mode through the open file.
- `If-None-Match` tags are validated as RFC 9110 entity tags: an empty tag is allowed, a space or another forbidden byte inside one is not, and only a space or a tab may surround `*`. `If-Modified-Since` reads one field line of at most 64 bytes.
- The base64 cache reads an empty IDAT chunk, which a valid file can hold, and a cached file cut short at one no longer panics the reader.
- A watermark's ink is bounded as a sum, not only by its box. A glyph the font lacks is charged before it is passed over, and passed over before its mask is asked for.
- The cap is enforced once for all the files of a call: exports into a directory nested in the storage directory count for it, an export stopped midway still holds it, and a cancelled request no longer stops the cleanup.
- Cleanup sees a sprite sheet only with a raster extension and a name the sanitizer would not change.
- A cached SVG hit gets the checks a write gets: a watermark with SVG, or an SVG that is not safe to embed, is refused.
- An error of a remote disk keeps only a short note and its cause, which can carry a file's URL. Core file errors and the font loaders hide paths, and `Save` no longer repeats its path.
- `ParseFormat` reads at most 16 bytes, and the Gravatar query escapes a parameter only within the bytes left.
- `If-Modified-Since` is read only as one field line of at most 64 bytes; more lines never give a 304.
- Cleanup sees a file only directly in the storage directory or in the export directory, never in a subdirectory of either.
- `API` fails when the cap took a file its payload would name, and `BatchCreateAndExport` reports an avatar while any of its files is on the disk.
- `ValidateEncode` refuses an unknown format, `Save` hands its extension to the bounded parser unchanged, and a font that opens but cannot be read no longer puts its path in the error.
- The Gravatar query never exceeds its byte limit, and collects at most the keys a query can hold.
- An error from a file or a disk is a fixed sentence that keeps its cause reachable, so a nested error cannot carry a path either.
- The Gravatar query is built from a map of at most 128 keys; a larger map adds no parameter and is not walked.
- Cleanup reads a storage key as it is listed and never cleans it, so a key a disk would normalize to the package's own is not counted twice or deleted.
