# Migrating from PHP

This page maps the public laravolt/avatar calls to their Go equivalents, for code that moves from PHP; the protected helpers have no call of their own.

The `avatar` package holds the generator; `laravelavatar` holds what needs the framework: the cache,
the storage disk, HTTP responses and templates. Options replace PHP's fluent setters: a setter changes
the avatar in place, an option returns a copy. The README parity table's last verified date follows
the Rust fixture owner's regeneration of the shared PHP fixtures.

## The avatar

| PHP | Go |
| --- | --- |
| `new Avatar($config)` | `avatar.New(opts...)` |
| `Avatar::create('Jane Doe')` | `base.Create("Jane Doe")` |
| `->setBackground($color)` | `avatar.Background(color)` |
| `->setForeground($color)` | `avatar.Foreground(color)` |
| `->setDimension($width, $height)` | `avatar.Dimension(width, height)` |
| `->setResponsive($on)` | `avatar.Responsive(on)` |
| `->setFontSize($size)` | `avatar.FontSize(size)` |
| `->setFontFamily($family)` | `avatar.FontFamily(family)` |
| `->setFont($path)` | `avatar.Font(tf)` with `avatar.LoadFont(path)` |
| `->setBorder($size, $color, $radius)` | `avatar.Border(size, color, radius)` |
| `->setBorderRadius($radius)` | `avatar.BorderRadius(radius)` |
| `->setShape($shape)` | `avatar.WithShape(avatar.Shape(shape))` |
| `->setChars($n)` | `avatar.Chars(n)` |
| The config keys `uppercase`, `ascii` and `rtl` | `avatar.Uppercase(on)`, `avatar.ASCII(on)`, `avatar.RTL(on)` |
| `->setTheme('grayscale-dark')` | `avatar.Theme("grayscale-dark")` |
| `->addTheme($name, $config)` | `avatar.AddTheme(name, opts...)` |
| `->applyTheme($config)` | `a.ApplyTheme(opts...)` |
| `->setGenerator($generator)` | `avatar.Generator(g)` |
| `->getBackground()`, `->getForeground()`, `->getShape()`, `->getInitial()` | `a.Background()`, `a.Foreground()`, `a.Shape()`, `a.Initials()` |
| `->getAttribute($key)` | No counterpart: use the getter of the attribute. |

A fluent chain becomes one call with options:

```php
$avatar->create('Jane Doe')->setDimension(64, 64)->setShape('square')->toSvg();
```

```go
a, err := base.Create("Jane Doe")
if err != nil {
	return err
}
if a, err = a.With(avatar.Dimension(64, 64), avatar.WithShape(avatar.Square)); err != nil {
	return err
}
svg := a.SVG()
```

In PHP a chain changes the avatar itself. In Go the receiver stays as it was. Go also requires
whole-pixel dimensions within its render limits and positive, finite font sizes up to 2048 pixels.
PHP can emit SVG with values outside those limits. A zero height takes the width in both.

## Output

