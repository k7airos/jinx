package app

import (
	"context"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"jinx-desktop/client"
	"jinx-desktop/theme"

	"github.com/egoist/mygo/ui"
)

func auditRelativeLuminance(c ui.Color) float64 {
	ch := func(v uint8) float64 {
		s := float64(v) / 255.0
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
}

func auditContrastRatio(a, b ui.Color) float64 {
	l1 := auditRelativeLuminance(a)
	l2 := auditRelativeLuminance(b)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func colorDeltaMax(a color.RGBA, b ui.Color) int {
	dr := int(a.R) - int(b.R)
	if dr < 0 {
		dr = -dr
	}
	dg := int(a.G) - int(b.G)
	if dg < 0 {
		dg = -dg
	}
	db := int(a.B) - int(b.B)
	if db < 0 {
		db = -db
	}
	m := dr
	if dg > m {
		m = dg
	}
	if db > m {
		m = db
	}
	return m
}

func rgbaDeltaMax(a, b color.RGBA) int {
	dr := int(a.R) - int(b.R)
	if dr < 0 {
		dr = -dr
	}
	dg := int(a.G) - int(b.G)
	if dg < 0 {
		dg = -dg
	}
	db := int(a.B) - int(b.B)
	if db < 0 {
		db = -db
	}
	m := dr
	if dg > m {
		m = dg
	}
	if db > m {
		m = db
	}
	return m
}

// rectMatchRatio returns the fraction of interior pixels in r within tol of target.
func rectMatchRatio(img *image.RGBA, r ui.Rect, target ui.Color, tol int) float64 {
	b := img.Bounds()
	x0 := int(r.X) + 2
	y0 := int(r.Y) + 2
	x1 := int(r.X+r.W) - 2
	y1 := int(r.Y+r.H) - 2
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	total := 0
	matched := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			total++
			if colorDeltaMax(img.RGBAAt(x, y), target) <= tol {
				matched++
			}
		}
	}
	if total == 0 {
		return 0
	}
	return float64(matched) / float64(total)
}

// sampleButtonFill samples the top interior strip of a button rect to capture
// its background fill color without hitting centered label text.
func sampleButtonFill(img *image.RGBA, r ui.Rect) color.RGBA {
	b := img.Bounds()
	x := int(r.X + r.W/2)
	y := int(r.Y) + 3
	if x < b.Min.X {
		x = b.Min.X
	}
	if x >= b.Max.X {
		x = b.Max.X - 1
	}
	if y < b.Min.Y {
		y = b.Min.Y
	}
	if y >= b.Max.Y {
		y = b.Max.Y - 1
	}
	return img.RGBAAt(x, y)
}

