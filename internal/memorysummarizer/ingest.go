package memorysummarizer

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxHistoryFileBytes = 32 << 20
	maxMonitorFileBytes = 32 << 20
)

// HistoryRecord matches Dispatcher's logs/history/<sanitized>_YYYY-MM-DD.jsonl schema,
// supporting both legacy fields and optional enhanced metadata fields.
type HistoryRecord struct {
	ID          string `json:"id"`
	Timestamp   int64  `json:"ts"`
	SenderName  string `json:"sender"`
	Type        int    `json:"type"`
	Content     string `json:"content"`
	IsEcho      bool   `json:"echo,omitempty"`
	SenderID    string `json:"sender_id,omitempty"`
	RawLen      int    `json:"raw_len,omitempty"`
	QuoteAuthor string `json:"quote_author,omitempty"`
	GroupID     string `json:"group_id,omitempty"`
}

// SpeakerKey returns a stable speaker identifier, preferring SenderID over SenderName.
func (r HistoryRecord) SpeakerKey() string {
	if s := strings.TrimSpace(r.SenderID); s != "" {
		return s
	}
	if s := strings.TrimSpace(r.SenderName); s != "" {
		return s
	}
	return "unknown"
}

// DisplaySpeaker returns the human-readable speaker name for summaries/samples.
func (r HistoryRecord) DisplaySpeaker() string {
	if s := strings.TrimSpace(r.SenderName); s != "" {
		return s
	}
	if s := strings.TrimSpace(r.SenderID); s != "" {
		return s
	}
	return "unknown"
}

// EffectiveRuneLen returns pre-truncation rune length when recorded, else rune count of Content.
func (r HistoryRecord) EffectiveRuneLen() int {
	if r.RawLen > 0 {
		return r.RawLen
	}
	return utf8.RuneCountInString(r.Content)
}

// HistoryPath computes the exact Dispatcher history file path for containerID on day (YYYY-MM-DD).
func HistoryPath(historyDir, containerID, day string) (string, error) {
	sanitized, err := SanitizeContainerID(containerID)
	if err != nil {
		return "", err
	}
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return "", fmt.Errorf("invalid day %q: %w", day, err)
	}
	return filepath.Join(historyDir, sanitized+"_"+day+".jsonl"), nil
}

// LoadHistoryDay reads a single day's history JSONL file for containerID.
// Missing files return nil, nil (not an error).
func LoadHistoryDay(historyDir, containerID, day string) ([]HistoryRecord, error) {
	path, err := HistoryPath(historyDir, containerID, day)
	if err != nil {
		return nil, err
	}
	return loadHistoryFile(path)
}

func loadHistoryFile(path string) ([]HistoryRecord, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("unsafe history file %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var out []HistoryRecord
	scanner := bufio.NewScanner(io.LimitReader(f, maxHistoryFileBytes))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec HistoryRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue // gracefully ignore corrupt partial line
		}
		rec.Content = strings.TrimSpace(rec.Content)
		if rec.Content == "" {
			continue
		}
		out = append(out, rec)
	}
	if err := scanner.Err(); err != nil {
		return out, fmt.Errorf("scan history %s: %w", path, err)
	}
	return out, nil
}

// DiscoveredContainer describes a container discovered in history_dir.
type DiscoveredContainer struct {
	SanitizedID string
	ContainerID string // original group_id if seen inside JSONL, else SanitizedID
	Days        []string
}

