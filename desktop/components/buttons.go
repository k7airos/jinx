package components

import (
	"time"

	"jinx-desktop/theme"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
)

var buttonColorTransition = ui.ElementTransition{
	Colors:   true,
	Duration: 120 * time.Millisecond,
}

// PressPose applies a tactile press scale animation unconditionally every frame
// so the pose smoothly animates both into and out of the pressed state.
func PressPose(b ui.Element) ui.Element {
	scale := float32(1.0)
	if b.Pressed() {
		scale = 0.98
	}
	return b.AnimatePose(ui.Pose{Scale: scale}, ui.Snappy)
}

// ButtonPolish attaches smooth 120ms color transitions and tactile press-scale
// feedback to interactive buttons.
func ButtonPolish(b ui.Element) ui.Element {
	return PressPose(b.Transition(buttonColorTransition))
}

// PrimaryButton renders a Tier-1 solid brand-accent primary action button.
func PrimaryButton(c *ui.Context, key, label string) ui.Element {
	btn := ui.PrimaryButton(c.Key(key), label).MinHeight(32)
	return ButtonPolish(btn)
}

// SecondaryButton renders a standard neutral surface action button.
func SecondaryButton(c *ui.Context, key, label string) ui.Element {
	btn := ui.Button(c.Key(key), label).MinHeight(32)
	return ButtonPolish(btn)
}

// AccentOutlineButton renders a brand-purple outlined secondary button with
// subtle wash hover and tinted press feedback.
func AccentOutlineButton(c *ui.Context, p theme.Palette, key, label string) ui.Element {
	btn := ui.ButtonBase(c.Key(key)).
		MinHeight(32).
		PaddingX(12).
		PaddingY(6).
		Radius(8).
		Background(ui.Transparent).
		Border(1, p.Accent.Alpha(0.38)).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Cursor(ui.CursorPointer).
		Label(label)
	if btn.Pressed() {
		btn.Background(p.Accent.Alpha(0.18)).Border(1, p.Accent.Alpha(0.55))
	} else if btn.Hovered() {
		btn.Background(p.Wash).Border(1, p.Accent.Alpha(0.50))
	}
	btn.Children(func() {
		ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(p.AccentText).SingleLine()
	})
	return ButtonPolish(btn)
}

// GhostButton renders a borderless transparent button that reveals surface
// tint on hover and press.
func GhostButton(c *ui.Context, p theme.Palette, key, label string) ui.Element {
	btn := ui.ButtonBase(c.Key(key)).
		MinHeight(32).
		PaddingX(10).
		PaddingY(6).
		Radius(8).
		Background(ui.Transparent).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Cursor(ui.CursorPointer).
		Label(label)
	if btn.Pressed() {
		btn.Background(p.SurfacePressed)
	} else if btn.Hovered() {
		btn.Background(p.SurfaceHover)
	}
	btn.Children(func() {
		ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(p.TextSecondary).SingleLine()
	})
	return ButtonPolish(btn)
}

// DangerButton renders a destructive outline action button with semantic danger tinting.
func DangerButton(c *ui.Context, p theme.Palette, key, label string) ui.Element {
	borderAlpha := float32(0.35)
	if p.Dark {
		borderAlpha = 0.42
	}
	btn := ui.ButtonBase(c.Key(key)).
		MinHeight(32).
		PaddingX(12).
		PaddingY(6).
		Radius(8).
		Background(ui.Transparent).
		Border(1, p.Danger.Alpha(borderAlpha)).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Cursor(ui.CursorPointer).
		Label(label)
	if btn.Pressed() {
		btn.Background(p.Danger.Alpha(0.16)).Border(1, p.Danger.Alpha(0.55))
	} else if btn.Hovered() {
		btn.Background(p.Danger.Alpha(0.08)).Border(1, p.Danger.Alpha(0.48))
	}
	btn.Children(func() {
		ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(p.Danger).SingleLine()
	})
	return ButtonPolish(btn)
}

// IconAction renders a 32x32 square icon-only button with an accessible label
// and desktop-only hover tooltip.
func IconAction(c *ui.Context, p theme.Palette, key, sfName string, fallback *ui.SVG, label string, disabled bool) ui.Element {
	btn := ui.ButtonBase(c.Key(key)).
		Size(32, 32).
		Radius(8).
		Background(ui.Transparent).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Role(ui.RoleButton).
		Label(label).
		Disabled(disabled)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
		if btn.Pressed() {
			btn.Background(p.SurfacePressed)
		} else if btn.Hovered() {
			btn.Background(p.SurfaceHover)
		}
	}
	if c.Preferences().Hover() {
		btn.Tooltip(label)
	}
	btn.Children(func() {
		SFIcon(c, sfName, fallback, 15, p.TextSecondary)
	})
	return ButtonPolish(btn)
}

// RefreshButton renders a fixed-width refresh button that swaps between an
// animated loading arc and an SF Symbol refresh icon without layout jump.
func RefreshButton(c *ui.Context, p theme.Palette, key string, busy bool) ui.Element {
	btn := ui.ButtonBase(c.Key(key)).
		MinWidth(74).
		MinHeight(32).
		PaddingX(10).
		PaddingY(6).
		Gap(6).
		Radius(8).
		Background(p.CardBg).
		Border(1, p.Border).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Cursor(ui.CursorPointer).
		Label("刷新")
	if btn.Pressed() {
		btn.Background(p.SurfacePressed)
	} else if btn.Hovered() {
		btn.Background(p.SurfaceHover)
	}
	if c.Preferences().Hover() {
		btn.Tooltip("刷新数据 (⌘R)")
	}
	btn.Children(func() {
		if busy {
			loading.Arc(c, loading.Options{Size: 13, Color: p.TextMuted}).Label("刷新中")
		} else {
			SFIcon(c, "arrow.clockwise", Icons().Refresh, 13, p.TextSecondary)
			ui.Text(c, "刷新").FontSize(12).FontWeight(500).TextColor(p.TextSecondary).SingleLine()
		}
	})
	return ButtonPolish(btn)
}
