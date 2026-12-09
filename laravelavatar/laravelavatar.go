// Package laravelavatar integrates the avatar generator with Laravel for Go:
// application-wide settings, cached data URIs, HTTP responses, storage export
// and cleanup, and template functions.
//
// It follows the Laravel integration of laravolt/avatar 8.0.2: the service
// provider's config/config.php defaults, the base64 cache, the HD export and
// the storage cleanup.
package laravelavatar

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
	"go.laravel.com"
	"go.laravel.com/config"
)

// Defaults of the PHP configuration, as durations and bytes.
const (
	// DefaultCacheTTL is PHP's cache.duration default, 24 hours.
	DefaultCacheTTL = 24 * time.Hour
	// DefaultURLTTL is how long a stored file's location stays cached, the
	// seven days of StorageOptimization::getCachedOrGenerate.
	DefaultURLTTL = 7 * 24 * time.Hour
	// DefaultMaxBytes is PHP's storage.max_storage_mb default, 500 MB.
	DefaultMaxBytes int64 = 500 << 20
	// DefaultMaxAge is PHP's storage.max_age_days default, 30 days.
	DefaultMaxAge = 30 * 24 * time.Hour
	// DefaultCachePrefix is PHP's cache.key_prefix default.
	DefaultCachePrefix = "avatar_"
	// DefaultExportDirectory is PHP's export.path default.
	DefaultExportDirectory = "avatars"
	// DefaultStorageDirectory is PHP's storage.directory default.
	DefaultStorageDirectory = "avatars"
)

// settings are the package's resolved configuration.
type settings struct {
	avatarOpts []avatar.Option

	hd          bool
	hdWidth     int
	hdHeight    int
	hdFontSize  float64
	quality     map[avatar.Format]int
	sizes       []avatar.ResponsiveSize
	cacheStore  string
	cachePrefix string
	cacheTTL    time.Duration
	cacheOn     bool
	exportDir   string
	directory   string
	disk        string
	maxBytes    int64
	maxAge      time.Duration
	scanLimit   int
	urlTTL      time.Duration
	maxRender   int
	clock       func() time.Time
	public      bool
}

// settingsFromEnv reads the AVATAR_* variables with PHP's defaults.
func settingsFromEnv(env *config.Env) settings {
	return settings{
		hd:          env.Bool("AVATAR_HD_ENABLED", false),
		hdWidth:     env.Int("AVATAR_HD_WIDTH", 512),
		hdHeight:    env.Int("AVATAR_HD_HEIGHT", 512),
		hdFontSize:  env.Value("AVATAR_HD_FONT_SIZE", 192.0, parseFloat),
		quality:     map[avatar.Format]int{avatar.JPEGFormat: env.Int("AVATAR_HD_JPG_QUALITY", avatar.DefaultJPEGQuality)},
		sizes:       avatar.DefaultResponsiveSizes(),
		cacheOn:     env.Bool("AVATAR_CACHE_ENABLED", true),
		cachePrefix: env.String("AVATAR_CACHE_KEY_PREFIX", DefaultCachePrefix),
		cacheTTL:    time.Duration(env.Int("AVATAR_CACHE_DURATION", 86400)) * time.Second,
		cacheStore:  env.String("AVATAR_CACHE_STORE", ""),
		exportDir:   env.String("AVATAR_EXPORT_PATH", DefaultExportDirectory),
		directory:   env.String("AVATAR_STORAGE_DIRECTORY", DefaultStorageDirectory),
		disk:        env.String("AVATAR_STORAGE_DISK", ""),
		maxBytes:    int64(env.Int("AVATAR_MAX_STORAGE_MB", 500)) << 20,
		maxAge:      time.Duration(env.Int("AVATAR_MAX_AGE_DAYS", 30)) * 24 * time.Hour,
		urlTTL:      DefaultURLTTL,
		scanLimit:   env.Int("AVATAR_MAINTENANCE_SCAN_LIMIT", defaultMaintenanceScanLimit),
		maxRender:   runtime.GOMAXPROCS(0),
		clock:       time.Now,
	}
}

func parseFloat(s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 || v > avatar.MaxDimension {
		return 0, fmt.Errorf("%q is not a font size within (0, %d]", s, avatar.MaxDimension)
	}
	return v, nil
}

