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
  * A glyph's ink may reach at most twice the face's height from its origin; the font engine sizes a glyph's mask from these bounds before drawing, so a font that declares huge glyphs is refused before anything is allocated for it. `EncodeImage` applies the image bounds to any image it is given, and the exports encode and write one file at a time.
  * The email address check behind the initials is a backtracking matcher with a budget of 100,000 steps per input; past it the address is refused, as PCRE does past its backtracking limit. An input is at most 320 ASCII bytes.

### 4. Path traversal and partial-write corruption on local exports

* **Threat:** Crafted names containing `/`, `\`, `..`, NUL, or control bytes escape the export directory. Partial writes or ignored encoder errors (notably `nativewebp v1.3.0` ignoring `io.Writer` errors in `writer.go`) leave truncated or corrupted files or clobber an existing valid export.
* **Mitigation:**
  * `SanitizeFilename` replaces unsafe characters and control bytes with `_`, strips `..`, collapses `_`, trims leading/trailing `_` and `.`, caps at 100 bytes on a valid UTF-8 boundary, and falls back to `"avatar"`.
  * `ExportResponsive`, `ExportFormats`, and `BulkExport` open the destination directory once with `os.OpenRoot(dir)`, write to an exclusive root-relative temporary file, sync and close it, and rename atomically inside the root. `Save` writes to an exclusive temporary file in the destination directory, syncs it, and renames atomically; its path is the application's to choose and has no root of its own.
  * WebP encoding always buffers `nativewebp.Encode` into an internal `bytes.Buffer` and copies to the target `io.Writer`, checking all write and short-write errors.

### 5. Storage prefix escape, destructive cleanup, and cache poisoning

* **Threat:** Misconfigured or empty storage prefix causes `Cleanup` to enumerate and delete unrelated application objects; corrupt or attacker-controlled cache entries inject `javascript:` URLs into `template.URL`; private `local` disks fail `Disk.URL` or cache request-host-dependent URLs.
* **Mitigation:**
  * `laravelavatar.Store` requires a canonical, relative, non-root directory (rejecting `""`, `.`, `/`, `..`, backslashes, and control bytes). Every path a cleanup lists is checked to lie under that directory; size names that become part of a file name must be 1 to 64 letters, digits, `-` or `_`, when the application boots and again in every call that takes one; and every file path is checked to lie inside its directory before it is used.
  * Duplicate cleanup bounds content hashing (`MaxDuplicateHashBytes = 8 MiB`), keeps the oldest object and, of two with one modification time, the first in path order, and counts only files it deleted. `Cleanup` and `CleanupAge` take a lock in the application's cache store (`avatar-storage-cleanup`, a ten-minute lease that is not renewed), so one cleanup runs at a time across the processes that share the store; another that starts meanwhile returns `ErrCleanupInProgress`.
  * `Store.Put` returns the storage object key independently of `Disk.URL`. The cache key and the file name of `Store.CachedOrStore` both derive from a file id (everything the avatar renders, the format and the encode options), so a hit can only name the file the request itself would store; a hit still checks that the file exists, and URLs are resolved per request.
  * `laravelavatar.Base64` and `avatarBase64` treat JSON decode errors on cache entries as misses (separately from backend transport errors). An entry's length is bounded before anything is decoded from it, and it is accepted only as a `data:image/png;base64,` URI of an intact PNG (every chunk well formed with its CRC, a size the renderer can produce) before it becomes a `template.URL`.

### 6. HTTP response privacy

* **Threat:** Serving user avatars with `Cache-Control: public, max-age=31536000` by default leaks private user initials/names into shared proxies or CDNs.
* **Mitigation:** `laravelavatar.Response`, `ResponseFor` and `NotModified` default to `Cache-Control: private, no-store`. Public caching (`public, max-age=...`) requires explicit opt-in via `WithPublicResponses(true)` or `PublicCache(maxAge)`. ETags use a strong quoted SHA-256 digest of exact response bytes, and a 304 is sent for a GET or HEAD only, when `If-None-Match` names that ETag (weak comparison, or `*`) or `If-Modified-Since` is not older than `Last-Modified`.

### 7. Third-party asset licensing

* **Threat:** Upstream `laravolt/avatar@8.0.2` includes `fonts/rockwell.ttf` (Copyright 1990 Adobe Systems Incorporated, proprietary).
* **Mitigation:** `rockwell.ttf` is never bundled. Only Apache-2.0 `fonts/OpenSans-Bold.ttf` (v1.10, SHA-256 `5894a3649b213cf5b2d673b6e7a871815fd1d120fa68a463592f27db14eae323`) is embedded, shipped with `fonts/LICENSE-OpenSans.txt` and `NOTICE`.

## Fuzz testing

Native Go fuzz targets. `go test` runs their seeds; the committed corpora are under `testdata/fuzz/` and `laravelavatar/testdata/fuzz/`. Each target ran for at least 20 seconds before the 0.1.0 review.

* `FuzzSVG`: names through `SVG()` for both shapes. The name can add no element and no attribute, whatever its bytes.
* `FuzzSafeSVG`: names, colors and font families fixed on the avatar, through `SafeSVG()`. The styles are checked to have reached the avatar; an accepted SVG is well-formed XML with the template's exact elements and attributes; a refused one is `ErrUnsafeSVG`. `TestSafeSVGPolicy` pins both outcomes with known cases.
* `FuzzInitials`: arbitrary bytes, lengths and flags through the default generator and `ToASCII`. A valid UTF-8 name gives valid initials of at most the requested length. It found a panic on a negative length with malformed UTF-8, fixed before release; the input is in the corpus.
* `FuzzIsEmail`: the address check behind the initials. It never panics, its work stays within the step budget, and accepted input is ASCII with a local part.
* `FuzzParseColor`: colors through the parser and the renderer.
* `FuzzParseFont`: arbitrary bytes through the font parser, seeded with the whole bundled font. A font that parses renders.
* `FuzzSanitizeFilename`: a file name never leaves its directory and is never empty.
* `FuzzGravatar`: a name and a parameter cannot shape the URL beyond its query.
* `FuzzRaster`: every size and name through the renderer and the PNG encoder.
* `FuzzStorageName`, `FuzzStorageDirectory` (`laravelavatar`): the storage file name, and the directory the cleanup follows.
* `FuzzCachedPNG` (`laravelavatar`): the cache's own decoder. An entry it accepts is an intact PNG within the bounds; one over the size bound is refused before it is decoded.
