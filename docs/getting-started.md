# Getting started

Install the package, render a first avatar with and without Laravel for Go, and add one to a template.

## Install

```sh
go get github.com/bowerbird-si/laravel-go-avatar@v0.3.0
```

Requires Go 1.27 or newer and `go.laravel.com` v0.3.0.

The module has two packages:

| Package | What it is for |
| --- | --- |
| `github.com/bowerbird-si/laravel-go-avatar` | The generator. It needs no framework: it creates an avatar, styles it and renders it. |
| `github.com/bowerbird-si/laravel-go-avatar/laravelavatar` | The Laravel for Go integration: settings, the base64 cache, storage, HTTP responses and template helpers. |

## Without a framework

```go
base, err := avatar.New(avatar.ConfigDefaults())
if err != nil {
	log.Fatal(err)
}
a, err := base.Create("Jane Doe")
if err != nil {
	log.Fatal(err)
}

fmt.Println(a.SVG())

png, err := a.Base64() // a PNG as a data URI, for an <img src>
if err != nil {
	log.Fatal(err)
}
fmt.Println(png[:22] + "...")
```

`New` builds the base avatar and `Create` returns the avatar for one name. Every call returns a copy,
so one base avatar can be shared between goroutines and used for every name in an application.

`avatar.ConfigDefaults()` applies the defaults of the PHP package's configuration: its four themes with
`colorful` selected, and a border in the background color. Without it, `New` uses the defaults of a bare
`new Avatar` in PHP: a gray background and a white border.

The same calls run in CI as the module's `Example` function.

## In a Laravel for Go application

Add the package where the application lists its packages:

```go
Packages: []laravel.Package{
	laravelavatar.New(),
},
```

The package reads its settings from the `AVATAR_*` environment variables
(see [Configuration](configuration.md)) and registers the avatar as a service.

A handler creates the avatar for a name and lets the package build the response:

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

`NotModified` answers a request whose `If-None-Match` header carries the response's ETag with a 304.
[Storage and HTTP responses](storage-and-responses.md) shows how to render one name per request.

`laravelavatar.Base64(ctx, a)` returns the same data URI as `a.Base64()`, and keeps it in the
application's cache for a day.

## In a template

```html
{{ avatarSVG "Jane Doe" (avatarSize 64) (avatarShape "square") }}
<img src="{{ avatarBase64 "Jane Doe" (avatarDimension 64 64) }}" alt="Jane Doe">
<a href="{{ avatarGravatar "Jane Doe" }}">Profile picture</a>
```

Each helper takes a name or an `avatar.Avatar` first. `avatarSVG` and `avatarBase64` then take options,
written as nested calls: `(avatarSize 64)`. `avatarSVG` returns the markup only after a
[safety check](output.md#safe-svg).

## Where to go from here

- [Styling](styling.md) for every option and theme.
- [Output and SVG safety](output.md) for the formats, data URIs and Gravatar.
- [Storage and HTTP responses](storage-and-responses.md) to store files, answer requests and clean up.
