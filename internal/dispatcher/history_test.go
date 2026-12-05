package dispatcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestHistoryStoreMetadataAndRawLenBeforeTruncation(t *testing.T) {
	dir := t.TempDir()
	h := newHistoryStore(dir)
	if h.keepDays != defaultHistoryKeepDays || defaultHistoryKeepDays != 7 {
		t.Fatalf("default keepDays = %d, want 7", h.keepDays)
	}

	now := time.Now()
	longContent := strings.Repeat("测", historyMaxRunes+42)
	msg := RelayMessage{
		ID:         "m-meta-1",
		GroupID:    groupA,
		SenderID:   "wxid_alice",
		SenderName: "Alice",
		Type:       49,
		Content:    "  " + longContent + "  ",
		Timestamp:  now.UnixMilli(),
		Details: &QuoteDetails{
			Quote: &struct {
				Type    int    `json:"type"`
				Author  string `json:"author,omitempty"`
				Content string `json:"content,omitempty"`
			}{
				Type:    1,
				Author:  "  Bob  ",
				Content: "quoted text",
			},
		},
	}
	h.Append(msg)

	records := h.load(groupA, now.Format("2006-01-02"))
	if len(records) != 1 {
		t.Fatalf("loaded %d records, want 1", len(records))
	}
	rec := records[0]
	if rec.ID != "m-meta-1" || rec.SenderID != "wxid_alice" || rec.SenderName != "Alice" || rec.GroupID != groupA {
		t.Fatalf("unexpected metadata: %+v", rec)
	}
	if rec.QuoteAuthor != "Bob" {
		t.Fatalf("quote_author = %q, want Bob", rec.QuoteAuthor)
	}
	if rec.RawLen != historyMaxRunes+42 {
		t.Fatalf("raw_len = %d, want %d", rec.RawLen, historyMaxRunes+42)
	}
	if gotRunes := utf8.RuneCountInString(rec.Content); gotRunes != historyMaxRunes {
		t.Fatalf("stored content runes = %d, want %d", gotRunes, historyMaxRunes)
	}
}

func TestHistoryStoreBackwardCompatibleJSONLRead(t *testing.T) {
	dir := t.TempDir()
	h := newHistoryStore(dir)
	now := time.Now()
	day := now.Format("2006-01-02")

	// Legacy record written before metadata upgrade (no sender_id, raw_len, quote_author, group_id).
	legacyLine := `{"id":"legacy-1","ts":` + jsonNumber(now.UnixMilli()) + `,"sender":"LegacyUser","type":1,"content":"obsidian 插件同步一直报错"}` + "\n"
	if err := os.WriteFile(h.path(groupA, day), []byte(legacyLine), 0600); err != nil {
		t.Fatal(err)
	}

	// Append a new-format record into the same day file.
	h.Append(RelayMessage{
		ID:         "new-1",
		GroupID:    groupA,
		SenderID:   "wxid_new",
		SenderName: "NewUser",
		Type:       1,
		Content:    "今天天气真不错",
		Timestamp:  now.UnixMilli(),
	})

	records := h.load(groupA, day)
	if len(records) != 2 {
		t.Fatalf("loaded %d records, want 2", len(records))
	}
	if records[0].ID != "legacy-1" || records[0].SenderID != "" || records[0].RawLen != 0 || records[0].QuoteAuthor != "" || records[0].GroupID != "" {
		t.Fatalf("legacy record not parsed compatibly: %+v", records[0])
	}
	if records[1].ID != "new-1" || records[1].SenderID != "wxid_new" || records[1].GroupID != groupA || records[1].RawLen != utf8.RuneCountInString("今天天气真不错") {
		t.Fatalf("new record metadata mismatch: %+v", records[1])
	}

	// Search must recall the legacy record seamlessly.
	hits := h.Search(groupA, []string{"obsidian 同步报错怎么修"}, nil, now, nil)
	if len(hits) != 1 || hits[0].ID != "legacy-1" {
		t.Fatalf("search hits = %+v, want legacy-1", hits)
	}
}

func TestHistoryStoreConfigurableRetentionAndPruning(t *testing.T) {
	if got := clampHistoryKeepDays(0); got != 7 {
		t.Fatalf("clamp(0) = %d, want 7", got)
	}
	if got := clampHistoryKeepDays(1); got != 2 {
		t.Fatalf("clamp(1) = %d, want 2", got)
	}
	if got := clampHistoryKeepDays(99); got != 30 {
		t.Fatalf("clamp(99) = %d, want 30", got)
	}
	if got := clampHistoryKeepDays(10); got != 10 {
		t.Fatalf("clamp(10) = %d, want 10", got)
	}

	dir := t.TempDir()
	h := newHistoryStoreWithRetention(dir, 5)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
	// Create day files for 0..9 days ago.
	for offset := 0; offset < 10; offset++ {
		day := now.AddDate(0, 0, -offset).Format("2006-01-02")
		p := h.path(groupA, day)
		if err := os.WriteFile(p, []byte(`{"id":"x","ts":1,"sender":"u","type":1,"content":"hi"}`+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	h.mu.Lock()
	h.pruneLocked(now)
	h.mu.Unlock()

	for offset := 0; offset < 10; offset++ {
		day := now.AddDate(0, 0, -offset).Format("2006-01-02")
		_, err := os.Stat(h.path(groupA, day))
		wantExist := offset < 5
		if wantExist && err != nil {
			t.Fatalf("expected day %s (offset %d) to be retained with keepDays=5", day, offset)
		}
		if !wantExist && !os.IsNotExist(err) {
			t.Fatalf("expected day %s (offset %d) to be pruned with keepDays=5", day, offset)
		}
	}

	// Verify localPolicy.HistoryKeepDays wires into NewDispatcherWithOptions.
	cfg := supportTestConfig()
	cfg.localPolicy.HistoryKeepDays = 12
	d := newTestDispatcher(t, cfg)
	if d.history.keepDays != 12 {
		t.Fatalf("dispatcher history keepDays = %d, want 12", d.history.keepDays)
	}
	_ = filepath.Clean(dir)
}

func jsonNumber(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
