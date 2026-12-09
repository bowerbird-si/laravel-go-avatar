# Configuration

The `laravelavatar` package reads its settings from environment variables, and an option on the package replaces one.

```go
laravelavatar.New(laravelavatar.WithHD(true), laravelavatar.WithQuality(80))
```

An option always wins over the variable it replaces. A value it cannot use, such as a directory outside
the disk's root or a disk that does not exist, is reported when the application boots.

## Settings

| Variable | Default | Option | What it sets |
| --- | --- | --- | --- |
| `AVATAR_HD_ENABLED` | `false` | `WithHD(true)` | The base avatar uses the HD size. |
| `AVATAR_HD_WIDTH`, `AVATAR_HD_HEIGHT` | `512`, `512` | `WithHDSize(width, height, fontSize)` | The HD size. |
| `AVATAR_HD_FONT_SIZE` | `192` | `WithHDSize` | The font size at the HD size. |
| `AVATAR_HD_JPG_QUALITY` | `90` | `WithQuality(quality)` | The JPEG quality of stored files and responses. |
| `AVATAR_CACHE_ENABLED` | `true` | `WithCache(enabled, prefix, ttl)` | Whether `laravelavatar.Base64` caches. |
| `AVATAR_CACHE_KEY_PREFIX` | `avatar_` | `WithCache` | The prefix of a cache key. |
| `AVATAR_CACHE_DURATION` | `86400` | `WithCache` | The lifetime of a cached data URI, in seconds. |
| `AVATAR_CACHE_STORE` | the application's store | `WithCacheStore(name)` | The cache store to use. |
| `AVATAR_EXPORT_PATH` | `avatars` | `WithExportDirectory(dir)` | Where exports and cached sizes go. |
| `AVATAR_STORAGE_DIRECTORY` | `avatars` | `WithStorageDirectory(dir)` | Where optimized avatars go, and what the cleanup reads. |
| `AVATAR_STORAGE_DISK` | the application's disk | `WithDisk(name)` | The disk files go to. |
| `AVATAR_MAX_STORAGE_MB` | `500` | `WithMaxBytes(limit)` | The cap of the storage directory, in MB. `0` means no cap. |
| `AVATAR_MAX_AGE_DAYS` | `30` | `WithMaxAge(age)` | How long a stored file may stay. `0` turns the age step off. |
| `AVATAR_MAINTENANCE_SCAN_LIMIT` | `0` | `WithMaintenanceScanLimit(limit)` | Listed entries per maintenance scan. Zero leaves scans unbounded. For production, start with a positive budget such as 4096. See [cleanup and statistics](storage-and-responses.md#cleanup-and-statistics). |

The directories are relative to the disk's root. A name that climbs out of it, such as `../secrets`,
is refused when the application boots.

The cache lifetime of zero or less never stores an entry. One cleanup runs at a time across the
processes that share the cache store, so they all need the same store.

## Responsive sizes

The responsive sizes name the dimensions an export or a cached URL can be asked for. The defaults are
PHP's:

| Name | Pixels | Font size |
| --- | --- | --- |
| `thumbnail` | 64 | 24 |
| `small` | 128 | 48 |
| `medium` | 256 | 96 |
| `large` | 512 | 192 |
| `xl` | 768 | 288 |
| `xxl` | 1024 | 384 |

`WithSizes` replaces the list, and copies it. Each size needs a unique name of 1 to 64 letters, digits,
`-` or `_` (the name becomes part of a file name), a size of at most 2048 pixels a side, and a font
size; a font size of zero takes 37.5% of the width. The application does not boot with a size that
breaks a rule:

```go
laravelavatar.WithSizes(
	avatar.ResponsiveSize{Name: "small", Width: 64, Height: 64, FontSize: 24},
	avatar.ResponsiveSize{Name: "large", Width: 256, Height: 256, FontSize: 96},
)
```

## Limits

| Option | Default | What it limits |
| --- | --- | --- |
| `WithURLTTL(ttl)` | seven days | How long `Store.CachedOrStore` keeps a stored file's location in the cache. A hit still checks that the file exists. |
| `WithMaxConcurrency(n)` | `GOMAXPROCS` | How many avatars the application rasterizes at once: cache misses, responses, exports and sprite sheets alike. |

Names are at most 16 KiB, initials at most 4 KiB, a batch holds at most 1000 names (an export: 1000
sizes or formats), and a sprite sheet at most 64 avatars. A larger input returns an error that wraps
`avatar.ErrLimitExceeded`.

## Styling the base avatar

`WithAvatar` applies options of the `avatar` package to the avatar every call starts from, after the
PHP configuration's defaults:

```go
laravelavatar.New(
	laravelavatar.WithAvatar(avatar.Theme("grayscale-dark"), avatar.WithShape(avatar.Square)),
)
```

See [Styling](styling.md) for every option.

## Testing

`WithClock` sets the time the package uses for HTTP dates and reports, so a test can freeze it:

```go
laravelavatar.New(laravelavatar.WithClock(func() time.Time { return frozen }))
```

The package needs no other setting in a test: `laraveltest.New` starts it with the rest of the application.

## Variables PHP has and this package does not

`IMAGE_DRIVER` selects GD or Imagick in PHP. Rasters come from the package's own renderer here, so
there is no driver to choose. `config-hd.php` also declares keys that no PHP code reads, such as
`hd.antialiasing`, `hd.dpi`, `performance.*` and `storage.cdn_url`; they have no variable here either.
