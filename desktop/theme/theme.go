// Package theme provides brand-purple + cool-gray light and dark palettes
// with MyGo native preference derivation (HighContrast, TextScale) and
// WCAG AA compliant semantic tokens.
package theme

import "github.com/egoist/mygo/ui"

// SerifFont is the editorial serif font stack for top-level page titles.
const SerifFont = "Songti SC, Noto Serif CJK SC, STSong, serif"

// Palette defines the complete semantic color and surface tokens for Light and Dark modes.
type Palette struct {
	Dark           bool
	UI             *ui.Theme
	WindowBg       ui.Color
	SidebarBg      ui.Color
	TopbarBg       ui.Color
	CardBg         ui.Color
	SubtleBg       ui.Color
	RaisedBg       ui.Color
	SurfaceHover   ui.Color
	SurfacePressed ui.Color
	Border         ui.Color
	Line           ui.Color
	BorderStrong   ui.Color
	Text           ui.Color
	TextSecondary  ui.Color
	TextMuted      ui.Color
	CanvasMuted    ui.Color
	Accent         ui.Color
	Wash           ui.Color
	AccentSoft     ui.Color
	AccentText     ui.Color
	OnAccent       ui.Color
	OK             ui.Color
	OKSoft         ui.Color
	Warn           ui.Color
	WarnSoft       ui.Color
	Danger         ui.Color
	DangerSoft     ui.Color
	Info           ui.Color
	InfoSoft       ui.Color
	Muted          ui.Color
	MutedSoft      ui.Color
	ChartNeutral   ui.Color
}

func baseLight() Palette {
	accent := ui.Hex("#750EE4")
	wash := ui.Hex("#F1E8FB")
	danger := ui.Hex("#D13F45")
	info := ui.Hex("#2563EB")
	textPrimary := ui.Hex("#0F1115")

	return Palette{
		Dark:           false,
		WindowBg:       ui.Hex("#F3F4F7"),
		SidebarBg:      ui.Hex("#FFFFFF"),
		TopbarBg:       ui.Hex("#F3F4F7"),
		CardBg:         ui.Hex("#FFFFFF"),
		SubtleBg:       ui.Hex("#F6F7F9"),
		RaisedBg:       ui.Hex("#ECEEF2"),
		SurfaceHover:   ui.Hex("#F6F7F9"),
		SurfacePressed: ui.Hex("#ECEEF2"),
		Border:         ui.Hex("#DFE2E8"),
		Line:           ui.Hex("#ECEEF2"),
		BorderStrong:   ui.Hex("#C9CED8"),
		Text:           textPrimary,
		TextSecondary:  ui.Hex("#3E434D"),
		TextMuted:      ui.Hex("#6B717D"),
		CanvasMuted:    ui.Hex("#656B77"),
		Accent:         accent,
		Wash:           wash,
		AccentSoft:     wash,
		AccentText:     accent,
		OnAccent:       ui.Hex("#FFFFFF"),
		OK:             ui.Hex("#15803D"),
		OKSoft:         ui.Hex("#16A34A").Alpha(0.10),
		Warn:           ui.Hex("#B45309"),
		WarnSoft:       ui.Hex("#D97706").Alpha(0.11),
		Danger:         danger,
		DangerSoft:     danger.Alpha(0.10),
		Info:           info,
		InfoSoft:       info.Alpha(0.10),
		Muted:          ui.Hex("#5C626E"),
		MutedSoft:      textPrimary.Alpha(0.05),
		ChartNeutral:   ui.Hex("#D1D5DB"),
	}
}

