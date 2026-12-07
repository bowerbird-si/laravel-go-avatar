package avatar_test

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/bowerbird-si/laravel-go-avatar"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	base, err := avatar.New(avatar.ConfigDefaults())
	if err != nil {
		log.Fatal(err)
	}
	a, err := base.Create("Jane Doe")
	if err != nil {
		log.Fatal(err)
	}

	// The same SVG as PHP's Avatar::toSvg().
	fmt.Println(a.SVG())

	// A PNG as a data URI, for an <img src>.
	png, err := a.Base64()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(png[:22] + "...")
	// Output:
	// <svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" viewBox="0 0 100 100"><circle cx="50" cy="50" r="49.5" stroke="#3F51B5" stroke-width="1" fill="#3F51B5" /><text font-size="48" fill="#FFFFFF" x="50%" y="50%" dy=".1em" style="line-height:1" alignment-baseline="middle" text-anchor="middle" dominant-baseline="central">JD</text></svg>
	// data:image/png;base64,...
}

// A styled avatar: every option returns a copy.
func ExampleAvatar_With() {
	a, err := avatar.New(avatar.ConfigDefaults())
	if err != nil {
		log.Fatal(err)
	}
	small, err := a.Create("Jane Doe")
	if err != nil {
		log.Fatal(err)
	}
	small, err = small.With(
		avatar.Dimension(64, 64),
		avatar.FontSize(24),
		avatar.WithShape(avatar.Square),
		avatar.Background("#2196F3"),
		avatar.Border(0, "foreground", 8),
	)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(small.SVG())
	// Output:
	// <svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64"><rect x="0" y="0" width="64" height="64" stroke="#FFFFFF" stroke-width="0" rx="8" fill="#2196F3" /><text font-size="24" fill="#FFFFFF" x="50%" y="50%" dy=".1em" style="line-height:1" alignment-baseline="middle" text-anchor="middle" dominant-baseline="central">JD</text></svg>
}

// One base avatar serves every name, and can be shared between goroutines.
func ExampleAvatar_BulkExport() {
	base, err := avatar.New(avatar.ConfigDefaults())
	if err != nil {
		log.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "avatars")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)

	files, err := base.BulkExport(dir, []string{"Jane Doe", "John Doe"}, avatar.PNGFormat)
	if err != nil {
		log.Fatal(err)
	}
	// Every file is <name>_<content hash>.<ext>.
	for i, name := range []string{"Jane Doe", "John Doe"} {
		a, err := base.Create(name)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(filepath.Base(files[i].Path) == avatar.SanitizeFilename(name)+"_"+a.ContentHash()+".png")
	}
	// Output:
	// true
	// true
}

// Files for a retina display: one per responsive size.
func ExampleAvatar_ExportResponsive() {
	base, err := avatar.New(avatar.ConfigDefaults())
	if err != nil {
		log.Fatal(err)
	}
	a, err := base.Create("Jane Doe")
	if err != nil {
		log.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "avatars")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)

	sizes := []avatar.ResponsiveSize{
		{Name: "small", Width: 64, Height: 64, FontSize: 24},
		{Name: "medium", Width: 128, Height: 128, FontSize: 48},
	}
	files, err := a.ExportResponsive(dir, "jane-doe", sizes, avatar.PNGFormat)
	if err != nil {
		log.Fatal(err)
	}
	for _, file := range files {
		fmt.Println(file.Name, filepath.Base(file.Path))
	}
	// Output:
	// small jane-doe_small.png
	// medium jane-doe_medium.png
}

// The same avatar in three formats.
func ExampleAvatar_ExportFormats() {
	base, err := avatar.New(avatar.ConfigDefaults())
	if err != nil {
		log.Fatal(err)
	}
	a, err := base.Create("Jane Doe")
	if err != nil {
		log.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "avatars")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)

	files, err := a.ExportFormats(dir, "jane-doe", []avatar.Format{avatar.PNGFormat, avatar.JPEGFormat, avatar.WebPFormat})
	if err != nil {
		log.Fatal(err)
	}
	for _, file := range files {
		fmt.Println(file.Name, filepath.Base(file.Path))
	}
	// Output:
	// png jane-doe.png
	// jpg jane-doe.jpg
	// webp jane-doe.webp
}

// A watermark over the image, as PHP's ImageExport::exportWithWatermark means to do.
func ExampleWithWatermark() {
	base, err := avatar.New(avatar.ConfigDefaults())
	if err != nil {
		log.Fatal(err)
	}
	a, err := base.Create("Jane Doe")
	if err != nil {
		log.Fatal(err)
	}
	watermark, err := avatar.NewWatermark("2026", avatar.WatermarkPosition(avatar.BottomRight))
	if err != nil {
		log.Fatal(err)
	}
	png, err := a.Encode(avatar.PNGFormat, avatar.WithWatermark(watermark))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(png) > 0)
	// Output:
	// true
}

// A fallback image for users without one, from Gravatar.
func ExampleAvatar_Gravatar() {
	base, err := avatar.New(avatar.ConfigDefaults())
	if err != nil {
		log.Fatal(err)
	}
	a, err := base.Create("jane.doe@example.com")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(a.Gravatar(map[string]string{"d": "identicon"}))
	// Output:
	// https://www.gravatar.com/avatar/86e0b9e56c17cc4d12387e1949b85053fbe73bc3ce5a1188713a9d300cc6133d?d=identicon&s=100
}
