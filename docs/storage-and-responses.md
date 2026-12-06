# Storage and HTTP responses

Store avatars on a disk, answer requests with an image, and keep the storage directory tidy.

All of this lives in the `laravelavatar` package and needs an application: each function takes the
context of the request, job or command that called it.

## Cached data URIs

`laravelavatar.Base64(ctx, a)` returns the avatar as a PNG data URI and keeps it in the application's
cache, under `<prefix><a.CacheKey()>`. A second call for the same avatar is a cache hit. A cache entry
that is not a PNG data URI counts as a miss and is replaced. With the cache disabled, every call
renders. See [Configuration](configuration.md) for the switch, the prefix and the lifetime.

## HTTP responses

```go
router.Get("/avatar.png", func(r *web.Request) *web.Response {
	a, err := laravelavatar.From(r.Context()).Create("Jane Doe")
	if err != nil {
		return web.Fail(err)
	}
	res, err := laravelavatar.NotModified(r, a, avatar.PNGFormat)
	if err != nil {
		return web.Fail(err)
	}
	return res
})
```

| Call | Effect |
| --- | --- |
| `laravelavatar.Response(ctx, name, format, opts...)` | Creates the avatar for the name, with options, and returns the response. |
| `laravelavatar.ResponseFor(ctx, a, format, opts...)` | The response for an avatar that exists. |
| `laravelavatar.NotModified(r, a, format, opts...)` | The same, or a 304 when the request's `If-None-Match` or `If-Modified-Since` says the client has it. |

A response carries `Content-Type`, `Cache-Control`, `Last-Modified` and `ETag`. The ETag is the quoted
SHA-256 of the body. By default `Cache-Control` is `private, no-store`, because an avatar can identify
a user. `laravelavatar.PublicCache(maxAge)` makes one response public for that long, as the PHP
package's HD responses are; `laravelavatar.WithPublicResponses(true)` makes every response public for
a year. Both send `Cache-Control: public` with a `max-age` and an `Expires` header.
`laravelavatar.LastModified(t)` fixes the date, and `laravelavatar.EncodeOptions(...)` adds
[encode options](output.md#encode-options).

## Storing files

`store := laravelavatar.Storage(ctx)` writes to the application's default disk, or to the disk named
with `AVATAR_STORAGE_DISK`. Every method returns what it wrote: a `Stored` holds the file's `Path` on
the disk, its public `URL` (empty when the disk has none), the avatar's `Hash` and its size in `Bytes`.

| Call | Writes |
| --- | --- |
| `store.Put(ctx, a, format, opts...)` | `<name>_<hash>.<ext>` in the storage directory. The same avatar always maps to the same file. |
| `store.PutBatch(ctx, names, format, opts...)` | One per name. A repeated name is stored once. |
| `store.CachedKey(ctx, a, format, size)` | `<hash>_<size>.<ext>` in the export directory, when the file is missing. Returns the path. |
| `store.CachedURL(ctx, a, format, size)` | The same, as a public URL. |
| `store.CachedOrStore(ctx, a, format, opts...)` | The avatar, and the location of its file in the cache for the URL lifetime, so a later call skips the disk. |
| `store.BatchExport(ctx, names, format, size, opts...)` | One `<hash>_<size>.<ext>` per name. |
| `store.ExportResponsive(ctx, a, format, opts...)` | One `<hash>_<size>.<ext>` per responsive size. Returns them by size name. |
| `store.ExportAllFormats(ctx, a, opts...)` | The avatar as PNG, JPEG and WebP. Returns them by format. |
| `store.CreateAndExport(ctx, name, format, opts...)` | The avatar and each responsive size, with metadata about it. |
| `store.BatchCreateAndExport(ctx, names, format, opts...)` | The same for many names. |
| `store.CreateSpriteSheet(ctx, name, variations, format)` | The variations side by side in one image. |

A size is one of the [responsive sizes](configuration.md#responsive-sizes); a size that is not one of
them changes nothing, as in PHP.

The name part of a stored file keeps letters, digits, `-` and `_` and replaces every other byte with
`_`, at most 100 of them, so `Jane Doe` becomes `Jane_Doe`. PHP adds the date to the name; here it is
left out, so an avatar stored today and tomorrow is one file.

`CachedOrStore` caches the file's location for seven days by default. A cached location whose file is
gone makes it store the avatar again.

## Cleanup and statistics

| Call | Effect |
| --- | --- |
| `store.CleanupAge(ctx, maxAge)` | Deletes the files older than maxAge. Returns their paths. |
| `store.Cleanup(ctx)` | Runs the three steps below, once at a time across the processes that share the cache. |
| `store.Stats(ctx)` | The number of files, their bytes, the count per format, the cap and the usage in percent. |
| `store.Optimize(ctx)` | A cleanup, with the statistics from before and after and what it saved. |

`Cleanup` removes, in this order:

1. files older than `AVATAR_MAX_AGE_DAYS`;
2. the largest files, until the directory holds at most 80% of `AVATAR_MAX_STORAGE_MB`;
3. duplicates by content, of which the oldest copy stays.

A cap of zero or less means no cap. While another cleanup is running, `Cleanup` returns
`laravelavatar.ErrCleanupInProgress`.

## Reports

| Call | Returns |
| --- | --- |
| `store.Info(ctx, a)` | The avatar's attributes and the package's configuration. |
| `store.API(ctx, a, format, size)` | A JSON payload with the avatar's URL, a blurred placeholder and a URL per responsive size, as PHP's `apiResponse` does. |
| `store.Health(ctx)` | `healthy`, `degraded` or `unhealthy`, one check per dependency, warnings and the statistics. |

`a.Placeholder(width, height)` returns the blurred placeholder alone, as a small PNG data URI.

In PHP, `toResponse`, `toPlaceholder`, the exports and `apiResponse` throw an `Error` with Intervention
Image 4. Here they work.
