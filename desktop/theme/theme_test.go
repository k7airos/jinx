package theme

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

func relativeLuminance(c ui.Color) float64 {
	ch := func(v uint8) float64 {
		s := float64(v) / 255.0
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
}

func contrastRatio(a, b ui.Color) float64 {
	l1 := relativeLuminance(a)
	l2 := relativeLuminance(b)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func TestLightAndDarkTokens(t *testing.T) {
	light := Light()
	if light.Dark {
		t.Fatalf("Light().Dark = true, want false")
	}
	if light.Accent != ui.Hex("#750EE4") {
		t.Fatalf("Light().Accent = %v, want #750EE4", light.Accent)
	}
	if light.Wash != ui.Hex("#F1E8FB") || light.AccentSoft != ui.Hex("#F1E8FB") {
		t.Fatalf("Light() wash/accentSoft mismatch: wash=%v soft=%v", light.Wash, light.AccentSoft)
	}
	if light.WindowBg != ui.Hex("#F3F4F7") || light.CardBg != ui.Hex("#FFFFFF") {
		t.Fatalf("Light() surface mismatch: window=%v card=%v", light.WindowBg, light.CardBg)
	}
	if light.Line != ui.Hex("#ECEEF2") || light.Border != ui.Hex("#DFE2E8") {
		t.Fatalf("Light() border/line mismatch: border=%v line=%v", light.Border, light.Line)
	}
	if light.CanvasMuted != ui.Hex("#656B77") {
		t.Fatalf("Light().CanvasMuted = %v, want #656B77", light.CanvasMuted)
	}
	if light.OnAccent != ui.Hex("#FFFFFF") {
		t.Fatalf("Light().OnAccent = %v, want #FFFFFF", light.OnAccent)
	}
	if light.UI.InactiveAccent != ui.Transparent {
		t.Fatalf("Light().UI.InactiveAccent = %v, want ui.Transparent", light.UI.InactiveAccent)
	}
	if light.UI.AccentText != ui.Hex("#FFFFFF") {
		t.Fatalf("Light().UI.AccentText = %v, want #FFFFFF", light.UI.AccentText)
	}

	dark := Dark()
	if !dark.Dark {
		t.Fatalf("Dark().Dark = false, want true")
	}
	if dark.Accent != ui.Hex("#AD7AEE") {
		t.Fatalf("Dark().Accent = %v, want #AD7AEE", dark.Accent)
	}
	if dark.Wash != ui.Hex("#291C3C") || dark.AccentSoft != ui.Hex("#291C3C") {
		t.Fatalf("Dark() wash/accentSoft mismatch: wash=%v soft=%v", dark.Wash, dark.AccentSoft)
	}
	if dark.WindowBg != ui.Hex("#0D0F14") || dark.CardBg != ui.Hex("#161921") {
		t.Fatalf("Dark() surface mismatch: window=%v card=%v", dark.WindowBg, dark.CardBg)
	}
	if dark.Line != ui.Hex("#20242D") || dark.Border != ui.Hex("#272B35") {
		t.Fatalf("Dark() border/line mismatch: border=%v line=%v", dark.Border, dark.Line)
	}
	if dark.OnAccent != ui.Hex("#0D0F14") {
		t.Fatalf("Dark().OnAccent = %v, want #0D0F14", dark.OnAccent)
	}
	if dark.UI.InactiveAccent != ui.Transparent {
		t.Fatalf("Dark().UI.InactiveAccent = %v, want ui.Transparent", dark.UI.InactiveAccent)
	}
	if dark.UI.AccentText != ui.Hex("#0D0F14") {
		t.Fatalf("Dark().UI.AccentText = %v, want #0D0F14", dark.UI.AccentText)
	}

	if SerifFont == "" {
		t.Fatalf("SerifFont must not be empty")
	}
}

func TestContrastWCAGAA(t *testing.T) {
	light := Light()
	dark := Dark()

	cases := []struct {
		name string
		fg   ui.Color
		bg   ui.Color
	}{
		{"light OnAccent on Accent", light.OnAccent, light.Accent},
		{"light AccentText on CardBg", light.AccentText, light.CardBg},
		{"light AccentText on Wash", light.AccentText, light.Wash},
		{"light CanvasMuted on WindowBg", light.CanvasMuted, light.WindowBg},
		{"dark OnAccent on Accent", dark.OnAccent, dark.Accent},
		{"dark AccentText on CardBg", dark.AccentText, dark.CardBg},
		{"dark AccentText on Wash", dark.AccentText, dark.Wash},
		{"dark CanvasMuted on WindowBg", dark.CanvasMuted, dark.WindowBg},
	}

	for _, tc := range cases {
		ratio := contrastRatio(tc.fg, tc.bg)
		if ratio < 4.5 {
			t.Errorf("%s contrast = %.2f:1, want >= 4.5:1", tc.name, ratio)
		}
	}
}

func TestBrandHighContrastAndTextScale(t *testing.T) {
	for _, dark := range []bool{false, true} {
		var basePal, hcPal Palette
		var baseFontSize, scaledFontSize float32

		tt := ui.NewTester(func(c *ui.Context) {
			p := Brand(c, dark)
			if c.Preferences().HighContrast {
				hcPal = p
			} else {
				basePal = p
			}
			if c.Preferences().TextScale > 1 {
				scaledFontSize = c.Theme().FontSize
			} else {
				baseFontSize = c.Theme().FontSize
			}
			ui.Box(c).Fill()
		}, 400, 300)

		tt.SetDark(dark)
		tt.Frame()

		if basePal.UI.InactiveAccent != ui.Transparent {
			t.Fatalf("dark=%v base InactiveAccent = %v, want Transparent", dark, basePal.UI.InactiveAccent)
		}

		tt.SetPreferences(ui.Preferences{
			HighContrast: true,
			TextScale:    1.25,
		})
		tt.Frame()

		if hcPal.UI.InactiveAccent != ui.Transparent {
			t.Fatalf("dark=%v hc InactiveAccent = %v, want Transparent", dark, hcPal.UI.InactiveAccent)
		}
		if hcPal.UI.Focus.A != 255 {
			t.Fatalf("dark=%v HighContrast Focus.A = %d, want 255", dark, hcPal.UI.Focus.A)
		}
		if hcPal.Border == basePal.Border {
			t.Fatalf("dark=%v HighContrast Border did not strengthen: %v", dark, hcPal.Border)
		}
		if hcPal.TextMuted == basePal.TextMuted {
			t.Fatalf("dark=%v HighContrast TextMuted did not strengthen: %v", dark, hcPal.TextMuted)
		}
		if hcPal.CanvasMuted != hcPal.TextMuted {
			t.Fatalf("dark=%v HighContrast CanvasMuted = %v, want TextMuted %v", dark, hcPal.CanvasMuted, hcPal.TextMuted)
		}
		if hcPal.Line != hcPal.Border.Alpha(0.75) {
			t.Fatalf("dark=%v HighContrast Line = %v, want Border.Alpha(0.75) %v", dark, hcPal.Line, hcPal.Border.Alpha(0.75))
		}
		if scaledFontSize <= baseFontSize {
			t.Fatalf("dark=%v TextScale=1.25 did not scale FontSize: base=%v scaled=%v", dark, baseFontSize, scaledFontSize)
		}
		if hcPal.UI.AccentText != hcPal.OnAccent {
			t.Fatalf("dark=%v AccentText = %v, want OnAccent %v", dark, hcPal.UI.AccentText, hcPal.OnAccent)
		}
	}
}
