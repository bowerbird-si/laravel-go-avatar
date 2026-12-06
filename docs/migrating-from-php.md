# Migrating from PHP

This page lists each laravolt/avatar call and its Go equivalent, for code that moves from PHP.

The `avatar` package holds the generator; `laravelavatar` holds what needs the framework: the cache,
the storage disk, HTTP responses and templates. Options replace PHP's fluent setters: a setter changes
the avatar in place, an option returns a copy.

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

In PHP a chain changes the avatar itself; in Go the receiver stays as it was.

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
| `Avatar::createHD($name)` | `laravelavatar.New(laravelavatar.WithHD(true))`, then `From(ctx).Create(name)` |

## HD responses and storage

These are methods of PHP's `HDAvatarResponse`, `HDAvatar`, `ImageExport` and `StorageOptimization`.
In Go, `store := laravelavatar.Storage(ctx)`.

| PHP | Go |
| --- | --- |
| `createHD($name)` | `From(ctx).Create(name)` with `WithHD(true)` |
| `setHDMode(false)` | `laravelavatar.WithHD(false)` |
| `setQuality('jpg', 80)` | `laravelavatar.WithQuality(80)` |
| `setResponsiveSize($name, $w, $h, $size)` | `laravelavatar.WithSizes(...)` |
| `export($format, $quality)` | `store.ExportAllFormats(ctx, a)`, or `store.CachedKey(ctx, a, format, size)` for one file |
| `exportMultiple($formats)` | `store.ExportAllFormats(ctx, a)` |
| `exportResponsive($format)` | `store.ExportResponsive(ctx, a, format)` |
| `getExportedFiles()` | No counterpart: every call returns the files it wrote |
| `toResponse($format)` | `laravelavatar.Response(ctx, name, format)` or `laravelavatar.NotModified(r, a, format)` |
| `getCachedUrl($format, $size)` | `store.CachedURL(ctx, a, format, size)`, or `store.CachedKey` for the path |
| `toPlaceholder($width, $height)` | `a.Placeholder(width, height)` |
| `batchExport($names, $format, $size)` | `store.BatchExport(ctx, names, format, size)` |
| `cleanup($maxAgeDays)` | `store.CleanupAge(ctx, maxAge)` |
| `getStorageStats()` | `store.Stats(ctx)` |
| `createAndExport($name, $format)` | `store.CreateAndExport(ctx, name, format)` |
| `batchCreateAndExport($names, $format)` | `store.BatchCreateAndExport(ctx, names, format)` |
| `exportAllFormats($name)` | `store.ExportAllFormats(ctx, a)` |
| `createSpriteSheet($name, $variations)` | `store.CreateSpriteSheet(ctx, name, variations, format)` |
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
| `exportResponsiveSizes($dir, $base, $sizes, $format)` | `a.ExportResponsive(dir, base, sizes, format)` |
| `bulkExport($dir, $names, $format)` | `a.BulkExport(dir, names, format)` |
| `exportWithWatermark($path, $text, $format)` | `a.Encode(format, avatar.WithWatermark(w))` with `avatar.NewWatermark(text)` |
| `exportSpriteSheet($variations, $path, $format)` | `avatar.SpriteSheet(avatars...)`, or `store.CreateSpriteSheet` |
| `exportPNG($path, $options)` and the other format exports | `a.Save` with the matching extension |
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