// validate checks the resolved settings against the application.
func (s *settings) validate(cfg *config.Config) error {
	var problems []error
	add := func(err error) {
		if err != nil {
			problems = append(problems, err)
		}
	}
	if s.scanLimit < 1 || s.scanLimit > maxMaintenanceScanLimit {
		add(fmt.Errorf("%w: AVATAR_MAINTENANCE_SCAN_LIMIT must be within 1..%d", avatar.ErrInvalidOption, maxMaintenanceScanLimit))
	}
	add(validDirectory(s.exportDir, "export directory"))
	add(validDirectory(s.directory, "storage directory"))
	if s.disk != "" {
		if _, ok := cfg.Filesystems.Disks[s.disk]; !ok {
			add(fmt.Errorf("%w: there is no storage disk named %q in config.Filesystems.Disks", avatar.ErrInvalidOption, s.disk))
		}
	}
	if s.cachePrefix == "" || len(s.cachePrefix) > 128 {
		add(fmt.Errorf("%w: cache key prefix %q must have 1..128 bytes", avatar.ErrInvalidOption, s.cachePrefix))
	}
	if s.maxAge < 0 {
		add(fmt.Errorf("%w: max age %v is negative; zero disables age cleanup", avatar.ErrInvalidOption, s.maxAge))
	}
	if s.urlTTL <= 0 {
		add(fmt.Errorf("%w: URL lifetime %v must be positive", avatar.ErrInvalidOption, s.urlTTL))
	}
	if s.maxRender < 1 || s.maxRender > 1024 {
		add(fmt.Errorf("%w: max concurrency %d must be within 1..1024", avatar.ErrInvalidOption, s.maxRender))
	}
	if s.clock == nil {
		s.clock = time.Now
	}
	add(s.validateHD())
	add(s.validateQuality())
	add(s.validateSizes())
	return errors.Join(problems...)
}

func (s *settings) validateHD() error {
	if !s.hd {
		return nil
	}
	_, err := avatar.New(avatar.Dimension(s.hdWidth, s.hdHeight), avatar.FontSize(s.hdFontSize))
	return err
}

func (s *settings) validateQuality() error {
	for format, quality := range s.quality {
		if format != avatar.JPEGFormat || quality < 1 || quality > 100 {
			return fmt.Errorf("%w: quality %d for format %s; JPEG with 1..100 is supported", avatar.ErrInvalidOption, quality, format)
		}
	}
	return nil
}

func (s *settings) validateSizes() error {
	if len(s.sizes) == 0 {
		return fmt.Errorf("%w: no responsive sizes", avatar.ErrInvalidOption)
	}
	if len(s.sizes) > avatar.MaxBatchSize {
		return fmt.Errorf("%w: %d responsive sizes, the limit is %d", avatar.ErrLimitExceeded, len(s.sizes), avatar.MaxBatchSize)
	}
	names := map[string]bool{}
	for i, size := range s.sizes {
		// A size name can come from a request, so it is not repeated in an error.
		if !avatar.ValidSizeName(size.Name) {
			return fmt.Errorf("%w: responsive size %d has a name that is not 1..64 letters, digits, '-' or '_'", avatar.ErrInvalidOption, i+1)
		}
		if names[size.Name] {
			return fmt.Errorf("%w: responsive size %d is named like an earlier one", avatar.ErrInvalidOption, i+1)
		}
		names[size.Name] = true
		// The size as it applies: a zero height is the width, and a zero font
		// size 37.5% of it.
		if _, err := (avatar.Avatar{}).Resize(size); err != nil {
			return fmt.Errorf("%w: responsive size %q: %w", avatar.ErrInvalidOption, size.Name, err)
		}
	}
	return nil
}

// Package installs the avatar generator in a Laravel for Go application. Its
// zero value uses PHP's config/config.php defaults plus the AVATAR_*
// environment variables. Pass it in laravel.Options.Packages.
type Package struct {
	opts []Option
}

// Option configures a [Package]; see the With* functions. An option always
// wins over the environment variable it replaces. Its error is reported by
// [Package.Register].
type Option func(*settings) error

// New creates the package with the given options.
func New(opts ...Option) *Package {
	return &Package{opts: opts}
}

// Register installs the package. Laravel may call it more than once for one
// Package value, so it builds fresh state each time.
func (p *Package) Register(app *laravel.Registrar) error {
	s := settingsFromEnv(app.Env())
	for _, opt := range p.opts {
		if opt == nil {
			return fmt.Errorf("%w: nil option", avatar.ErrInvalidOption)
		}
		if err := opt(&s); err != nil {
			return err
		}
	}
	if err := s.validate(app.Config()); err != nil {
		return err
	}

	opts := []avatar.Option{avatar.ConfigDefaults()}
	opts = append(opts, s.avatarOpts...)
	if s.hd {
		opts = append(opts, avatar.Dimension(s.hdWidth, s.hdHeight), avatar.FontSize(s.hdFontSize))
	}
	base, err := avatar.New(opts...)
	if err != nil {
		return err
	}
	s.avatarOpts = nil
	app.Services(&service{base: base, settings: s, slots: make(chan struct{}, s.maxRender)})
	app.ViewFuncs(viewFuncs)
	return nil
}

// From returns the application's base avatar. Create one for a name with
// [avatar.Avatar.Create]. Like laravel.ServicesOf, it panics when ctx carries
// no application or the package is not installed.
func From(ctx context.Context) avatar.Avatar {
	return serviceOf(ctx).base
}
