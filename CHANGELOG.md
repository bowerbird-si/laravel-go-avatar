# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

## [0.5.0] - 2026-12-28

Requires `go.laravel.com` v0.7.0 (was v0.4.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.7.0 (was v0.4.0).

### Migration from 0.4

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/laravel-go-avatar v0.4.0
    go.laravel.com v0.4.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.7.0 github.com/bowerbird-si/laravel-go-avatar@v0.5.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/laravel-go-avatar v0.5.0
    go.laravel.com v0.7.0
)
```

No package API changes are needed.

## [0.4.0] - 2026-12-17

Requires `go.laravel.com` v0.4.0 (was v0.3.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.4.0 (was v0.3.0).

### Migration from 0.3

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/laravel-go-avatar v0.3.0
    go.laravel.com v0.3.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.4.0 github.com/bowerbird-si/laravel-go-avatar@v0.4.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/laravel-go-avatar v0.4.0
    go.laravel.com v0.4.0
)
```

No package API changes are needed.

## [0.3.0] - 2026-12-11

Requires go.laravel.com v0.3.0 (was v0.2.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.3.0 (was v0.2.0).
- Add cookbook recipes for image delivery, Gravatar, and cache maintenance, plus a troubleshooting guide.

### Security

- Update `golang.org/x/net` to v0.64.0 for the fix in GO-2026-7051.

### Migration from 0.2

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/laravel-go-avatar v0.2.0
    go.laravel.com v0.2.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.3.0 github.com/bowerbird-si/laravel-go-avatar@v0.3.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/laravel-go-avatar v0.3.0
    go.laravel.com v0.3.0
)
```

The Go 1.27 minimum is unchanged. No package API changes are needed.

## [0.2.0] - 2026-12-09

### Changed

- **Breaking:** Default watermark opacity changes from 0.7 (70%, as documented in v0.1.0) to 0.3 (30%, alpha 77/255), and opacity now replaces the color's alpha channel instead of multiplying it, matching `laravolt/avatar` 8.0.2 and Intervention Image's `withTransparency()`. Watermarked `EncodeFingerprint` keys now use `w2` instead of `w`, so live caches render fresh rasters on upgrade. Go still rejects zero opacity.
- Add an opt-in budget (`AVATAR_MAINTENANCE_SCAN_LIMIT` / `WithMaintenanceScanLimit`) for cleanup and statistics scans. Scans remain unbounded by default; an oversized scan returns `ErrLimitExceeded` without deleting files or reporting partial totals.
- Sync all 154 PHP fixtures from the Rust port and extend the public API, adapter, cancellation, and fuzz tests.
- Document the storage disk's trust boundary, the scan limit, and the remaining PHP differences.

### Fixed

- Sort numeric Gravatar keys using PHP 8.5's `ksort()` string-key rules, with deterministic results for equal or contradictory comparisons.

### Migration from 0.1

To retain the v0.1.0 70% watermark appearance with opaque colors, pass `avatar.WatermarkOpacity(0.7)` explicitly.

Before:

```go
wm, err := avatar.NewWatermark("DRAFT")
```

After:

```go
wm, err := avatar.NewWatermark("DRAFT", avatar.WatermarkOpacity(0.7))
```

## [0.1.0] - 2026-12-08

### Added

- The `avatar` package: initials from names and email addresses, PHP's themes with colors and fonts picked by the name, SVG that matches PHP byte for byte, PNG, JPEG and WebP from a pure-Go renderer, Gravatar URLs, file exports, watermarks and sprite sheets.
- `avatar.SafeSVG`, a check that an avatar's SVG is safe to embed: colors and font family from an allowlist, and no character XML forbids.
- The `laravelavatar` package for Laravel for Go: the `AVATAR_*` settings, cached base64 data URIs, HTTP responses with ETags and conditional requests, storage on a disk with cleanup and statistics, and the `avatarSVG`, `avatarBase64` and `avatarGravatar` template helpers.
- Conformance tests against the 146 PHP fixtures that the Rust port owns, through the exported API as well as the package's internals, and thirteen fuzz targets for every parser of untrusted input, the cache's included.
