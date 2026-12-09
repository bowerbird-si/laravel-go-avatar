# Storage and HTTP responses

Store avatars on a disk, answer requests with an image, and keep the storage directory tidy.

All of this lives in the `laravelavatar` package and needs an application: each function takes the
context of the request, job or command that called it.

## Cached data URIs

`laravelavatar.Base64(ctx, a)` returns the avatar as a PNG data URI and keeps it in the application's
cache, under `<prefix><a.CacheKey()>`. A second call for the same avatar is a cache hit. A cache entry
that is not a data URI of a whole PNG of a bounded size counts as a miss and is replaced. With the
cache disabled, every call renders. See [Configuration](configuration.md) for the switch, the prefix
and the lifetime.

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
| `laravelavatar.NotModified(r, a, format, opts...)` | The same, or a 304 for a GET or HEAD request that carries the response's ETag in `If-None-Match` (weak comparison, or `*`), or without that header, an `If-Modified-Since` that is not older than `Last-Modified`. |

A response carries `Content-Type`, `Cache-Control`, `Last-Modified` and `ETag`. The ETag is the quoted
SHA-256 of the body. By default `Cache-Control` is `private, no-store`, because an avatar can identify
a user. `laravelavatar.PublicCache(maxAge)` makes one response public for that long, as the PHP
package's HD responses are; `laravelavatar.WithPublicResponses(true)` makes every response public for
a year. Both send `Cache-Control: public` with a `max-age` and an `Expires` header, counted from the
time the response is sent. `laravelavatar.LastModified(t)` sets the avatar's date, and
`laravelavatar.EncodeOptions(...)` adds [encode options](output.md#encode-options) after the package's
JPEG quality. PHP's HD response differs: it sends public caching by default and an md5 ETag.

## Storing files

`store := laravelavatar.Storage(ctx)` writes to the application's default disk, or to the disk named
with `AVATAR_STORAGE_DISK`. Every method returns what it wrote: a `Stored` holds the file's `Path` on
the disk, its public `URL` (empty when the disk has none), the avatar's `Hash` and its size in `Bytes`.

A file's name comes from a file id: sixteen hex characters derived from everything the avatar renders
and from the encode options. Two requests with one file id get one file; any other difference, such as
the initials length, the responsive flag or another JPEG quality, gives another file.

| Call | Writes |
| --- | --- |
| `store.Put(ctx, a, format, opts...)` | `<name>_<file id>.<ext>` in the storage directory. |
| `store.PutBatch(ctx, names, format, opts...)` | One per name. A repeated name is stored once. |
| `store.CachedKey(ctx, a, format, size)` | `<file id>_<size>.<ext>` in the export directory, when the file is missing. Returns the path. |
| `store.CachedURL(ctx, a, format, size)` | The same, as a public URL. |
| `store.CachedOrStore(ctx, a, format, opts...)` | The avatar in the storage directory, and the location of its file in the cache. |
| `store.BatchExport(ctx, names, format, size, opts...)` | One `<file id>_<size>.<ext>` per name. |
| `store.ExportResponsive(ctx, a, format, opts...)` | One `<file id>_<size>.<ext>` per responsive size. Returns them by size name. |
| `store.ExportAllFormats(ctx, a, opts...)` | The avatar as PNG, JPEG and WebP. Returns them by format. |
| `store.CreateAndExport(ctx, name, format, opts...)` | The avatar and each responsive size, with metadata about it. |
| `store.BatchCreateAndExport(ctx, names, format, opts...)` | The same for many names. |
| `store.CreateSpriteSheet(ctx, name, variations, format)` | The variations side by side in one image. Returns a `Stored` result with its path and, on a public disk, its URL. |

A size is one of the [responsive sizes](configuration.md#responsive-sizes). A size that is not one of
them changes nothing, as in PHP; a size name that could not be part of a file name is an error.
`CachedKey` and `CachedURL` check the request before an existing file can answer it: an unsupported
format, or an avatar whose SVG fails its safety check, is an error.

Every call creates or places everything it can before the first file, and returns the files it wrote
together with an error that stops it midway. The cap is enforced once for all the files of a call:
when the storage directory is over it after the write, a cleanup runs, and a file of that call which
it removes is an error that wraps `avatar.ErrLimitExceeded`, so a result without an error names a
file that is on the disk. Exports count for the cap when the export directory overlaps the storage
directory, as both are `avatars` by default.

The name part of a stored file keeps letters, digits, `-` and `_` and replaces every other byte with
`_`, at most 100 of them, so `Jane Doe` becomes `Jane_Doe`. PHP adds the date to the name; here it is
left out, so an avatar stored today and tomorrow is one file.

`CachedOrStore` keeps the location for seven days by default. A hit checks that the file exists and
reads its size, and resolves the URL for the request. The location can only name the file this very
request would store; a cached location whose file is gone makes it store the avatar again.

A stored SVG is read back before `CachedKey`, `CachedURL` or `CachedOrStore` answers it, and must hold
the avatar's own safe markup, after the checks a write gets; one that does not is an error that wraps
`avatar.ErrUnsafeSVG`. Raster files are not read back. Your application must protect the disk and
its directories from other writers. The SVG check cannot prevent a replacement between validation
and serving.

## Cleanup and statistics

| Call | Effect |
| --- | --- |
| `store.CleanupAge(ctx, maxAge)` | Deletes the export directory's files older than maxAge. Returns their paths. |
| `store.Cleanup(ctx)` | Runs the three steps below on the storage directory, once at a time across the processes that share the cache. |
| `store.Stats(ctx)` | The number of files, their bytes, the count per format, the cap and the usage in percent. |
| `store.Optimize(ctx)` | A cleanup, with the statistics from before and after and what it saved. |

`Cleanup` removes, in this order:

1. files older than `AVATAR_MAX_AGE_DAYS`;
2. the largest files, but only once the directory holds more than `AVATAR_MAX_STORAGE_MB`, until it
   holds at most 80% of it;
3. duplicates by content, of which the oldest copy stays; of two with one modification time, the
   first in path order.

A cap of zero or less means no cap. `Cleanup` and `CleanupAge` take the same lock in the cache store;
while another cleanup holds it, they return `laravelavatar.ErrCleanupInProgress`. The lock lasts ten
minutes and is not renewed.

`Cleanup`, `CleanupAge` and `Stats` see only files with a name this package gives its own files; any
other file in the directory is left alone and not counted. Give the package dedicated directories
that nothing else writes to. Cleanup deletes by age, size and duplicate contents among files it
recognizes as its own. A max age of zero or less removes nothing.

Maintenance scans are unbounded by default. In production, set a positive budget with
`WithMaintenanceScanLimit` or `AVATAR_MAINTENANCE_SCAN_LIMIT`. Start with 4096 if it fits your
directory. Set the limit to zero to leave scans unbounded.

A budget of N covers N listed entries, including ignored ones, plus one lookahead to tell whether
the listing is complete. There is at most one stat call per inspected entry. `Cleanup` reuses
that scan for all three steps, and `Stats` accumulates totals without sorting. If the budget runs
out, maintenance returns an error wrapping `avatar.ErrLimitExceeded` without deleting files or
reporting partial totals. Raise the limit or prune the directory before retrying. The limit
applies to entries yielded to the package. A storage driver can buffer its own listing first,
as Laravel for Go's local disk does per directory.

Writes still measure quota with a streaming sum. With both a byte cap and a scan budget, capped
writes share the cleanup lock and can return `laravelavatar.ErrCleanupInProgress` before writing.
If a post-write cleanup exceeds the scan budget, the store attempts to roll back only keys that
the operation created in the capped directory. Cached files and pre-existing exports are not
rollback candidates. Rollback stops if the writer cannot confirm that it still owns the lease,
and the maintenance check uses a fresh lock if the write lease is already stale. Use the same
settings and a cache that supports shared locks for every process writing to the directory.

## Reports

| Call | Returns |
| --- | --- |
| `store.Info(ctx, a)` | The avatar's attributes and the package's configuration. |
| `store.API(ctx, a, format, size)` | A JSON payload with the avatar's URL, a blurred placeholder and a URL per responsive size, as PHP's `apiResponse` does. An error that wraps `avatar.ErrLimitExceeded` when the cap took a file the payload would name. |
| `store.Health(ctx)` | `healthy`, `degraded` or `unhealthy`, one check per dependency, warnings and the statistics. |

`a.Placeholder(width, height)` returns the blurred placeholder alone, as a PNG data URI.

In PHP, `toResponse`, `toPlaceholder`, the exports and `apiResponse` throw an `Error` with Intervention
Image 4. Here they work.
