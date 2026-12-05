package app

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"jinx-desktop/client"

	"github.com/egoist/mygo/ui"
)

func saveShot(t *testing.T, tt *ui.Tester, dir, name string) {
	t.Helper()
	tt.Frame()
	img := tt.Image()
	if img == nil || img.Bounds().Empty() {
		t.Fatalf("empty image for %s", name)
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
}

func newCaptureTester(store *Store, dark bool) *ui.Tester {
	tt := ui.NewTesterWith(store.View, 1380, 900, ui.TesterOptions{Dark: dark})
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 38})
	tt.SetVibrancy(true)
	tt.Frame()
	return tt
}

// TestVisualCapture renders key Light and Dark screens to JINX_SHOT_DIR for visual audit.
func TestVisualCapture(t *testing.T) {
	baseDir := os.Getenv("JINX_SHOT_DIR")
	if baseDir == "" {
		t.Skip("JINX_SHOT_DIR not set")
	}

	profiles := []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	}

	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			outDir := filepath.Join(baseDir, prof.name)
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", outDir, err)
			}

			// 3. overview-skeleton.png (fresh store before LoadAll)
			skelStore := NewStore(client.NewMockClient("full"), false)
			skelTT := newCaptureTester(skelStore, prof.dark)
			skelTT.Advance(200 * time.Millisecond)
			saveShot(t, skelTT, outDir, "overview-skeleton.png")

			// Full loaded store for remaining 9 captures
			store := NewStore(client.NewMockClient("full"), false)
			store.LoadAll(context.Background())
			tt := newCaptureTester(store, prof.dark)

			// 1. overview.png
			saveShot(t, tt, outDir, "overview.png")

			// 2. overview-collapsed.png
			clickMust(t, tt, "收起侧边栏")
			tt.Advance(350 * time.Millisecond)
			saveShot(t, tt, outDir, "overview-collapsed.png")

			// Restore sidebar for remaining views
			clickMust(t, tt, "展开侧边栏")
			tt.Advance(350 * time.Millisecond)

			// 4. feed.png
			clickMust(t, tt, "互动明细")
			tt.Advance(150 * time.Millisecond)
			saveShot(t, tt, outDir, "feed.png")

			// 5. feed-drawer.png
			if store.MonitorFeed == nil || len(store.MonitorFeed.Items) == 0 {
				t.Fatalf("expected feed items in mock scenario")
			}
			store.OpenFeedItemDrawer(nil, store.MonitorFeed.Items[0])
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			saveShot(t, tt, outDir, "feed-drawer.png")
			store.FeedDrawerOpen = false
			tt.Frame()

			// 6. targets.png (B站视频)
			clickMust(t, tt, "监控管理")
			clickMust(t, tt, "B站视频")
			tt.Advance(150 * time.Millisecond)
			saveShot(t, tt, outDir, "targets.png")

			// 7. targets-drawer.png
			biliTarget, ok := store.findMonitorTarget("bilibili:BV1example0001")
			if !ok {
				t.Fatalf("expected bilibili:BV1example0001 target")
			}
			store.OpenTargetDrawer(biliTarget)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			saveShot(t, tt, outDir, "targets-drawer.png")
			store.TargetDrawerOpen = false
			tt.Frame()

			// 8. targets-live-modal.png
			clickMust(t, tt, "切为正式发信 MacOS 效率工具深度评测")
			tt.Advance(200 * time.Millisecond)
			saveShot(t, tt, outDir, "targets-live-modal.png")
			store.LiveConfirmOpen = false
			store.LiveConfirmChecked = false
			store.LiveConfirmPlan = nil
			tt.Frame()

			// 9. settings.png
			clickMust(t, tt, "系统与设置")
			tt.Advance(150 * time.Millisecond)
			saveShot(t, tt, outDir, "settings.png")

			// 10. settings-advanced.png
			clickMust(t, tt, "展开高级设置")
			tt.Advance(200 * time.Millisecond)
			saveShot(t, tt, outDir, "settings-advanced.png")
		})
	}
}
