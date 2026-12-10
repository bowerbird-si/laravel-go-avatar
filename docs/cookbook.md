# Cookbook

Tested Go recipes for ETag HTTP routes, custom themes and initials, responsive JSON APIs, watermarked exports, bounded cleanup and Gravatar fallbacks.

## 1. Serve cached avatars with ETag and `304 Not Modified`

**Goal:** Serve avatars from a parameterized route with strong SHA-256 ETags, `304 Not Modified` handling and explicit public caching for CDNs and browsers.

```go
package main

import (
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
	"github.com/bowerbird-si/laravel-go-avatar/laravelavatar"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func registerAvatarRoute(router *routing.Router) {
	router.Get("/avatars/{name}.png", func(r *web.Request) *web.Response {
		name := r.PathValue("name")
		a, err := laravelavatar.From(r.Context()).Create(name)
		if err != nil {
			return web.Fail(err)
		}
		res, err := laravelavatar.NotModified(
			r,
			a,
			avatar.PNGFormat,
			laravelavatar.PublicCache(365*24*time.Hour),
		)
		if err != nil {
			return web.Fail(err)
		}
		return res
	})
}
```

By default, avatar HTTP responses send `Cache-Control: private, no-store` because an avatar can identify a user. Pass `laravelavatar.PublicCache(maxAge)` per response (or `laravelavatar.WithPublicResponses(true)` on `laravelavatar.New(...)`) only when the URL changes whenever the avatar changes (for example by putting a version segment or user hash in the path).

## 2. Configure a custom brand theme and initials generator

**Goal:** Register a named brand theme and supply a concurrency-safe custom initials rule for every avatar in your application.

```go
lastTwo := avatar.InitialsFunc(func(name string, opts avatar.InitialsOptions) string {
	runes := []rune(strings.TrimSpace(name))
	if len(runes) == 0 {
		return ""
	}
	n := opts.Length
	if n <= 0 || n > len(runes) {
		n = len(runes)
	}
	out := string(runes[len(runes)-n:])
	if opts.Uppercase {
		return strings.ToUpper(out)
	}
	return out
})

pkg := laravelavatar.New(
	laravelavatar.WithAvatar(
		avatar.AddTheme("brand",
			avatar.Backgrounds("#0F766E", "#1D4ED8", "#7C3AED"),
			avatar.Foregrounds("#FFFFFF"),
			avatar.WithShape(avatar.Square),
			avatar.Border(0, "background", 12),
		),
		avatar.Theme("brand"),
		avatar.Generator(lastTwo),
	),
)
```

Custom `InitialsFunc` generators must be safe for concurrent use across requests and must apply `opts.Uppercase`, `opts.ASCII` and `opts.RTL` themselves if desired. Outside Laravel, pass the same `avatar.Option` values directly to `avatar.New(avatar.ConfigDefaults(), ...)`.

## 3. Return a JSON API payload with blurred placeholder and responsive URLs

**Goal:** Give a frontend client the primary avatar URL, a blurred inline PNG placeholder and every responsive size URL in one JSON response.

```go
router.Get("/api/avatars/{name}", func(r *web.Request) *web.Response {
	a, err := laravelavatar.From(r.Context()).Create(r.PathValue("name"))
	if err != nil {
		return web.Fail(err)
	}
	payload, err := laravelavatar.Storage(r.Context()).API(
		r.Context(),
		a,
		avatar.PNGFormat,
		"medium",
	)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(payload)
})
```

Configure a public storage disk (`AVATAR_STORAGE_DISK=public` or `laravelavatar.WithDisk("public")`) so `payload` contains public URLs instead of raw disk paths. The first request writes each responsive size and caches the primary location; subsequent requests reuse the stored files.

## 4. Store responsive sets, sprite sheets and watermarked rasters

**Goal:** Write responsive sizes or a horizontal variation strip to a storage disk, or encode a watermarked PNG directly.

