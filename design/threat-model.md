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
  * `laravelavatar`'s `avatarSVG` template function, HTTP `SVGFormat` responses, and storage SVG writes MUST pass `ValidateSafeSVG()` before emitting `template.HTML` or serving/storing `image/svg+xml`.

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
  * `laravelavatar` enforces a per-application render concurrency semaphore (`MaxConcurrency`, default `runtime.GOMAXPROCS(0)`) across template cache misses, HTTP responses, storage puts, and HD batch/responsive operations.

### 4. Path traversal and partial-write corruption on local exports

* **Threat:** Crafted names containing `/`, `\`, `..`, NUL, or control bytes escape the export directory. Partial writes or ignored encoder errors (notably `nativewebp v1.3.0` ignoring `io.Writer` errors in `writer.go`) leave truncated or corrupted files or clobber an existing valid export.
* **Mitigation:**
  * `SanitizeFilename` replaces unsafe characters and control bytes with `_`, strips `..`, collapses `_`, trims leading/trailing `_` and `.`, caps at 100 bytes on a valid UTF-8 boundary, and falls back to `"avatar"`.
  * `ExportResponsive`, `ExportFormats`, and `BulkExport` open the destination directory once with `os.OpenRoot(dir)`, write to an exclusive root-relative temporary file, sync/close cleanly, and rename atomically inside the root. `Save` similarly writes to an exclusive temporary file in the destination directory and renames atomically.
  * WebP encoding always buffers `nativewebp.Encode` into an internal `bytes.Buffer` and copies to the target `io.Writer`, checking all write and short-write errors.

### 5. Storage prefix escape, destructive cleanup, and cache poisoning

* **Threat:** Misconfigured or empty storage prefix causes `Cleanup` to enumerate and delete unrelated application objects; corrupt or attacker-controlled cache entries inject `javascript:` URLs into `template.URL`; private `local` disks fail `Disk.URL` or cache request-host-dependent URLs.
* **Mitigation:**
  * `laravelavatar.Store` requires a canonical, relative, non-root directory prefix (rejecting `""`, `.`, `/`, `..`, backslashes, and control bytes). Every key enumerated for deletion is checked to be a strict descendant of that normalized prefix.
  * Duplicate cleanup bounds content hashing (`MaxDuplicateHashBytes = 8 MiB`), keeps the oldest object (tie-broken lexicographically by key), and counts only successful `Disk.Delete` calls. Process-local `sync.RWMutex` serializes writes and cleanups within one process (multi-replica deployments should coordinate cleanup via a distributed lock or scheduled singleton).
  * `Store.Put` returns the storage object key independently of `Disk.URL`. `Store.CachedOrStore` caches scoped object keys (not request-host URLs), verifies `Disk.Exists`, and resolves URLs per request.
  * `laravelavatar.Base64` and `avatarBase64` treat JSON decode errors on cache entries as misses (separately from backend transport errors) and verify cached values are valid, bounded `data:image/png;base64,...` strings (`<= MaxCachedDataURIBytes`) before returning `template.URL`.

### 6. HTTP response privacy

* **Threat:** Serving user avatars with `Cache-Control: public, max-age=31536000` by default leaks private user initials/names into shared proxies or CDNs.
* **Mitigation:** `laravelavatar.Response` and `ResponseFor` default to `Cache-Control: private, no-store`. Public caching (`public, max-age=...`) requires explicit opt-in via `WithPublicResponses(true)` or `PublicCache(maxAge)`. ETags use a strong quoted SHA-256 digest of exact response bytes.

### 7. Third-party asset licensing

* **Threat:** Upstream `laravolt/avatar@8.0.2` includes `fonts/rockwell.ttf` (Copyright 1990 Adobe Systems Incorporated, proprietary).
* **Mitigation:** `rockwell.ttf` is never bundled. Only Apache-2.0 `fonts/OpenSans-Bold.ttf` (v1.10, SHA-256 `5894a3649b213cf5b2d673b6e7a871815fd1d120fa68a463592f27db14eae323`) is embedded, shipped with `fonts/LICENSE-OpenSans.txt` and `NOTICE`.

## Fuzz testing

Native Go fuzz targets with committed seed corpora under `testdata/fuzz/`:
* `FuzzSVG` — arbitrary names, colors, font families, and dimensions through `SVG()` (no panics, valid XML tag framing, no unescaped `<`/`>`/`"`/`'`).
* `FuzzSafeSVG` — verifies `SafeSVG()` rejects unsafe paints, `url(...)`, control characters, and unsafe font families.
* `FuzzInitials` — arbitrary UTF-8 and invalid byte sequences across `Length`, `Uppercase`, `ASCII`, and `RTL`.
* `FuzzIsEmail` — arbitrary strings through the `FILTER_VALIDATE_EMAIL` parser.
* `FuzzParseColor` — arbitrary color strings through CSS color parsing.
* `FuzzSanitizeFilename` — verifies output never contains `/`, `\`, `..`, NUL, control bytes, or exceeds 100 bytes.
* `FuzzParseFontRender` — arbitrary font bytes through `ParseFont` → `opentype.NewFace` → glyph rasterization.
* `FuzzStorageKey` — verifies prefix validation and descendant ownership checks in `laravelavatar`.
