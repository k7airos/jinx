package components

import (
	"testing"
)

func TestOpenExternalURLValidationAndHook(t *testing.T) {
	orig := openURLCommand
	defer func() { openURLCommand = orig }()

	var launched []string
	openURLCommand = func(u string) error {
		launched = append(launched, u)
		return nil
	}

	valid := []string{
		"https://www.bilibili.com/video/BV1example0001",
		"https://www.v2ex.com/t/100001",
		"https://example.com/path?a=1#frag",
	}
	for _, raw := range valid {
		if err := OpenExternalURL(raw); err != nil {
			t.Fatalf("expected valid URL %q to open, got error: %v", raw, err)
		}
	}
	if len(launched) != len(valid) {
		t.Fatalf("expected %d launched URLs, got %d", len(valid), len(launched))
	}

	invalid := []string{
		"",
		"http://www.bilibili.com/video/BV1example0001",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"https://",
		"https:///only-path",
		"https://user:pass@example.com/test",
		"https://example.com/has space",
		"https://example.com/newline\n",
		"https://example.com/tab\t",
		" https://example.com",
	}
	for _, raw := range invalid {
		if err := OpenExternalURL(raw); err == nil {
			t.Fatalf("expected invalid URL %q to be rejected", raw)
		}
	}
	if len(launched) != len(valid) {
		t.Fatalf("invalid URLs must never invoke openURLCommand (got %d total calls)", len(launched))
	}
}

func TestIconsAndExecutiveLabels(t *testing.T) {
	icons := Icons()
	if icons.ExternalLink == nil || icons.Message == nil || icons.Video == nil ||
		icons.Globe == nil || icons.Sparkles == nil || icons.Settings == nil ||
		icons.Pause == nil || icons.Play == nil || icons.Plus == nil || icons.Trash == nil {
		t.Fatal("expected all new executive SVG icons to parse cleanly")
	}

	if got := MonitorCategoryLabel("dry_run"); got != "演练预览" {
		t.Fatalf("MonitorCategoryLabel(dry_run) = %q", got)
	}
	if got := HumanPlatformLabel("bilibili"); got != "B站评论区" {
		t.Fatalf("HumanPlatformLabel(bilibili) = %q", got)
	}
	if got := TimeRangeLabel("7d"); got != "近 7 天" {
		t.Fatalf("TimeRangeLabel(7d) = %q", got)
	}
}