// TestDesignAuditMG01TokensPixelsAndContrast verifies Light & Dark canvas
// corner pixels, brand-purple primary button pixels (replacing legacy sky blue),
// and AccentText WCAG AA (>= 4.5:1) contrast.
func TestDesignAuditMG01TokensPixelsAndContrast(t *testing.T) {
	legacySkyLight := ui.Hex("#0284C7")
	legacySkyDark := ui.Hex("#38BDF8")

	profiles := []struct {
		name       string
		dark       bool
		wantCanvas ui.Color
		wantAccent ui.Color
		oldSky     ui.Color
	}{
		{"light", false, ui.Hex("#F3F4F7"), ui.Hex("#750EE4"), legacySkyLight},
		{"dark", true, ui.Hex("#0D0F14"), ui.Hex("#AD7AEE"), legacySkyDark},
	}

	for _, tc := range profiles {
		t.Run(tc.name, func(t *testing.T) {
			pal := theme.Get(tc.dark)
			if ratio := auditContrastRatio(pal.AccentText, pal.CardBg); ratio < 4.5 {
				t.Fatalf("%s AccentText on CardBg contrast = %.2f:1, want >= 4.5:1", tc.name, ratio)
			}
			if ratio := auditContrastRatio(pal.AccentText, pal.Wash); ratio < 4.5 {
				t.Fatalf("%s AccentText on Wash contrast = %.2f:1, want >= 4.5:1", tc.name, ratio)
			}
			if ratio := auditContrastRatio(pal.OnAccent, pal.Accent); ratio < 4.5 {
				t.Fatalf("%s OnAccent on Accent contrast = %.2f:1, want >= 4.5:1", tc.name, ratio)
			}

			mock := client.NewMockClient("full")
			store := NewStore(mock, false)
			store.LoadAll(context.Background())
			tt := ui.NewTesterWith(store.View, 1380, 900, ui.TesterOptions{Dark: tc.dark})
			tt.Frame()

			// Check main canvas corner pixel (bottom-right padding area)
			img := tt.Image()
			corner := img.RGBAAt(img.Bounds().Dx()-6, img.Bounds().Dy()-6)
			if d := colorDeltaMax(corner, tc.wantCanvas); d > 6 {
				t.Fatalf("%s canvas corner pixel = #%02X%02X%02X, want near %v (delta=%d)",
					tc.name, corner.R, corner.G, corner.B, tc.wantCanvas, d)
			}

			// Navigate to Targets -> B站视频 to verify PrimaryButton ("添加视频监控")
			clickMust(t, tt, "监控管理")
			clickMust(t, tt, "B站视频")
			tt.Advance(200 * time.Millisecond)

			info, ok := tt.AccessByRole(ui.RoleButton, "添加视频监控")
			if !ok {
				t.Fatalf("%s: PrimaryButton '添加视频监控' not found in accessibility tree", tc.name)
			}
			btnImg := tt.Image()
			brandRatio := rectMatchRatio(btnImg, info.Bounds, tc.wantAccent, 14)
			if brandRatio < 0.30 {
				fill := sampleButtonFill(btnImg, info.Bounds)
				t.Fatalf("%s PrimaryButton brand-purple match ratio = %.2f (sample=#%02X%02X%02X, want %v)",
					tc.name, brandRatio, fill.R, fill.G, fill.B, tc.wantAccent)
			}
			oldRatio := rectMatchRatio(btnImg, info.Bounds, tc.oldSky, 14)
			if oldRatio > 0.02 {
				t.Fatalf("%s PrimaryButton still contains legacy sky-blue pixels (ratio=%.2f)", tc.name, oldRatio)
			}
		})
	}
}

// TestDesignAuditMG03InactiveWindowPrimaryButton verifies that PrimaryButton
// visibly degrades from active brand purple when the window becomes inactive.
func TestDesignAuditMG03InactiveWindowPrimaryButton(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := "light"
		wantAccent := ui.Hex("#750EE4")
		if dark {
			mode = "dark"
			wantAccent = ui.Hex("#AD7AEE")
		}
		t.Run(mode, func(t *testing.T) {
			mock := client.NewMockClient("full")
			store := NewStore(mock, false)
			store.LoadAll(context.Background())
			tt := ui.NewTesterWith(store.View, 1380, 900, ui.TesterOptions{Dark: dark})
			tt.SetWindowActive(true)
			tt.Frame()

			clickMust(t, tt, "监控管理")
			clickMust(t, tt, "B站视频")
			tt.Advance(200 * time.Millisecond)

			info, ok := tt.AccessByRole(ui.RoleButton, "添加视频监控")
			if !ok {
				t.Fatalf("%s: PrimaryButton '添加视频监控' not found", mode)
			}
			activeFill := sampleButtonFill(tt.Image(), info.Bounds)
			if d := colorDeltaMax(activeFill, wantAccent); d > 14 {
				t.Fatalf("%s active PrimaryButton fill = #%02X%02X%02X, want near %v",
					mode, activeFill.R, activeFill.G, activeFill.B, wantAccent)
			}

			tt.SetWindowActive(false)
			tt.Frame()
			tt.Advance(200 * time.Millisecond)

			inactiveFill := sampleButtonFill(tt.Image(), info.Bounds)
			if delta := rgbaDeltaMax(activeFill, inactiveFill); delta < 24 {
				t.Fatalf("%s inactive PrimaryButton did not visually degrade: active=#%02X%02X%02X inactive=#%02X%02X%02X (delta=%d)",
					mode, activeFill.R, activeFill.G, activeFill.B, inactiveFill.R, inactiveFill.G, inactiveFill.B, delta)
			}
		})
	}
}

