# Troubleshooting

Look up every sentinel error in `avatar` and `laravelavatar`, check built-in resource limits, and resolve SVG safety, font, storage and caching issues.

Match all errors with `errors.Is`; functions may wrap sentinels with context naming the offending option or file.

## Sentinel error reference

| Package | Sentinel | When it is returned | Fix |
| --- | --- | --- | --- |
| `avatar` | `avatar.ErrInvalidOption` | Nil option, invalid font size (`<= 0`, non-finite, or `> 2048`), invalid JPEG quality, invalid watermark opacity (`<= 0` or `> 1`), or invalid responsive size name | Pass valid positive finite values and check option bounds |
| `avatar` | `avatar.ErrInvalidShape` | Shape other than `avatar.Circle` or `avatar.Square` | Map external input to `avatar.Circle` or `avatar.Square` |
| `avatar` | `avatar.ErrInvalidDimension` | Width or height outside `1..2048`, or total pixels above `MaxPixels` (`4,194,304`) | Keep dimensions within `1..2048` px per side |
| `avatar` | `avatar.ErrInvalidColor` | Color string the raster renderer cannot parse | Use hex (`#RRGGBB`, `#RGB`, `#RRGGBBAA`), `rgb()`, `rgba()`, or a CSS named color |
| `avatar` | `avatar.ErrUnknownTheme` | `avatar.Theme(...)` names an unregistered theme, or `a.With(avatar.Theme("*"))` passed lone `"*"` on an avatar | Register the theme with `AddTheme`, `BuiltinThemes`, or `HDThemes`, or select `"*"` only in `avatar.New` |
| `avatar` | `avatar.ErrInvalidFont` | Unreadable or invalid TrueType/OpenType font data in `ParseFont`, `LoadFont` or `LoadFontFS` | Supply a valid `.ttf`/`.otf` file under `MaxFontBytes` (`16 MiB`) or use `avatar.DefaultFont()` |
| `avatar` | `avatar.ErrUnsupportedFormat` | Unknown format string/extension, or using `WithWatermark` with `SVGFormat` | Use `PNGFormat`, `JPEGFormat`, `WebPFormat`, or `SVGFormat` (rasters only for watermarks) |
| `avatar` | `avatar.ErrUnsafeSVG` | `SafeSVG`, `ValidateSafeSVG`, `Encode(SVGFormat)`, `avatarSVG`, or SVG disk read-back rejects a color, font family or XML control character | Restrict colors and font families to safe constants (no `url(...)`, quotes, semicolons or control chars) |
| `avatar` | `avatar.ErrLimitExceeded` | Input exceeds resource caps (`MaxNameBytes`, `MaxBatchSize`, etc.), watermark does not fit image, storage cap evicted a newly written file, or maintenance scan budget ran out | Shorten inputs, shrink watermark/increase size, raise `AVATAR_MAX_STORAGE_MB` or `AVATAR_MAINTENANCE_SCAN_LIMIT` |
| `laravelavatar` | `laravelavatar.ErrCleanupInProgress` | `Cleanup`, `CleanupAge` or `Optimize` ran while another process holds the 10-minute cleanup lock in the cache store | Treat as a no-op in scheduled jobs and let the active cleanup finish |
| `errors` | `errors.ErrUnsupported` | `Store.CachedURL` called on a disk that has no public URL (such as a private local disk) | Configure a public disk (`AVATAR_STORAGE_DISK=public`) or use `Store.CachedKey` |

## Built-in resource limits

| Constant | Limit | Applies to |
| --- | --- | --- |
| `avatar.MaxDimension` | `2048` px | Maximum width or height per side |
| `avatar.MaxPixels` | `4,194,304` px | Maximum `width * height` of one image or sprite sheet |
| `avatar.MaxNameBytes` | `16 KiB` | Input name length in `Create` |
| `avatar.MaxChars` | `64` | `Chars(n)` bound |
| `avatar.MaxInitialsBytes` | `4 KiB` | Output of a custom `InitialsGenerator` |
| `avatar.MaxFontBytes` | `16 MiB` | Font file size for `ParseFont`/`LoadFont` |
| `avatar.MaxBatchSize` | `1000` | Names in batch exports or responsive sizes in `WithSizes` |
| `avatar.MaxSpriteVariations` | `64` | Avatars per sprite sheet |
| `avatar.MaxPoolSize` | `1024` | Entries in color or font pools |
| `avatar.MaxGravatarParams` / `MaxGravatarInputKeys` | `32` / `128` | Kept Gravatar query params / max input map keys (`4096` query bytes max) |

