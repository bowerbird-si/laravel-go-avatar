# Threat model: `laravel-go-avatar`

`laravel-go-avatar` turns untrusted display names, email addresses, styling strings, and optional caller-provided font binaries into embeddable SVG, raster images (PNG, JPEG, WebP), Gravatar URLs, HTTP responses, cached data URIs, and stored files. `kit.toml` sets `security_sensitive = true`.

## Assets and trust boundaries

| Boundary | Untrusted inputs | Protected assets |
| --- | --- | --- |
| SVG output (`SVG`, `SafeSVG`, `avatarSVG`, HTTP `image/svg+xml`, stored SVG) | Display names, custom initials, theme/caller colors, border colors, `font-family` | Host HTML document origin (XSS, CSS/SVG injection, external resource fetch via `url(...)`) |
| Gravatar URL generation (`Gravatar`, `GravatarWithoutSize`, `avatarGravatar`) | Display names, caller query parameters | URL structure, preventing query-parameter injection |
| Font loading and rasterization (`ParseFont`, `LoadFont`, `LoadFontFS`, `Image`, `Placeholder`, `SpriteSheet`) | Font bytes/files, image dimensions, font size, initials length, sprite variation counts | Process memory, CPU availability, crash/panic resistance |
| Local filesystem exports (`Save`, `ExportResponsive`, `ExportFormats`, `BulkExport`) | Avatar names, size labels, output paths | Host filesystem outside target directory, existing files on write failure |
| Laravel cache and storage (`laravelavatar.Base64`, `Store.*`) | Cached values, storage listings, request contexts, user names | Template safety (`template.URL`), unrelated storage objects outside configured prefix, multi-tenant privacy |
| HTTP responses (`laravelavatar.Response`, `ResponseFor`) | Request parameters, user avatar names | User privacy on shared caches/CDNs |

## Threats and mitigations

### 1. SVG XSS, attribute breakout, and CSS/SVG injection

* **Threat:** Untrusted initials, color strings, or `font-family` values break out of XML attributes or inject `<script>`, `url(https://...)`, or XML-disallowed C0 control characters when SVG is embedded inline via `template.HTML` or served as `image/svg+xml`.
* **Mitigation:**
  * `Avatar.SVG()` escapes `&`, `<`, `>`, `"`, and `'` (`&apos;`) and substitutes invalid UTF-8 sequences using PHP's `ENT_XML1 | ENT_QUOTES | ENT_SUBSTITUTE` rules, preventing attribute or tag breakout.
  * `Avatar.ValidateSafeSVG()` and `Avatar.SafeSVG()` enforce a strict embedding policy: resolved paint values (`background`, `foreground`, `borderColor`) must match a safe CSS/SVG paint allowlist (`#rgb`, `#rgba`, `#rrggbb`, `#rrggbbaa`, CSS named colors, numeric `rgb()`/`rgba()`/`hsl()`/`hsla()`, `currentColor`, `transparent`, `none` — rejecting `url(...)`, quotes, `;`, `<`, `>`, and control bytes); `font-family` must match a strict font-name allowlist; and initials/attributes may not contain XML-forbidden control characters (`\x00`–`\x08`, `\x0B`, `\x0C`, `\x0E`–`\x1F`, `\x7F`).
  * `laravelavatar`'s `avatarSVG` template function calls `SafeSVG` itself; the SVG HTTP responses and everything the store writes go through `Avatar.Encode`, which runs the check and refuses an unsafe avatar with `ErrUnsafeSVG`. `Avatar.SVG()` alone returns PHP's exact string, for output that is not embedded in a page.

### 2. Query-parameter injection in Gravatar URLs

* **Threat:** PHP's `Avatar::toGravatar($param)` concatenates `"$key=$value&"` without URL encoding. A parameter value such as `d = "https://example.com/a?x=1&r=x"` injects arbitrary Gravatar parameters.
* **Mitigation:** `Avatar.Gravatar` and `Avatar.GravatarWithoutSize` RFC 3986 percent-encode all query keys and values. Standard unreserved values (`d=identicon`, `r=pg`, `s=100`) remain byte-identical to PHP.

### 3. Memory, CPU, and font-parsing DoS