// DiscoverContainers scans historyDir for <sanitized>_YYYY-MM-DD.jsonl files.
func DiscoverContainers(historyDir string) ([]DiscoveredContainer, error) {
	entries, err := os.ReadDir(historyDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	bySanitized := map[string]*DiscoveredContainer{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".jsonl") || len(name) <= len("_2006-01-02.jsonl") {
			continue
		}
		dayPart := name[len(name)-len("2006-01-02.jsonl") : len(name)-len(".jsonl")]
		sepIdx := len(name) - len("_2006-01-02.jsonl")
		if name[sepIdx] != '_' {
			continue
		}
		if _, err := time.Parse("2006-01-02", dayPart); err != nil {
			continue
		}
		prefix := name[:sepIdx]
		if prefix == "" || strings.Contains(prefix, "..") || strings.ContainsAny(prefix, `/\`) {
			continue
		}
		dc, ok := bySanitized[prefix]
		if !ok {
			dc = &DiscoveredContainer{
				SanitizedID: prefix,
				ContainerID: prefix,
			}
			bySanitized[prefix] = dc
		}
		dc.Days = append(dc.Days, dayPart)
	}

	out := make([]DiscoveredContainer, 0, len(bySanitized))
	for _, dc := range bySanitized {
		sort.Strings(dc.Days)
		// Inspect the latest day file for an explicit group_id metadata field.
		latestPath := filepath.Join(historyDir, dc.SanitizedID+"_"+dc.Days[len(dc.Days)-1]+".jsonl")
		if gid := peekGroupID(latestPath); gid != "" {
			dc.ContainerID = gid
		}
		out = append(out, *dc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SanitizedID < out[j].SanitizedID })
	return out, nil
}

func peekGroupID(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	scanner := bufio.NewScanner(io.LimitReader(f, 256<<10))
	scanner.Buffer(make([]byte, 4096), 256<<10)
	for i := 0; i < 20 && scanner.Scan(); i++ {
		var r struct {
			GroupID string `json:"group_id"`
		}
		if json.Unmarshal(scanner.Bytes(), &r) == nil && strings.TrimSpace(r.GroupID) != "" {
			return strings.TrimSpace(r.GroupID)
		}
	}
	return ""
}

// MonitorStats summarizes bot reply vs silent outcomes from monitor_feed.jsonl.
type MonitorStats struct {
	Replied int
	DryRun  int
	Silent  int
	Blocked int
	Failed  int
	Total   int
}

// ReplyRatio returns replied/(replied+silent), or -1 if no relevant records exist.
func (m MonitorStats) ReplyRatio() float64 {
	denom := m.Replied + m.Silent
	if denom == 0 {
		return -1
	}
	return float64(m.Replied) / float64(denom)
}

type monitorFeedItem struct {
	OccurredAt        time.Time `json:"occurred_at"`
	SourceContainerID string    `json:"source_container_id"`
	TargetContainerID string    `json:"target_container_id"`
	Category          string    `json:"category"`
	Outcome           string    `json:"outcome"`
}

// LoadMonitorStats reads optional Dispatcher monitor_feed.jsonl for containerID within [since, until].
func LoadMonitorStats(feedPath, containerID string, since, until time.Time) (MonitorStats, error) {
	if strings.TrimSpace(feedPath) == "" {
		return MonitorStats{}, nil
	}
	wantSanitized, err := SanitizeContainerID(containerID)
	if err != nil {
		return MonitorStats{}, err
	}
	fi, err := os.Lstat(feedPath)
	if err != nil {
		if os.IsNotExist(err) {
			return MonitorStats{}, nil
		}
		return MonitorStats{}, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return MonitorStats{}, fmt.Errorf("unsafe monitor_feed file %s", feedPath)
	}
	f, err := os.Open(feedPath)
	if err != nil {
		return MonitorStats{}, err
	}
	defer f.Close()

	var stats MonitorStats
	scanner := bufio.NewScanner(io.LimitReader(f, maxMonitorFileBytes))
	scanner.Buffer(make([]byte, 4096), 2<<20)
	for scanner.Scan() {
		var item monitorFeedItem
		if err := json.Unmarshal(scanner.Bytes(), &item); err != nil {
			continue
		}
		if !since.IsZero() && item.OccurredAt.Before(since) {
			continue
		}
		if !until.IsZero() && item.OccurredAt.After(until) {
			continue
		}
		if !matchesContainer(item.SourceContainerID, containerID, wantSanitized) &&
			!matchesContainer(item.TargetContainerID, containerID, wantSanitized) {
			continue
		}
		stats.Total++
		switch strings.ToLower(strings.TrimSpace(item.Category)) {
		case "replied", "forwarded":
			stats.Replied++
		case "dry_run":
			stats.DryRun++
		case "silent":
			stats.Silent++
		case "blocked":
			stats.Blocked++
		case "failed":
			stats.Failed++
		}
	}
	return stats, scanner.Err()
}

func matchesContainer(candidate, rawWant, sanitizedWant string) bool {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return false
	}
	if candidate == rawWant {
		return true
	}
	cs, err := SanitizeContainerID(candidate)
	return err == nil && cs == sanitizedWant
}