## Common symptoms and fixes

### `avatarSVG` or `a.Encode(avatar.SVGFormat)` fails with `avatar.ErrUnsafeSVG`

- **Cause:** A color or `FontFamily` contained a disallowed CSS construct (such as `url(...)`, `expression(...)`, quotes, semicolons, braces, or angle brackets) or an XML-forbidden control character, or a stored SVG read back from disk did not match the avatar's own safe markup.
- **Fix:** Pass only validated constants for colors and font families (never raw request parameters), and isolate the avatar storage directory from untrusted writers.

### `Store.Cleanup` or `Store.Stats` returns `avatar.ErrLimitExceeded` without deleting anything

- **Cause:** The directory contains more entries than `AVATAR_MAINTENANCE_SCAN_LIMIT` (or `WithMaintenanceScanLimit`), so maintenance aborted safely rather than deleting files from an incomplete listing.
- **Fix:** Raise `AVATAR_MAINTENANCE_SCAN_LIMIT` (for example from `4096` to `16384`), prune stale files, or split unrelated files out of the avatar directory into a dedicated folder.

### `Store.Put` or `Store.API` fails with `avatar.ErrLimitExceeded` right after writing

- **Cause:** Writing the new file pushed the storage directory over `AVATAR_MAX_STORAGE_MB`, triggering cap cleanup that immediately evicted one of the files written by the same call (or hit `AVATAR_MAINTENANCE_SCAN_LIMIT` during cap enforcement).
- **Fix:** Raise `AVATAR_MAX_STORAGE_MB`, shorten `AVATAR_MAX_AGE_DAYS`, or separate `AVATAR_EXPORT_PATH` from `AVATAR_STORAGE_DIRECTORY` if both share `avatars`.

### `Store.CachedURL` fails with `errors.ErrUnsupported`

- **Cause:** The configured storage disk (such as a private local disk) does not expose public URLs.
- **Fix:** Set `AVATAR_STORAGE_DISK=public` (or `laravelavatar.WithDisk("public")`) for public links, or call `store.CachedKey(...)` and serve files through an authenticated route.

### `a.With(avatar.Theme("*"))` returns `avatar.ErrUnknownTheme`

- **Cause:** `"*"` expands all registered themes inside `avatar.New(...)` or inside a multi-theme list, while passing a lone `"*"` to `Avatar.With` returns an error (matching PHP `setTheme` not treating lone `"*"` as a theme name).
- **Fix:** Pass `avatar.Theme("*")` to `avatar.New(avatar.ConfigDefaults(), avatar.Theme("*"))` at setup time, or name a specific registered theme in `Avatar.With`.

### Watermarks look lighter or fail after upgrading from `v0.1.0` to `v0.2.0`

- **Cause:** `v0.2.0` matches PHP Intervention Image's `withTransparency()` opacity semantics (default opacity `0.3`, requiring `(0, 1]`, replacing the color's alpha rather than multiplying it).
- **Fix:** Pass an opacity strictly in `(0, 1]`—use `avatar.WatermarkOpacity(0.7)` with an opaque color to match the `v0.1.0` default contrast. Note that watermarked stored files receive new file IDs on upgrade.

### `laravelavatar.Base64` re-renders on every request across multiple workers

- **Cause:** The application's default cache store is process-local memory, or `AVATAR_CACHE_DURATION` is `<= 0`.
- **Fix:** Configure a shared cache store (such as Redis or database) and point `AVATAR_CACHE_STORE` (or `WithCacheStore`) at it so both base64 caching and the cleanup lock are shared across processes.

### PNG or WebP bytes differ from PHP `laravolt/avatar`

- **Cause:** Expected. `laravel-go-avatar` uses its own pure-Go anti-aliased raster renderer (no GD/Imagick) and writes lossless WebP.
- **Fix:** Compare `a.SVG()` when you need byte-for-byte parity with PHP; compare decoded pixels for raster images.

## Next steps

- Review environment variables and boot options in [Configuration](configuration.md).
- Copy tested HTTP, storage and maintenance recipes from the [Cookbook](cookbook.md).
- Compare PHP `laravolt/avatar` differences in [Migrating from PHP](migrating-from-php.md).