* **Threat:** Oversized canvas dimensions (`width * height`), unbounded sprite sheets, huge names, huge or malformed TTF/OTF font files, non-finite font sizes, or concurrent raster bursts exhaust memory or CPU.
* **Mitigation:**
  * Hard bounds in core: `MaxDimension = 2048` px per side, `MaxPixels = 4_194_304` total pixels (single avatars and `SpriteSheet`), `MaxNameBytes = 16 KiB` (enforced in `Create` before hashing/transliteration/callbacks), `MaxChars = 64`, finite `FontSize` (`0 < px <= 2048`), `MaxFontBytes = 16 MiB`, `MaxSpriteVariations = 64`, `MaxBatchSize = 1000`.
  * `LoadFont` and `LoadFontFS` cap reads with `io.LimitReader(r, MaxFontBytes+1)` before allocating the full buffer.
  * `ParseFont` copies input bytes before calling `sfnt.Parse` so caller mutation cannot corrupt parsed font memory or the cached SHA-256 font digest.
  * Each render constructs a fresh `opentype.Face` (avoiding concurrent state mutation on faces).
  * `laravelavatar` enforces a per-application render concurrency semaphore (`MaxConcurrency`, default `runtime.GOMAXPROCS(0)`) across template cache misses, HTTP responses, storage puts, HD batch and responsive exports, and sprite sheets.
  * A glyph's ink may reach at most twice the font size plus 64 pixels from its origin, a limit that comes from the validated font size and never from the font file; its area may cover at most four times the image (at least 512 by 512 pixels, at most the largest image), and the glyphs of one text four times that. Every line is measured, and the whole text checked, before the first glyph is drawn: the font engine sizes a glyph's mask from these bounds, so a font that declares huge glyphs is refused before anything is allocated for it. A watermark is drawn at the pen positions it was measured with, kerning included, so it stays inside its margin. `EncodeImage` applies the image bounds to any image it is given, and the exports encode and write one file at a time.
  * A theme selection holds at most `MaxThemeNames = 64` names of at most 64 bytes each; a Gravatar query is built from a map of at most `MaxGravatarInputKeys = 128` keys, which is not walked beyond that count, and keeps at most `MaxGravatarParams = 32` parameters within `MaxGravatarQueryBytes = 4096` bytes, escaping each only within the bytes left; a watermark keeps the position it was given only as one of its five.
  * The email address check behind the initials is a backtracking matcher with a budget of 100,000 steps per input; past it the address is refused, as PCRE does past its backtracking limit. An input is at most 320 ASCII bytes.

### 4. Path traversal and partial-write corruption on local exports