```go
store := laravelavatar.Storage(ctx)
base := laravelavatar.From(ctx)

a, err := base.Create("Jane Doe")
if err != nil {
	return err
}

// Export all configured responsive sizes (thumbnail..xxl) to the export directory:
responsive, err := store.ExportResponsive(ctx, a, avatar.PNGFormat)
if err != nil {
	return err
}
_ = responsive["medium"].Path

// Build a horizontal sprite sheet of three theme variations:
v1, _ := a.With(avatar.Theme("colorful"))
v2, _ := a.With(avatar.Theme("pastel"))
v3, _ := a.With(avatar.Theme("grayscale-dark"))
sprite, err := store.CreateSpriteSheet(ctx, "Jane Doe", []avatar.Avatar{v1, v2, v3}, avatar.PNGFormat)
if err != nil {
	return err
}
_ = sprite.Path

// Encode a watermarked raster directly (raster formats only; opacity is in (0, 1]):
wm, err := avatar.NewWatermark("DRAFT",
	avatar.WatermarkPosition(avatar.BottomRight),
	avatar.WatermarkOpacity(0.5),
)
if err != nil {
	return err
}
watermarkedPNG, err := a.Encode(avatar.PNGFormat, avatar.WithWatermark(wm))
```

Never pass watermarks with `avatar.SVGFormat`—`ValidateEncode` rejects watermarks on SVG. Always validate watermark errors against `avatar.ErrLimitExceeded` when rendering small dimensions.

## 5. Run bounded storage cleanup and health checks

**Goal:** Keep the avatar storage directory within age and byte limits in a scheduled job while bounding directory scans and handling concurrent cleanup locks cleanly.

```go
pkg := laravelavatar.New(
	laravelavatar.WithDisk("public"),
	laravelavatar.WithMaxAge(30*24*time.Hour),
	laravelavatar.WithMaxBytes(500*1024*1024),
	laravelavatar.WithMaintenanceScanLimit(4096),
)
```

```go
func runAvatarMaintenance(ctx context.Context) error {
	store := laravelavatar.Storage(ctx)

	report, err := store.Optimize(ctx)
	if errors.Is(err, laravelavatar.ErrCleanupInProgress) {
		// Another worker already holds the 10-minute cleanup lock.
		return nil
	}
	if err != nil {
		return err
	}
	log.Printf("removed %d files, saved %d bytes", report.FilesRemoved, report.BytesSaved)

	health, err := store.Health(ctx)
	if err != nil {
		return err
	}
	log.Printf("avatar storage health: %s (%d files)", health.Status, health.Statistics.Files)
	return nil
}
```

Give `laravelavatar` dedicated storage and export directories (`AVATAR_STORAGE_DIRECTORY`, `AVATAR_EXPORT_PATH`) and a shared cache store across worker processes so the cleanup lock coordinates all nodes.

## 6. Embed safe SVG or link a Gravatar fallback

**Goal:** Validate SVG output before inserting it into HTML, or generate a Gravatar URL that falls back cleanly when no Gravatar exists.

```go
base, err := avatar.New(avatar.ConfigDefaults())
if err != nil {
	return err
}
a, err := base.Create("Jane Doe")
if err != nil {
	return err
}

// Always use SafeSVG() before embedding SVG into an HTML page:
safeMarkup, err := a.SafeSVG()
if err != nil {
	return err
}

// Build a Gravatar URL that returns 404 when the user has no Gravatar:
gravatarURL := a.Gravatar(map[string]string{
	"d": "404",
	"r": "pg",
})
_, _ = safeMarkup, gravatarURL
```

In Laravel for Go views, `{{ avatarSVG .Name (avatarSize 64) }}` runs `SafeSVG()` automatically and rejects unsafe CSS paints or XML-forbidden control characters.

## Next steps

- Review all styling options and themes in [Styling](styling.md).
- Inspect `SafeSVG`, watermarks and Gravatar sorting rules in [Output and SVG safety](output.md).
- Diagnose sentinel errors, storage limits and cache locks in [Troubleshooting](troubleshooting.md).
