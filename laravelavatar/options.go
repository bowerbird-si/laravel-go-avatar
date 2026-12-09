package laravelavatar

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
)

// WithAvatar applies avatar options to the base avatar every avatar starts
// from, after config/config.php's defaults: a custom generator with
// [avatar.Generator], other pools with [avatar.Backgrounds], and so on.
func WithAvatar(opts ...avatar.Option) Option {
	return func(s *settings) error {
		for _, opt := range opts {
			if opt == nil {
				return fmt.Errorf("%w: nil avatar option", avatar.ErrInvalidOption)
			}
		}
		s.avatarOpts = append(s.avatarOpts, opts...)
		return nil
	}
}

// WithHD applies the HD dimensions of config/config-hd.php: 512x512 with font
// size 192, or the AVATAR_HD_WIDTH, AVATAR_HD_HEIGHT and AVATAR_HD_FONT_SIZE
// values. It replaces AVATAR_HD_ENABLED, which is off by default here: the
// provider's avatar is the plain one.
func WithHD(enabled bool) Option {
	return func(s *settings) error {
		s.hd = enabled
		return nil
	}
}

// WithHDSize sets the HD dimensions and font size, replacing AVATAR_HD_WIDTH,
// AVATAR_HD_HEIGHT and AVATAR_HD_FONT_SIZE.
func WithHDSize(width, height int, fontSize float64) Option {
	return func(s *settings) error {
		s.hdWidth, s.hdHeight, s.hdFontSize = width, height, fontSize
		return nil
	}
}

// WithQuality sets the JPEG quality of stored and exported files, replacing
// AVATAR_HD_JPG_QUALITY (default 90). PNG and WebP files are always lossless
// in this package, so their PHP quality settings have no counterpart.
func WithQuality(quality int) Option {
	return func(s *settings) error {
		s.quality[avatar.JPEGFormat] = quality
		return nil
	}
}

// WithSizes replaces the responsive sizes, PHP's responsive_sizes, that
// [Store.BatchExport] and [Store.ExportResponsive] name. The list is copied and
// may hold at most [avatar.MaxBatchSize] sizes.
func WithSizes(sizes ...avatar.ResponsiveSize) Option {
	return func(s *settings) error {
		if len(sizes) > avatar.MaxBatchSize {
			return fmt.Errorf("%w: %d responsive sizes, the limit is %d", avatar.ErrLimitExceeded, len(sizes), avatar.MaxBatchSize)
		}
		s.sizes = slices.Clone(sizes)
		return nil
	}
}

// WithCache sets the base64 cache: enabled or not, the key prefix and the
// lifetime, PHP's cache config. A lifetime of zero or less never stores; PHP
// keeps its entries 24 hours by default. It replaces AVATAR_CACHE_ENABLED,
// AVATAR_CACHE_KEY_PREFIX and AVATAR_CACHE_DURATION.
func WithCache(enabled bool, prefix string, ttl time.Duration) Option {
	return func(s *settings) error {
		s.cacheOn, s.cachePrefix, s.cacheTTL = enabled, prefix, ttl
		return nil
	}
}

// WithCacheStore names the cache store to use, replacing AVATAR_CACHE_STORE.
// The default is the application's store.
func WithCacheStore(name string) Option {
	return func(s *settings) error {
		s.cacheStore = name
		return nil
	}
}

// WithExportDirectory sets where HD exports go, PHP's export.path. It replaces
// AVATAR_EXPORT_PATH.
func WithExportDirectory(directory string) Option {
	return func(s *settings) error {
		s.exportDir = directory
		return nil
	}
}

// WithStorageDirectory sets the directory of optimized storage and its
// cleanup, PHP's storage.directory. It replaces AVATAR_STORAGE_DIRECTORY.
func WithStorageDirectory(directory string) Option {
	return func(s *settings) error {
		s.directory = directory
		return nil
	}
}

// WithDisk names the storage disk, PHP's storage.disk. The default is the
// application's disk. It replaces AVATAR_STORAGE_DISK.
func WithDisk(name string) Option {
	return func(s *settings) error {
		s.disk = name
		return nil
	}
}

// WithMaxBytes caps the bytes the storage directory may hold, PHP's
// storage.max_storage_mb: zero or less means no cap. The default is 500 MB.
// It replaces AVATAR_MAX_STORAGE_MB.
func WithMaxBytes(limit int64) Option {
	return func(s *settings) error {
		s.maxBytes = limit
		return nil
	}
}

// WithMaintenanceScanLimit sets how many entries a maintenance scan inspects.
// Zero leaves scans unbounded, as in PHP, which has no scan-limit setting.
// A negative limit is invalid.
// For example, WithMaintenanceScanLimit(4096) bounds scans to 4096 entries.
func WithMaintenanceScanLimit(limit int) Option {
	return func(s *settings) error {
		s.scanLimit = limit
		return nil
	}
}

// WithMaxAge sets how long a stored file may stay before cleanup removes it,
// PHP's storage.max_age_days. The default is 30 days; zero disables age
// cleanup. It replaces AVATAR_MAX_AGE_DAYS.
func WithMaxAge(age time.Duration) Option {
	return func(s *settings) error {
		s.maxAge = age
		return nil
	}
}

// WithURLTTL sets how long the location of a stored file stays cached before
// [Store.CachedOrStore] looks at the disk again. The default is seven days.
func WithURLTTL(ttl time.Duration) Option {
	return func(s *settings) error {
		s.urlTTL = ttl
		return nil
	}
}

// WithMaxConcurrency caps how many avatars the application rasterizes at
// once: cache misses, responses and exports alike. The default is GOMAXPROCS.
func WithMaxConcurrency(n int) Option {
	return func(s *settings) error {
		s.maxRender = n
		return nil
	}
}

// WithClock sets the time used for HTTP dates and reports; tests use it.
func WithClock(now func() time.Time) Option {
	return func(s *settings) error {
		s.clock = now
		return nil
	}
}

// WithPublicResponses makes avatar HTTP responses cacheable by shared caches
// and CDNs for a year, PHP's Cache-Control. By default they are private and
// not stored, because an avatar can identify a user.
func WithPublicResponses(public bool) Option {
	return func(s *settings) error {
		s.public = public
		return nil
	}
}

// validDirectory requires a relative path that stays inside its disk: cleanup
// follows a storage prefix, and an empty or absolute one would let it touch
// the whole disk.
func validDirectory(value, role string) error {
	invalid := fmt.Errorf("%w: %s %q must be a relative path without empty, . or .. segments", avatar.ErrInvalidOption, role, value)
	if value == "" || strings.HasPrefix(value, "/") || strings.Contains(value, "\\") {
		return invalid
	}
	for i := 0; i < len(value); i++ {
		if c := value[i]; c < 0x20 || c == 0x7f {
			return fmt.Errorf("%w: %s %q has a control byte", avatar.ErrInvalidOption, role, value)
		}
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || part == "." || part == ".." {
			return invalid
		}
	}
	return nil
}