func baseDark() Palette {
	accent := ui.Hex("#AD7AEE")
	wash := ui.Hex("#291C3C")
	danger := ui.Hex("#FF7A80")
	ok := ui.Hex("#4CC38A")
	warn := ui.Hex("#F5B74B")
	info := ui.Hex("#60A5FA")
	textPrimary := ui.Hex("#EEF0F4")
	textMuted := ui.Hex("#8B919C")

	return Palette{
		Dark:           true,
		WindowBg:       ui.Hex("#0D0F14"),
		SidebarBg:      ui.Hex("#161921"),
		TopbarBg:       ui.Hex("#0D0F14"),
		CardBg:         ui.Hex("#161921"),
		SubtleBg:       ui.Hex("#1C2029"),
		RaisedBg:       ui.Hex("#232834"),
		SurfaceHover:   ui.Hex("#1C2029"),
		SurfacePressed: ui.Hex("#232834"),
		Border:         ui.Hex("#272B35"),
		Line:           ui.Hex("#20242D"),
		BorderStrong:   ui.Hex("#353B49"),
		Text:           textPrimary,
		TextSecondary:  ui.Hex("#B8BEC9"),
		TextMuted:      textMuted,
		CanvasMuted:    textMuted,
		Accent:         accent,
		Wash:           wash,
		AccentSoft:     wash,
		AccentText:     accent,
		OnAccent:       ui.Hex("#0D0F14"),
		OK:             ok,
		OKSoft:         ok.Alpha(0.14),
		Warn:           warn,
		WarnSoft:       warn.Alpha(0.14),
		Danger:         danger,
		DangerSoft:     danger.Alpha(0.14),
		Info:           info,
		InfoSoft:       info.Alpha(0.14),
		Muted:          ui.Hex("#9CA3AF"),
		MutedSoft:      textPrimary.Alpha(0.07),
		ChartNeutral:   ui.Hex("#4B5563"),
	}
}

func applyBrandTheme(base Palette, t ui.Theme, prefs ui.Preferences, hasPrefs bool) Palette {
	// Step 1: Neutral tokens + zero InactiveAccent so inactive windows fade natively.
	t.Dark = base.Dark
	t.Background = base.WindowBg
	t.Surface = base.CardBg
	t.SurfaceHover = base.SurfaceHover
	t.SurfacePressed = base.SurfacePressed
	t.Text = base.Text
	t.TextMuted = base.TextMuted
	t.Border = base.Border
	t.Danger = base.Danger
	t.Warning = base.Warn
	t.Success = base.OK
	t.Radius = 8
	t.Spacing = 4
	t.InactiveAccent = ui.Transparent

	// Step 2: Apply desktop preferences (HighContrast mixing & TextScale).
	if hasPrefs {
		t = *t.WithPreferences(prefs)
	}

	// Step 3: Apply brand accent and explicit accessible overrides.
	t = *t.WithAccent(base.Accent)
	t.AccentText = base.OnAccent
	if base.Dark {
		t.Selection = base.Accent.Alpha(0.28)
	} else {
		t.Selection = base.Accent.Alpha(0.22)
	}
	if hasPrefs && prefs.HighContrast {
		t.Focus.A = 255
	}

	p := base
	p.UI = &t
	p.WindowBg = t.Background
	p.Border = t.Border
	p.TextMuted = t.TextMuted
	p.SurfaceHover = t.SurfaceHover
	p.SurfacePressed = t.SurfacePressed
	if base.Dark || (hasPrefs && prefs.HighContrast) {
		p.CanvasMuted = t.TextMuted
	}
	if hasPrefs && prefs.HighContrast {
		p.Line = t.Border.Alpha(0.75)
	}
	return p
}

// Brand derives the stateless per-frame brand Palette from the current UI context
// and desktop preferences, installs the derived *ui.Theme on c, and returns the Palette.
func Brand(c *ui.Context, dark bool) Palette {
	var base Palette
	if dark {
		base = baseDark()
	} else {
		base = baseLight()
	}

	var t ui.Theme
	if c != nil && c.Theme().Dark == dark {
		t = *c.Theme()
	} else if dark {
		t = *ui.DarkTheme()
	} else {
		t = *ui.LightTheme()
	}

	var prefs ui.Preferences
	hasPrefs := false
	if c != nil {
		prefs = c.Preferences()
		hasPrefs = true
	}

	p := applyBrandTheme(base, t, prefs, hasPrefs)
	if c != nil {
		c.SetTheme(p.UI)
	}
	return p
}

// Light returns the default brand-purple cool-gray light palette.
func Light() Palette {
	return applyBrandTheme(baseLight(), *ui.LightTheme(), ui.Preferences{}, false)
}

// Dark returns the default brand-purple cool-gray dark palette.
func Dark() Palette {
	return applyBrandTheme(baseDark(), *ui.DarkTheme(), ui.Preferences{}, false)
}

// Get returns Dark() when dark is true, otherwise Light().
func Get(dark bool) Palette {
	if dark {
		return Dark()
	}
	return Light()
}
