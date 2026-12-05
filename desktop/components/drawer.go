package components

import (
	"jinx-desktop/theme"

	"github.com/egoist/mygo/ui"
)

// Drawer renders a Tier 2 floating macOS right-docked slide-over panel with
// modal backdrop scrim, ReduceMotion-aware animation, Escape-to-dismiss, and
// sticky header over a scrollable body.
func Drawer(
	c *ui.Context,
	p theme.Palette,
	key string,
	open *bool,
	width float32,
	title string,
	subtitle string,
	headerActions func(),
	body func(),
) {
	if open == nil || !*open {
		return
	}
	scrimAlpha := float32(0.22)
	if p.Dark {
		scrimAlpha = 0.50
	}
	ui.Overlay(c, func() {
		// Modal backdrop wraps both the clickable scrim and the floating dialog panel
		// so focus traps inside the drawer while panel clicks never dismiss the scrim.
		modal := ui.Box(c).Key(key + "_modal").
			Absolute().Top(0).Right(0).Bottom(0).Left(0).
			Modal()
		modal.Children(func() {
			scrim := ui.Box(c).Key(key + "_scrim").
				Absolute().Top(0).Right(0).Bottom(0).Left(0).
				Background(ui.RGBA(10, 12, 16, scrimAlpha))
			if scrim.Clicked() {
				*open = false
			}

			panel := ElevatedCard(p, ui.Column(c).Key(key+"_panel").
				Absolute().Top(0).Right(0).Bottom(0).Width(width).
				Margin(8)).
				Clip().
				Role(ui.RoleDialog).
				Label(title)

			entered := ui.Local(panel, "entered", func() bool { return false })
			pose := ui.Pose{}
			if !*entered {
				slideX := float32(28)
				if c.Preferences().ReduceMotion {
					slideX = 0
				}
				pose, *entered = ui.Pose{X: slideX, Fade: 1}, true
				c.Invalidate()
			}
			panel.AnimatePose(pose, ui.Snappy)
			if panel.OverlayShortcut(0, ui.KeyEscape) {
				*open = false
			}

			panel.Children(func() {
				ui.Row(c).FillWidth().Padding(16, 20).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Column(c).Grow(1).Gap(2).Children(func() {
						ui.Text(c, title).FontSize(15).FontWeight(600).TextColor(p.Text).SingleLine()
						if subtitle != "" {
							ui.Text(c, subtitle).FontSize(11.5).FontFeatures("tnum").TextColor(p.TextMuted).SingleLine()
						}
					})
					ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
						if headerActions != nil {
							headerActions()
						}
						closeBtn := IconAction(c, p, key+"_close", "xmark", Icons().Close, "关闭抽屉", false)
						if c.Preferences().Hover() {
							closeBtn.Tooltip("关闭 (Esc)")
						}
						if closeBtn.Clicked() {
							*open = false
						}
					})
				})
				InsetRule(c, p)
				ui.Scroll(c).Key(key + "_scroll").Grow(1).FillWidth().Padding(20).Children(func() {
					if body != nil {
						body()
					}
				})
			})
		})
	})
}

// FilterChip renders an interactive toggle/preset pill with smooth hover and press feedback.
func FilterChip(c *ui.Context, p theme.Palette, key, label string, active bool) bool {
	bg := p.SubtleBg
	border := p.Border
	fg := p.TextSecondary
	weight := 500
	if active {
		bg = p.Wash
		border = p.Accent
		fg = p.AccentText
		weight = 600
	}
	chip := ui.ButtonBase(c.Key(key)).
		Padding(6, 12).
		Radius(999).
		Background(bg).
		Border(1, border).
		AlignItems(ui.Center).
		Gap(6).
		Cursor(ui.CursorPointer).
		Role(ui.RoleButton).
		Label(label)
	if !active {
		if chip.Pressed() {
			chip.Background(p.SurfacePressed).Border(1, p.BorderStrong)
		} else if chip.Hovered() {
			chip.Background(p.SurfaceHover).Border(1, p.BorderStrong)
		}
	}
	chip.Children(func() {
		if active {
			ui.Box(c).Size(6, 6).Radius(999).Background(p.Accent)
		}
		ui.Text(c, label).FontSize(12).FontWeight(weight).TextColor(fg).NoWrap()
	})
	return ButtonPolish(chip).Clicked()
}