| PHP | Go |
| --- | --- |
| `->toSvg()` | `a.SVG()`, or `a.SafeSVG()` to [check it first](output.md#safe-svg) |
| `->toBase64()` | `a.Base64()` without a framework; `laravelavatar.Base64(ctx, a)` with the cache |
| `(string) $avatar` | `a.Base64()` |
| `->save($path, $quality)` | `a.Save(path, avatar.Quality(quality))` |
| `->getImageObject()` | `a.Image()` |
| `->toGravatar(['d' => 'identicon'])` | `a.Gravatar(map[string]string{"d": "identicon"})` |

## In a Laravel application

| PHP | Go |
| --- | --- |
| `Avatar::create($name)` (the facade) | `laravelavatar.From(ctx).Create(name)` |
| `app('avatar')` | `laravelavatar.From(ctx)` |
| `{{ Avatar::create($name)->toSvg() }}` | `{{ avatarSVG $name (avatarSize 64) }}` |
| `{{ Avatar::create($name)->toBase64() }}` in an `src` | `{{ avatarBase64 $name (avatarSize 64) }}` |
| `{{ Avatar::create($name)->toGravatar() }}` | `{{ avatarGravatar $name }}` |
| `config('laravolt.avatar…')` | The `AVATAR_*` variables, or the options of `laravelavatar.New` |
| `(new HDAvatarResponse([$config]))->createHD($name)` | `laravelavatar.New(laravelavatar.WithHD(true))` in the application's packages, then `From(ctx).Create(name)` |

## HD responses and storage

These are methods of PHP's `HDAvatarResponse`, `HDAvatar`, `ImageExport` and `StorageOptimization`.
In Go, `store := laravelavatar.Storage(ctx)`.

| PHP | Go |
| --- | --- |
| `createHD($name)` | `From(ctx).Create(name)`, with the HD size set when the application boots |
| `setHDMode(false)`, `setQuality('jpg', 80)`, `setResponsiveSize($name, $w, $h, $size)` | Boot settings, not changes to an avatar that exists: `laravelavatar.WithHD(false)`, `WithQuality(80)`, `WithSizes(...)` |
| `export($format, $quality)` | `store.ExportAllFormats(ctx, a)`, or `store.CachedKey(ctx, a, format, size)` for one file; neither takes a quality |
| `exportMultiple($formats)` | `store.ExportAllFormats(ctx, a)`, always PNG, JPEG and WebP |
| `exportResponsive($format)` | `store.ExportResponsive(ctx, a, format)` |
| `getExportedFiles()`, `clearExportedFiles()` | No counterpart: every call returns the files it wrote |
| `toResponse($format)` | `laravelavatar.Response(ctx, name, format)` or `laravelavatar.NotModified(r, a, format)` |
| `getCachedUrl($format, $size)` | `store.CachedURL(ctx, a, format, size)`, or `store.CachedKey` for the path. PHP leaves the avatar resized, unlike Go. |
| `toPlaceholder($width, $height)` | `a.Placeholder(width, height)` |
| `batchExport($names, $format, $size)` | `store.BatchExport(ctx, names, format, size)` |
| `cleanup($maxAgeDays)` | `store.CleanupAge(ctx, maxAge)` |
| `getStorageStats()` | `store.Stats(ctx)` |
| `createAndExport($name, $format)` | `store.CreateAndExport(ctx, name, format)` |
| `batchCreateAndExport($names, $format)` | `store.BatchCreateAndExport(ctx, names, format)` |
| `exportAllFormats($name)` | `store.ExportAllFormats(ctx, a)` |
| `createSpriteSheet($name, $variations)` | `store.CreateSpriteSheet(ctx, name, variations, format)` returns a `Stored` result. Use its `URL` field for the URL PHP returns. |
| `getAvatarInfo($name)` | `store.Info(ctx, a)` |
| `optimizeStorage()` | `store.Optimize(ctx)` |
| `apiResponse($name)` | `store.API(ctx, a, format, size)` |
| `healthCheck()` | `store.Health(ctx)` |

`export`, `exportMultiple`, `exportResponsive`, `toResponse`, `toPlaceholder`, `batchExport` and
`apiResponse` throw an `Error` in PHP with Intervention Image 4. They work here.

## Image and storage exports

| PHP | Go |
| --- | --- |
| `exportImage($path, $format, $options)` | `a.Save(path, opts...)`, or `store.Put(ctx, a, format, opts...)` |
| `exportResponsiveSizes($basePath, $sizes, $format)` | `a.ExportResponsive(dir, base, sizes, format)` |
| `bulkExport($names, $directory, $format)` | `a.BulkExport(dir, names, format)` |
| `exportWithWatermark($path, $text, $format)` | `a.Save(path, avatar.WithWatermark(w))` with `w` from `avatar.NewWatermark(text)`; the watermark stays on the file |
| `exportSpriteSheet($variations, $path, $format)` | `avatar.SpriteSheet(avatars...)` for the image, or `store.CreateSpriteSheet` to store it. PHP applies variations to the same avatar and leaves the last variation's changes in place. Go does not change the supplied avatars. |
| `exportPNG($path, $options)` and the other format exports (protected in PHP) | `a.Save` with the matching extension |
| `estimateFileSizes()` | `a.EstimateFileSizes()` |
| `sanitizeFilename($name)` | `avatar.SanitizeFilename(name)` |
| `storeOptimized($name, $format)` | `store.Put(ctx, a, format)` |
| `batchStoreOptimized($names, $format)` | `store.PutBatch(ctx, names, format)` |
| `getCachedOrGenerate($name, $format)` | `store.CachedOrStore(ctx, a, format)` |
| `performCleanup()` | `store.Cleanup(ctx)` |
| `getStorageStatistics()` | `store.Stats(ctx)` |
| `getStorageMetrics()` | No counterpart: `store.Stats(ctx)` measures on every call |
| `generateContentHash()` | `a.ContentHash()` |

Stored and exported files have no timestamp in their names here, so the same avatar always maps to the
same file. The [README's differences](https://github.com/bowerbird-si/laravel-go-avatar#differences-from-php)
list every other change.