// TestDesignAuditMG05AndMG17SidebarCollapseAndVibrancy verifies smooth collapse
// to the 80px icon rail, expansion back to 236px, and solid fallback under
// ReduceTransparency without crashing.
func TestDesignAuditMG05AndMG17SidebarCollapseAndVibrancy(t *testing.T) {
	mock := client.NewMockClient("full")
	store := NewStore(mock, false)
	store.LoadAll(context.Background())

	tt := ui.NewTester(store.View, 1380, 900)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 38})
	tt.SetVibrancy(true)
	tt.Frame()

	// Locate a topbar control to track sidebar width via main pane left shift
	expandedPill, ok := tt.Find("实时同步中")
	if !ok {
		t.Fatalf("expected '实时同步中' in topbar before collapse")
	}

	clickMust(t, tt, "收起侧边栏")
	if !store.SidebarCollapsed {
		t.Fatalf("expected SidebarCollapsed=true after clicking '收起侧边栏'")
	}

	// Mid-animation check (100ms into 250ms transition)
	tt.Advance(100 * time.Millisecond)
	midPill, ok := tt.Find("实时同步中")
	if !ok {
		t.Fatalf("expected '实时同步中' during collapse animation")
	}
	if midPill.X >= expandedPill.X {
		t.Fatalf("expected smooth leftward convergence mid-animation: expanded.X=%.1f mid.X=%.1f", expandedPill.X, midPill.X)
	}

	// Settle animation to 80px rail
	tt.Advance(250 * time.Millisecond)
	collapsedPill, ok := tt.Find("实时同步中")
	if !ok {
		t.Fatalf("expected '实时同步中' after collapse settled")
	}
	shift := expandedPill.X - collapsedPill.X
	// Expected delta = 236 - 80 = 156px
	if shift < 150 || shift > 162 {
		t.Fatalf("expected sidebar collapse shift ~156px (236->80), got %.1fpx (expanded.X=%.1f collapsed.X=%.1f)",
			shift, expandedPill.X, collapsedPill.X)
	}

	// Verify expand button exists and restores sidebar
	clickMust(t, tt, "展开侧边栏")
	if store.SidebarCollapsed {
		t.Fatalf("expected SidebarCollapsed=false after clicking '展开侧边栏'")
	}
	tt.Advance(300 * time.Millisecond)
	restoredPill, ok := tt.Find("实时同步中")
	if !ok {
		t.Fatalf("expected '实时同步中' after expand restored")
	}
	if math.Abs(float64(restoredPill.X-expandedPill.X)) > 2 {
		t.Fatalf("expected restored X=%.1f to match expanded X=%.1f", restoredPill.X, expandedPill.X)
	}

	// ReduceTransparency: true should fall back cleanly to solid sidebar surface
	tt.SetPreferences(ui.Preferences{ReduceTransparency: true})
	tt.Frame()
	img := tt.Image()
	sidebarPixel := img.RGBAAt(20, 450)
	if sidebarPixel.A != 255 {
		t.Fatalf("expected opaque sidebar pixel under ReduceTransparency, got alpha=%d", sidebarPixel.A)
	}
	if d := colorDeltaMax(sidebarPixel, theme.Light().SidebarBg); d > 10 {
		t.Fatalf("expected solid Light SidebarBg under ReduceTransparency, got #%02X%02X%02X (want %v)",
			sidebarPixel.R, sidebarPixel.G, sidebarPixel.B, theme.Light().SidebarBg)
	}
}

// TestDesignAuditMG14AndMG15SkeletonsAndReduceMotion verifies that nil-data
// skeleton states across Overview, Feed, Targets, and Detail drawer render
// cleanly both normally and under ReduceMotion: true.
func TestDesignAuditMG14AndMG15SkeletonsAndReduceMotion(t *testing.T) {
	for _, reduceMotion := range []bool{false, true} {
		name := "normal"
		if reduceMotion {
			name = "reduce-motion"
		}
		t.Run(name, func(t *testing.T) {
			store := NewStore(client.NewMockClient("full"), false)
			// Keep MonitorOverview, MonitorFeed, MonitorTargets nil to exercise skeletons
			if store.MonitorOverview != nil || store.MonitorFeed != nil || store.MonitorTargets != nil {
				t.Fatalf("expected nil initial monitor payloads before LoadAll")
			}

			tt := ui.NewTesterWith(store.View, 1380, 900, ui.TesterOptions{
				Preferences: ui.Preferences{ReduceMotion: reduceMotion},
			})

			for _, view := range []string{ViewOverview, ViewFeed, ViewTargets} {
				store.ActiveView = view
				tt.Frame()
				tt.Advance(350 * time.Millisecond)
				if img := tt.Image(); img == nil || img.Bounds().Empty() {
					t.Fatalf("%s view %s produced empty image", name, view)
				}
			}

			// Exercise DetailSkeleton inside conversation drawer
			store.ActiveView = ViewFeed
			store.FeedDrawerOpen = true
			store.SelectedFeedItem = nil
			tt.Frame()
			tt.Advance(350 * time.Millisecond)
			if img := tt.Image(); img == nil || img.Bounds().Empty() {
				t.Fatalf("%s detail drawer skeleton produced empty image", name)
			}
		})
	}
}

