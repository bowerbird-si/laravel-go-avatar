# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

### Fixed

- Restore the laravolt/avatar 8.0.2 watermark opacity contract from Intervention’s `withTransparency()`: default to 0.3 and replace the color’s alpha. Go still rejects zero opacity.
- Sort numeric Gravatar keys using PHP's string-key rules, with deterministic results for equal or contradictory comparisons.

### Changed

- Add an opt-in budget for cleanup and statistics scans. Scans are still unbounded by default. An oversized scan returns a limit error without deleting files or reporting partial totals.
- Sync all 154 PHP fixtures from the Rust port and extend the public API, adapter, cancellation and fuzz tests.
- Document the storage disk's trust boundary, the scan limit and the remaining PHP differences.

## [0.1.0] - 2026-12-08

### Added

- The `avatar` package: initials from names and email addresses, PHP's themes with colors and fonts picked by the name, SVG that matches PHP byte for byte, PNG, JPEG and WebP from a pure-Go renderer, Gravatar URLs, file exports, watermarks and sprite sheets.
- `avatar.SafeSVG`, a check that an avatar's SVG is safe to embed: colors and font family from an allowlist, and no character XML forbids.
- The `laravelavatar` package for Laravel for Go: the `AVATAR_*` settings, cached base64 data URIs, HTTP responses with ETags and conditional requests, storage on a disk with cleanup and statistics, and the `avatarSVG`, `avatarBase64` and `avatarGravatar` template helpers.
- Conformance tests against the 146 PHP fixtures that the Rust port owns, through the exported API as well as the package's internals, and thirteen fuzz targets for every parser of untrusted input, the cache's included.