* **Threat:** Crafted names containing `/`, `\`, `..`, NUL, or control bytes escape the export directory. Partial writes or ignored encoder errors (notably `nativewebp v1.3.0` ignoring `io.Writer` errors in `writer.go`) leave truncated or corrupted files or clobber an existing valid export.
* **Mitigation:**
  * `SanitizeFilename` reads at most the first 192 bytes of a name, replaces unsafe characters and control bytes with `_`, strips `..`, collapses `_`, trims leading/trailing `_` and `.`, caps at 100 bytes on a valid UTF-8 boundary, and falls back to `"avatar"`.
  * `ExportResponsive`, `ExportFormats`, and `BulkExport` open the destination directory once with `os.OpenRoot(dir)`, write to an exclusive root-relative temporary file, sync and close it, and rename atomically inside the root. `Save` checks the options and their combination with the format before it creates anything, then writes to an exclusive temporary file in the destination directory, syncs it, sets its mode through the open file and renames atomically; its path is the application's to choose and has no root of its own.
  * WebP encoding always buffers `nativewebp.Encode` into an internal `bytes.Buffer` and copies to the target `io.Writer`, checking all write and short-write errors.

### 5. Storage prefix escape, destructive cleanup, and cache poisoning

* **Threat:** Misconfigured or empty storage prefix causes `Cleanup` to enumerate and delete unrelated application objects; corrupt or attacker-controlled cache entries inject `javascript:` URLs into `template.URL`; private `local` disks fail `Disk.URL` or cache request-host-dependent URLs.
* **Mitigation:**
  * `laravelavatar.Store` requires a canonical, relative, non-root directory (rejecting `""`, `.`, `/`, `..`, backslashes, and control bytes). Every path a cleanup lists is checked to lie under that directory; size names that become part of a file name must be 1 to 64 letters, digits, `-` or `_`, when the application boots and again in every call that takes one; and every file path is checked to lie inside its directory before it is used. `Cleanup`, `CleanupAge` and `Stats` see only files with a name the package gives its own files (`<name>_<file id>.<ext>` in the storage directory, `<file id>[_<size>].<ext>` and `<name>_sprite.<ext>` with a raster extension in the export directory) that lie directly in one of the two directories: any other file under them, in a subdirectory of either or elsewhere, is never counted, deleted or hashed, so a planted link to another directory costs at most files with such names. The directories are still the application's: give the package ones that nothing else writes.
  * Duplicate cleanup bounds content hashing (`MaxDuplicateHashBytes = 8 MiB`), keeps the oldest object and, of two with one modification time, the first in path order, and counts only files it deleted. `Cleanup` and `CleanupAge` take a lock in the application's cache store (`avatar-storage-cleanup`, a ten-minute lease that is not renewed), so one cleanup runs at a time across the processes that share the store; another that starts meanwhile returns `ErrCleanupInProgress`. A cleanup that a write starts runs under a context of its own, so it finishes when the request is cancelled, for at most 30 seconds.
  * Maintenance has no scan ceiling by default. A positive budget (4096 is a starting point for production) limits entries inspected and stat calls. Cleanup uses one snapshot. An over-budget listing produces no maintenance deletions or partial statistics. This bounds package work, not the driver's internal listing buffer. With both byte and scan limits configured, capped writes take the cleanup lock before checking key existence and hold it through quota enforcement and rollback. Rollback attempts to remove only keys newly created in the capped directory, never cache hits or overwritten keys. It checks both the lease's age (with a one-minute margin) and the cache's owner token before cleanup on a write lease and immediately before each rollback deletion. An expired or unverifiable lease cannot authorize rollback. This assumes a dedicated disk and cooperative package processes using the same settings and shared lock.
  * Every writer creates or places everything it can before the first file, and returns the files it wrote together with an error that stops it midway. When the storage directory is over its cap after a write, a cleanup runs, and a file of that call which it removed is an error that wraps `ErrLimitExceeded`: a result without an error names a file that was on the disk when the call returned. Writes to an export directory that overlaps the storage directory count for the cap.
  * `Store.CachedKey` and `Store.CachedOrStore` name a file by a file id (everything the avatar renders, the format and the encode options), so a hit can only name the file the request itself would store; a hit gets the checks a write gets, and still checks that the file exists; URLs are resolved per request. A stored SVG is read back before it answers and must hold exactly the avatar's own safe markup; raster files are not read back. That check narrows the window in which a replaced file could be served; a disk that others can write to is outside the package's control.
  * `laravelavatar.Base64` and `avatarBase64` treat JSON decode errors on cache entries as misses (separately from backend transport errors). An entry's length is bounded before anything is decoded from it, and it is accepted only as a `data:image/png;base64,` URI of an intact PNG before it becomes a `template.URL`: the signature; IHDR, one or more IDAT and IEND and no other chunk; each chunk's CRC; a size the renderer can produce, 8-bit RGB or RGBA without interlacing; and one zlib stream, read a row at a time within the announced size, that inflates to exactly the image's bytes with a filter byte of 0 to 4 on every row, ends with its checksum, and is followed by no compressed byte.
  * No error of the package repeats a value that can come from a request (a name, a color, a theme, a shape, a size or format name, a font family, a watermark text) nor a path with a name in it: errors give the position, the rule and the limit. An error from a file or a disk, whose message or nested cause can carry a path or an object's URL, is shown as a fixed sentence with a short note for a common cause; the original stays reachable with `errors.Is` and `errors.As`.

### 6. HTTP response privacy

* **Threat:** Serving user avatars with `Cache-Control: public, max-age=31536000` by default leaks private user initials/names into shared proxies or CDNs.
* **Mitigation:** `laravelavatar.Response`, `ResponseFor` and `NotModified` default to `Cache-Control: private, no-store`. Public caching (`public, max-age=...`) requires explicit opt-in via `WithPublicResponses(true)` or `PublicCache(maxAge)`. ETags use a strong quoted SHA-256 digest of exact response bytes. A 304 is sent for a GET or HEAD only: when `If-None-Match` is present it alone decides and `If-Modified-Since` is ignored, even when it is empty; its field is read as a list of entity tags of the `etagc` byte class, empty ones included, at most 16 lines and 4096 bytes, the whole of which must be well formed; `*` matches only as the whole field, with nothing but spaces and tabs around it; tags are compared weakly. Without it, `If-Modified-Since` decides against `Last-Modified` when it is one field line of at most 64 bytes: more lines, or a longer one, never give a 304.

### 7. Third-party asset licensing

* **Threat:** Upstream `laravolt/avatar@8.0.2` includes `fonts/rockwell.ttf` (Copyright 1990 Adobe Systems Incorporated, proprietary).
* **Mitigation:** `rockwell.ttf` is never bundled. Only Apache-2.0 `fonts/OpenSans-Bold.ttf` (v1.10, SHA-256 `5894a3649b213cf5b2d673b6e7a871815fd1d120fa68a463592f27db14eae323`) is embedded, shipped with `fonts/LICENSE-OpenSans.txt` and `NOTICE`.

## Fuzz testing

Native Go fuzz targets. `go test` runs their seeds; the committed corpora are under `testdata/fuzz/` and `laravelavatar/testdata/fuzz/`. Each target ran for at least 15 seconds before the 0.1.0 release.

* `FuzzSVG`: names through `SVG()` for both shapes. The name can add no element and no attribute, whatever its bytes.
* `FuzzSafeSVG`: names, colors and font families fixed on the avatar, through `SafeSVG()`. The styles are checked to have reached the avatar; an accepted SVG is well-formed XML with the template's exact elements and attributes; a refused one is `ErrUnsafeSVG`. `TestSafeSVGPolicy` pins both outcomes with known cases.
* `FuzzInitials`: arbitrary bytes, lengths and flags through the default generator and `ToASCII`. A valid UTF-8 name gives valid initials of at most the requested length. It found a panic on a negative length with malformed UTF-8, fixed before release; the input is in the corpus.
* `FuzzIsEmail`: the address check behind the initials. It never panics, its work stays within the step budget, and accepted input is ASCII with a local part.
* `FuzzParseColor`: colors through the parser and the renderer.
* `FuzzParseFont`: arbitrary bytes through the font parser, seeded with the whole bundled font. A font that parses renders.
* `FuzzSanitizeFilename`: a file name never leaves its directory and is never empty.
* `FuzzGravatar`: a name and multiple parameters cannot shape the URL beyond its query. It checks deterministic sorting, percent encoding, duplicate keys and output limits.
* `FuzzRaster`: every size and name through the renderer and the PNG encoder.
* `FuzzStorageName`, `FuzzStorageDirectory` (`laravelavatar`): the storage file name, and the directory the cleanup follows.
* `FuzzCachedPNG` (`laravelavatar`): the cache's own decoder. An entry it accepts is an intact PNG within the bounds, one that decodes with all its pixels; one over the size bound is refused before it is decoded.
* `FuzzETagMatches` (`laravelavatar`): the `If-None-Match` list. A malformed list never matches, nothing over the limits does, and a proper single element matches itself.


On 2026-12-09 the multi-key `FuzzGravatar` target passed a 15-second run with 33,419 executions.
The other 0.1.1 targets were run with their committed and built-in seeds, not with longer fuzzing.
A seed-only coverage run (`go test -run='^Fuzz' -coverprofile=coverage.out ./...`) showed that
the seeds do not reach:

- the literal string fallback for same-side Gravatar integer overflow ties or equal infinities,
  or both directions of integer-versus-overflow comparisons. The ordered-pair unit tests pin those;
- the email matcher's step-budget exhaustion and several escaped-quote unit forms;
- font input over the byte limit, or the branches that load fonts through a filesystem;
- cached PNG chunks that are out of order, and inflated image rows that are short or have an
  invalid filter. The seeds do not drive the cache backend, HTTP conditional response logic or
  storage cleanup. Unit and integration tests cover those paths separately.