// TestDesignAuditMG16EmptyFilterAndErrorRecovery verifies empty filter state
// with "清除筛选" action and LastError banner with "重试" button.
func TestDesignAuditMG16EmptyFilterAndErrorRecovery(t *testing.T) {
	store, _, tt := newTestedStore(t, "full")
	clickMust(t, tt, "互动明细")

	// Simulate active filter yielding zero items
	store.FeedQuery = "no-such-keyword-xyz"
	if store.MonitorFeed == nil {
		t.Fatalf("expected non-nil MonitorFeed after LoadAll")
	}
	store.MonitorFeed.Items = nil
	tt.Frame()

	assertHasText(t, tt, "当前筛选条件下暂无互动记录")
	assertHasText(t, tt, "清除筛选")

	clickMust(t, tt, "清除筛选")
	if store.FeedQuery != "" {
		t.Fatalf("expected FeedQuery to be cleared after clicking '清除筛选', got %q", store.FeedQuery)
	}

	// Simulate backend error banner and retry button
	store.LastError = "connection refused"
	tt.Frame()
	assertHasText(t, tt, "服务连接异常")
	assertHasText(t, tt, "重试")
	if _, ok := tt.AccessByRole(ui.RoleButton, "重试"); !ok {
		t.Fatalf("expected accessible '重试' button when LastError != ''")
	}
	clickMust(t, tt, "重试")
}

// TestDesignAuditMG21AccessibilityPreferencesAndLabels verifies the combined
// HighContrast + ReduceMotion + ReduceTransparency + TextScale=1.25 preference
// profile across all 4 views with zero panics and accessible key controls.
func TestDesignAuditMG21AccessibilityPreferencesAndLabels(t *testing.T) {
	prefs := ui.Preferences{
		HighContrast:       true,
		ReduceMotion:       true,
		ReduceTransparency: true,
		TextScale:          1.25,
	}

	for _, dark := range []bool{false, true} {
		mode := "light"
		themeToggleLabel := "深色"
		if dark {
			mode = "dark"
			themeToggleLabel = "浅色"
		}
		t.Run(mode, func(t *testing.T) {
			mock := client.NewMockClient("full")
			store := NewStore(mock, false)
			store.LoadAll(context.Background())

			tt := ui.NewTesterWith(store.View, 1380, 900, ui.TesterOptions{
				Preferences: prefs,
				Dark:        dark,
			})
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 38})
			tt.Frame()

			// Common shell accessible controls
			for _, btnLabel := range []string{"收起侧边栏", "刷新", themeToggleLabel} {
				if _, ok := tt.AccessByRole(ui.RoleButton, btnLabel); !ok {
					t.Fatalf("%s: expected accessible button %q", mode, btnLabel)
				}
			}

			// Traverse all 4 primary views
			views := []struct {
				nav         string
				buttonLabel string
			}{
				{"运营总览", "刷新"},
				{"互动明细", "搜索"},
				{"监控管理", "新增群配置"},
				{"系统与设置", "展开高级设置"},
			}
			for _, v := range views {
				clickMust(t, tt, v.nav)
				tt.Advance(100 * time.Millisecond)
				if _, ok := tt.AccessByRole(ui.RoleButton, v.buttonLabel); !ok {
					t.Fatalf("%s view %s: expected accessible button %q", mode, v.nav, v.buttonLabel)
				}
				if img := tt.Image(); img == nil || img.Bounds().Empty() {
					t.Fatalf("%s view %s: rendered empty image", mode, v.nav)
				}
			}
		})
	}
}
