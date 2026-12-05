package components

import (
	"fmt"
	"time"

	"jinx-desktop/theme"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
)

// SkeletonBar renders a rounded loading placeholder bar that pulses smoothly
// unless the desktop requests reduced motion.
func SkeletonBar(c *ui.Context, p theme.Palette, key any, w, h float32) ui.Element {
	b := ui.Box(c).Key(key).Height(h).Radius(6).Background(p.Border.Alpha(0.7))
	if w > 0 {
		b.Width(w)
	} else {
		b.FillWidth()
	}
	if c.Preferences().ReduceMotion {
		return b.Opacity(0.65)
	}
	pulse := b.Loop("pulse", 1600*time.Millisecond, ui.Bounce(ui.EaseInOut))
	return b.Opacity(0.4 + 0.6*pulse)
}

// OverviewSkeleton renders a placeholder layout matching the Overview dashboard.
func OverviewSkeleton(c *ui.Context, p theme.Palette) {
	ui.Column(c).FillWidth().Gap(16).Children(func() {
		ui.Row(c).FillWidth().Gap(12).Children(func() {
			for i := 0; i < 4; i++ {
				SurfaceCard(p, ui.Column(c).Key(fmt.Sprintf("ov_sk_kpi_%d", i)).Grow(1).Padding(16).Gap(10)).Children(func() {
					SkeletonBar(c, p, fmt.Sprintf("ov_sk_kpi_l_%d", i), 72, 12)
					SkeletonBar(c, p, fmt.Sprintf("ov_sk_kpi_v_%d", i), 96, 26)
					SkeletonBar(c, p, fmt.Sprintf("ov_sk_kpi_c_%d", i), 112, 11)
				})
			}
		})
		ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Start).Children(func() {
			SurfaceCard(p, ui.Column(c).Grow(2).Padding(20).Gap(12)).Children(func() {
				SkeletonBar(c, p, "ov_sk_left_h", 140, 15)
				for i := 0; i < 4; i++ {
					SkeletonBar(c, p, fmt.Sprintf("ov_sk_left_r_%d", i), 0, 14)
				}
			})
			SurfaceCard(p, ui.Column(c).Grow(1).Padding(20).Gap(12)).Children(func() {
				SkeletonBar(c, p, "ov_sk_right_h", 120, 15)
				for i := 0; i < 3; i++ {
					SkeletonBar(c, p, fmt.Sprintf("ov_sk_right_r_%d", i), 0, 14)
				}
			})
		})
	})
}

// FeedSkeleton renders n placeholder rows for the interaction feed list.
func FeedSkeleton(c *ui.Context, p theme.Palette, n int) {
	if n <= 0 {
		n = 5
	}
	SurfaceCard(p, ui.Column(c).FillWidth().Padding(16, 20)).Children(func() {
		DataList(c, p, func() {
			for i := 0; i < n; i++ {
				ui.Column(c).Key(fmt.Sprintf("feed_sk_%d", i)).FillWidth().PaddingY(12).Gap(8).Children(func() {
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
						SkeletonBar(c, p, fmt.Sprintf("feed_sk_t_%d", i), 180, 14)
						SkeletonBar(c, p, fmt.Sprintf("feed_sk_p_%d", i), 64, 18)
					})
					SkeletonBar(c, p, fmt.Sprintf("feed_sk_b1_%d", i), 0, 13)
					SkeletonBar(c, p, fmt.Sprintf("feed_sk_b2_%d", i), 240, 12)
				})
			}
		})
	})
}

// TargetsSkeleton renders n placeholder rows for the monitor targets management view.
func TargetsSkeleton(c *ui.Context, p theme.Palette, n int) {
	if n <= 0 {
		n = 4
	}
	SurfaceCard(p, ui.Column(c).FillWidth().Padding(16, 20)).Children(func() {
		DataList(c, p, func() {
			for i := 0; i < n; i++ {
				ui.Row(c).Key(fmt.Sprintf("tgt_sk_%d", i)).FillWidth().PaddingY(12).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
					ui.Column(c).Grow(1).Gap(6).Children(func() {
						SkeletonBar(c, p, fmt.Sprintf("tgt_sk_n_%d", i), 160, 14)
						SkeletonBar(c, p, fmt.Sprintf("tgt_sk_s_%d", i), 220, 11)
					})
					ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
						SkeletonBar(c, p, fmt.Sprintf("tgt_sk_a1_%d", i), 64, 24)
						SkeletonBar(c, p, fmt.Sprintf("tgt_sk_a2_%d", i), 64, 24)
					})
				})
			}
		})
	})
}

// DetailSkeleton renders a placeholder body for slide-over detail drawers.
func DetailSkeleton(c *ui.Context, p theme.Palette) {
	ui.Column(c).FillWidth().Gap(16).Children(func() {
		SubtlePanel(p, ui.Column(c).FillWidth().Padding(14).Gap(10)).Children(func() {
			SkeletonBar(c, p, "det_sk_h1", 120, 13)
			SkeletonBar(c, p, "det_sk_r1", 0, 12)
			SkeletonBar(c, p, "det_sk_r2", 260, 12)
		})
		for i := 0; i < 3; i++ {
			SubtlePanel(p, ui.Column(c).Key(fmt.Sprintf("det_sk_msg_%d", i)).FillWidth().Padding(14).Gap(8)).Children(func() {
				SkeletonBar(c, p, fmt.Sprintf("det_sk_m_h_%d", i), 140, 12)
				SkeletonBar(c, p, fmt.Sprintf("det_sk_m_b1_%d", i), 0, 13)
				SkeletonBar(c, p, fmt.Sprintf("det_sk_m_b2_%d", i), 200, 13)
			})
		}
	})
}

// LoadingDots renders an inline bouncing-dots progress indicator with an optional label.
func LoadingDots(c *ui.Context, p theme.Palette, label string) ui.Element {
	return ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		dots := loading.BouncingDots(c, loading.Options{
			Size:  12,
			Color: p.Accent,
		})
		if label != "" {
			dots.Label(label)
			ui.Text(c, label).FontSize(12).TextColor(p.TextMuted).SingleLine()
		}
	})
}
