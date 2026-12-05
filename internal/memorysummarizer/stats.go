package memorysummarizer

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	shortBurstMaxRunes  = 20
	burstGapWindowMilli = 60_000 // consecutive same-speaker messages within 60s
)

var (
	reMentionMarker = regexp.MustCompile(`(?:^|[\s，。！？、])@[^\s@]{1,32}`)
	reQuoteMarker   = regexp.MustCompile(`(?m)(?:^>\s+|「[^」]{1,80}」\s*\n\s*-{3,})`)
)

// GroupStats holds deterministic zero-LLM quantitative statistics for a container.
type GroupStats struct {
	WindowDays        int     `json:"window_days"`
	SampledFrom       string  `json:"sampled_from,omitempty"`
	SampledTo         string  `json:"sampled_to,omitempty"`
	TotalMessages     int     `json:"total_messages"`
	HumanMessages     int     `json:"human_messages"`
	EchoMessages      int     `json:"echo_messages"`
	UniqueSpeakers    int     `json:"unique_speakers"`
	LengthP25         int     `json:"length_p25"`
	LengthP50         int     `json:"length_p50"`
	LengthP90         int     `json:"length_p90"`
	ShortBurstRatio   float64 `json:"short_burst_ratio"`
	MultiMsgBurstRate float64 `json:"multi_msg_burst_rate"`
	QuoteDensity      float64 `json:"quote_density"`
	MentionDensity    float64 `json:"mention_density"`
	HourlyHistogram   [24]int `json:"hourly_histogram"`
	ActiveHours       []int   `json:"active_hours"`
	QuietHours        []int   `json:"quiet_hours"`
	BotRepliedCount   int     `json:"bot_replied_count"`
	BotSilentCount    int     `json:"bot_silent_count"`
	BotReplyRatio     float64 `json:"bot_reply_ratio"` // -1 when monitor_feed has no records
}

// ComputeGroupStats calculates deterministic behavioral statistics over records + optional monitor stats.
// loc controls the timezone for the 24-hour activity histogram (defaults to time.Local if nil).
func ComputeGroupStats(records []HistoryRecord, monitor MonitorStats, windowDays int, sampledFrom, sampledTo string, loc *time.Location) GroupStats {
	if loc == nil {
		loc = time.Local
	}
	stats := GroupStats{
		WindowDays:      windowDays,
		SampledFrom:     sampledFrom,
		SampledTo:       sampledTo,
		TotalMessages:   len(records),
		BotRepliedCount: monitor.Replied,
		BotSilentCount:  monitor.Silent,
		BotReplyRatio:   round4(monitor.ReplyRatio()),
	}

	// Copy and sort chronologically for deterministic burst analysis.
	sorted := make([]HistoryRecord, 0, len(records))
	for _, r := range records {
		if r.IsEcho {
			stats.EchoMessages++
			continue
		}
		if strings.TrimSpace(r.Content) == "" {
			continue
		}
		sorted = append(sorted, r)
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].Timestamp < sorted[j].Timestamp
	})

	stats.HumanMessages = len(sorted)
	if len(sorted) == 0 {
		stats.QuietHours = []int{3, 4, 5}
		return stats
	}

	lengths := make([]int, 0, len(sorted))
	speakers := map[string]struct{}{}
	shortCount := 0
	burstCount := 0
	quoteCount := 0
	mentionCount := 0

	var prevSpeaker string
	var prevTS int64
	for i, r := range sorted {
		spk := r.SpeakerKey()
		speakers[spk] = struct{}{}

		rlen := r.EffectiveRuneLen()
		lengths = append(lengths, rlen)
		if rlen < shortBurstMaxRunes {
			shortCount++
		}

		if i > 0 && spk == prevSpeaker && prevTS > 0 && r.Timestamp >= prevTS && (r.Timestamp-prevTS) <= burstGapWindowMilli {
			burstCount++
		}
		prevSpeaker = spk
		prevTS = r.Timestamp

		if strings.TrimSpace(r.QuoteAuthor) != "" || reQuoteMarker.MatchString(r.Content) {
			quoteCount++
		}
		// Remove emails before checking @mentions to avoid false positives.
		noEmail := reEmail.ReplaceAllString(r.Content, "")
		if reMentionMarker.MatchString(noEmail) {
			mentionCount++
		}

		if r.Timestamp > 0 {
			hour := time.UnixMilli(r.Timestamp).In(loc).Hour()
			if hour >= 0 && hour < 24 {
				stats.HourlyHistogram[hour]++
			}
		}
	}

	sort.Ints(lengths)
	stats.UniqueSpeakers = len(speakers)
	stats.LengthP25 = percentileInt(lengths, 0.25)
	stats.LengthP50 = percentileInt(lengths, 0.50)
	stats.LengthP90 = percentileInt(lengths, 0.90)

	n := float64(len(sorted))
	stats.ShortBurstRatio = round4(float64(shortCount) / n)
	stats.MultiMsgBurstRate = round4(float64(burstCount) / n)
	stats.QuoteDensity = round4(float64(quoteCount) / n)
	stats.MentionDensity = round4(float64(mentionCount) / n)

	stats.ActiveHours, stats.QuietHours = computeActiveAndQuietHours(stats.HourlyHistogram)
	return stats
}

func percentileInt(sorted []int, p float64) int {
	if len(sorted) == 0 {
		return 0
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 1 {
		return sorted[len(sorted)-1]
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func computeActiveAndQuietHours(hist [24]int) (active []int, quiet []int) {
	type hc struct {
		hour  int
		count int
	}
	all := make([]hc, 24)
	total := 0
	for h := 0; h < 24; h++ {
		all[h] = hc{hour: h, count: hist[h]}
		total += hist[h]
	}
	if total == 0 {
		return nil, []int{3, 4, 5}
	}

	desc := make([]hc, 24)
	copy(desc, all)
	sort.Slice(desc, func(i, j int) bool {
		if desc[i].count != desc[j].count {
			return desc[i].count > desc[j].count
		}
		return desc[i].hour < desc[j].hour
	})
	for i := 0; i < len(desc) && len(active) < 4; i++ {
		if desc[i].count == 0 {
			break
		}
		active = append(active, desc[i].hour)
	}
	sort.Ints(active)

	asc := make([]hc, 24)
	copy(asc, all)
	sort.Slice(asc, func(i, j int) bool {
		if asc[i].count != asc[j].count {
			return asc[i].count < asc[j].count
		}
		return asc[i].hour < asc[j].hour
	})
	for i := 0; i < len(asc) && len(quiet) < 4; i++ {
		quiet = append(quiet, asc[i].hour)
	}
	sort.Ints(quiet)
	return active, quiet
}

func round4(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10000) / 10000
}
