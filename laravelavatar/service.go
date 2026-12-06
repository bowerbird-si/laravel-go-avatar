package laravelavatar

import (
	"context"
	"errors"
	"fmt"
	"html/template"

	"github.com/bowerbird-si/laravel-go-avatar"
	"go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/storage"
)

// service is what [Package.Register] installs: the base avatar, the resolved
// settings and the rasterization slots.
type service struct {
	base     avatar.Avatar
	settings settings
	slots    chan struct{}
}

func serviceOf(ctx context.Context) *service {
	return laravel.ServicesOf[*service](ctx)
}

// render runs a rasterization under the package's concurrency cap.
func (s *service) render(ctx context.Context, work func() error) error {
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.slots }()
	return work()
}

// cache returns the application's cache, or the named store. An unknown store
// name is an error rather than the framework's panic.
func (s *service) cache(ctx context.Context) (c *cache.Cache, err error) {
	if s.settings.cacheStore == "" {
		return cache.From(ctx), nil
	}
	defer func() { err = panicError(recover(), fmt.Sprintf("cache store %q", s.settings.cacheStore)) }()
	return cache.Use(s.settings.cacheStore).Resolve(ctx), nil
}

// disk returns the application's default disk, or the named one. An unknown
// disk name is an error rather than the framework's panic.
func (s *service) disk(ctx context.Context) (d *storage.Disk, err error) {
	defer func() {
		if p := recover(); p != nil {
			d, err = nil, panicError(p, fmt.Sprintf("storage disk %q", s.settings.disk))
		}
	}()
	d = storage.From(ctx)
	if s.settings.disk != "" {
		d = d.Disk(s.settings.disk)
	}
	return d, nil
}

func panicError(p any, what string) error {
	if p == nil {
		return nil
	}
	return fmt.Errorf("avatar: %s: %v", what, p)
}

// publicURL is a stored file's public URL, or "" when its disk has none.
func publicURL(ctx context.Context, disk *storage.Disk, path string) (string, error) {
	url, err := disk.URL(ctx, path)
	if errors.Is(err, errors.ErrUnsupported) {
		return "", nil
	}
	return url, err
}

// viewFuncs returns the template functions, bound to the request's context.
func viewFuncs(ctx context.Context) template.FuncMap {
	return template.FuncMap{
		"avatarSVG": func(first any, opts ...avatar.Option) (template.HTML, error) {
			a, err := avatarFor(ctx, first, opts)
			if err != nil {
				return "", err
			}
			svg, err := a.SafeSVG()
			if err != nil {
				return "", err
			}
			// SafeSVG escaped every attribute and the text, and allowed only
			// colors and font names from its allowlists.
			return template.HTML(svg), nil
		},
		"avatarBase64": func(first any, opts ...avatar.Option) (template.URL, error) {
			a, err := avatarFor(ctx, first, opts)
			if err != nil {
				return "", err
			}
			src, err := Base64(ctx, a)
			if err != nil {
				return "", err
			}
			return template.URL(src), nil
		},
		"avatarGravatar": func(first any, params ...map[string]string) (string, error) {
			a, err := avatarFor(ctx, first, nil)
			if err != nil {
				return "", err
			}
			if len(params) == 0 {
				return a.Gravatar(nil), nil
			}
			return a.Gravatar(params[0]), nil
		},
		// Options for the functions above, for use in templates.
		"avatarSize":         func(pixels int) avatar.Option { return avatar.Size(pixels) },
		"avatarDimension":    func(width, height int) avatar.Option { return avatar.Dimension(width, height) },
		"avatarShape":        func(shape string) avatar.Option { return avatar.WithShape(avatar.Shape(shape)) },
		"avatarTheme":        func(names ...string) avatar.Option { return avatar.Theme(names...) },
		"avatarChars":        func(n int) avatar.Option { return avatar.Chars(n) },
		"avatarBackground":   func(color string) avatar.Option { return avatar.Background(color) },
		"avatarForeground":   func(color string) avatar.Option { return avatar.Foreground(color) },
		"avatarFontFamily":   func(family string) avatar.Option { return avatar.FontFamily(family) },
		"avatarFontSize":     func(size float64) avatar.Option { return avatar.FontSize(size) },
		"avatarResponsive":   func(on bool) avatar.Option { return avatar.Responsive(on) },
		"avatarUppercase":    func(on bool) avatar.Option { return avatar.Uppercase(on) },
		"avatarASCII":        func(on bool) avatar.Option { return avatar.ASCII(on) },
		"avatarRTL":          func(on bool) avatar.Option { return avatar.RTL(on) },
		"avatarBorder":       func(size int, color string) avatar.Option { return avatar.Border(size, color, 0) },
		"avatarBorderRadius": func(radius int) avatar.Option { return avatar.BorderRadius(radius) },
	}
}

// avatarFor takes an avatar, or a name to create one for, and applies options.
func avatarFor(ctx context.Context, first any, opts []avatar.Option) (avatar.Avatar, error) {
	a, ok := first.(avatar.Avatar)
	if !ok {
		created, err := From(ctx).Create(fmt.Sprint(first))
		if err != nil {
			return avatar.Avatar{}, err
		}
		a = created
	}
	if len(opts) == 0 {
		return a, nil
	}
	return a.With(opts...)
}
