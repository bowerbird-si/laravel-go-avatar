package laravelavatar

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image/png"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-avatar"
)

func TestCachedOrStoreMissesLegacyWatermarkAlpha(t *testing.T) {
	ctx, disk := testApp(t)
	s := Storage(ctx)
	a, err := From(ctx).Create("Watermark upgrade")
	if err != nil {
		t.Fatal(err)
	}
	a, err = a.With(avatar.Size(128), avatar.Background("transparent"), avatar.BorderSize(0), avatar.Chars(0))
	if err != nil {
		t.Fatal(err)
	}
	wm, err := avatar.NewWatermark("H", avatar.WatermarkColor("#ffffff80"),
		avatar.WatermarkOpacity(0.3), avatar.WatermarkFontSize(32))
	if err != nil {
		t.Fatal(err)
	}
	// Reproduce the released v0.1.0 fingerprint independently. Its original
	// alpha multiplication rounds 0.3 × 128 to 38. Render that old alpha
	// explicitly to populate the old disk key with a valid stale PNG.
	h := sha256.New()
	for _, field := range []string{"w", "90", strconv.Itoa(int(png.DefaultCompression)), "H",
		string(avatar.BottomRight), "#ffffff80", strconv.FormatUint(math.Float64bits(0.3), 16),
		strconv.FormatUint(math.Float64bits(32), 16), "-1"} {
		fmt.Fprintf(h, "%d:%s", len(field), field)
	}
	oldFingerprint := hex.EncodeToString(h.Sum(nil))[:32]
	sum := sha256.Sum256([]byte(a.ContentHash() + "|" + avatar.PNGFormat.String() + "|" + oldFingerprint))
	oldPath := "avatars/" + storageName(a.Name()) + "_" + hex.EncodeToString(sum[:])[:16] + ".png"
	legacy, err := avatar.NewWatermark("H", avatar.WatermarkOpacity(38.0/255), avatar.WatermarkFontSize(32))
	if err != nil {
		t.Fatal(err)
	}
	oldData, err := a.Encode(avatar.PNGFormat, avatar.WithWatermark(legacy))
	if err != nil {
		t.Fatal(err)
	}
	if got := peakPNGAlpha(t, oldData); got != 38 {
		t.Fatalf("seed PNG peak alpha = %d, want 38", got)
	}
	if err := disk.Put(ctx, oldPath, oldData); err != nil {
		t.Fatal(err)
	}
	c, err := s.svc.cache(ctx)
	if err != nil {
		t.Fatal(err)
	}
	oldCacheKey := "avatar_url_" + s.locationKey(oldPath)
	if err := c.Put(ctx, oldCacheKey, oldPath, time.Hour); err != nil {
		t.Fatal(err)
	}

	st, err := s.CachedOrStore(ctx, a, avatar.PNGFormat, avatar.WithWatermark(wm))
	if err != nil || st.Path == oldPath || st.Path == "" {
		t.Fatalf("upgraded CachedOrStore = %+v, %v; want a fresh key different from %q", st, err, oldPath)
	}
	raw, err := disk.Get(ctx, st.Path)
	if err != nil {
		t.Fatal(err)
	}
	if got := peakPNGAlpha(t, raw); got != 77 {
		t.Errorf("fresh PNG peak alpha = %d, want 77", got)
	}
	if key := "avatar_url_" + s.locationKey(st.Path); key == oldCacheKey {
		t.Error("fresh and stale PNGs use the same cache entry")
	} else if cached, ok, err := c.Get[string](ctx, key); err != nil || !ok || cached != st.Path {
		t.Errorf("new cache entry = %q, found %t, %v", cached, ok, err)
	}
	if rawOld, err := disk.Get(ctx, oldPath); err != nil || !bytes.Equal(rawOld, oldData) {
		t.Errorf("upgraded write changed the old disk entry: %v", err)
	}
}

func peakPNGAlpha(t *testing.T, data []byte) uint32 {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var alpha uint32
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			alpha = max(alpha, a>>8)
		}
	}
	return alpha
}
