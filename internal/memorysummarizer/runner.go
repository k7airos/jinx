package memorysummarizer

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// RunOptions configures a single RunOnce pass or daemon execution.
type RunOptions struct {
	Date        string // optional explicit YYYY-MM-DD
	Container   string // optional explicit container ID or sanitized ID
	DryRun      bool
	ForceLayer1 bool
}

// ContainerRunReport captures per-container execution telemetry.
type ContainerRunReport struct {
	ContainerID     string   `json:"container_id"`
	SanitizedID     string   `json:"sanitized_id"`
	DaysProcessed   []string `json:"days_processed,omitempty"`
	DaysSkippedIdem []string `json:"days_skipped_idempotent,omitempty"`
	DaysQuiet       []string `json:"days_quiet,omitempty"`
	DaysFailed      []string `json:"days_failed,omitempty"`
	CompactedWeeks  []string `json:"compacted_weeks,omitempty"`
	PrunedFiles     int      `json:"pruned_files,omitempty"`
	Layer1Status    string   `json:"layer1_status"` // updated | skipped_cadence | skipped_sample_gate | skipped_support_mode | skipped_disabled | failed | dry_run_ready
	MemoryMDUpdated bool     `json:"memory_md_updated"`
	Errors          []string `json:"errors,omitempty"`
}

// RunReport aggregates results across all processed containers.
type RunReport struct {
	StartedAt  time.Time            `json:"started_at"`
	FinishedAt time.Time            `json:"finished_at"`
	DryRun     bool                 `json:"dry_run"`
	Containers []ContainerRunReport `json:"containers"`
}

// Summarizer orchestrates Layer 1 & Layer 2 scheduled memory summarization.
type Summarizer struct {
	cfg    Config
	client LLMClient
	clock  func() time.Time
	logger *log.Logger
}

// NewSummarizer constructs a Summarizer. If client is nil, an HTTPClient is created from cfg.LLM.
func NewSummarizer(cfg Config, client LLMClient, logger *log.Logger) (*Summarizer, error) {
	if err := cfg.ApplyDefaultsAndValidate(); err != nil {
		return nil, err
	}
	if client == nil {
		client = NewHTTPClient(cfg.LLM)
	}
	if logger == nil {
		logger = log.New(os.Stderr, "[memory-summarizer] ", log.LstdFlags)
	}
	return &Summarizer{
		cfg:    cfg,
		client: client,
		clock:  time.Now,
		logger: logger,
	}, nil
}

// SetClock overrides the wall clock (for deterministic tests).
func (s *Summarizer) SetClock(fn func() time.Time) {
	if fn != nil {
		s.clock = fn
	}
}

// RunOnce executes one full summarization pass across target containers and dates.
func (s *Summarizer) RunOnce(ctx context.Context, opts RunOptions) (RunReport, error) {
	now := s.clock()
	report := RunReport{
		StartedAt: now,
		DryRun:    opts.DryRun,
	}

	dates, err := s.resolveTargetDates(now, opts.Date)
	if err != nil {
		return report, err
	}
	containers, err := s.resolveTargetContainers(opts.Container)
	if err != nil {
		return report, err
	}
	if len(containers) == 0 {
		report.FinishedAt = s.clock()
		return report, nil
	}

	maxConc := s.cfg.Schedule.MaxConcurrency
	if maxConc <= 0 {
		maxConc = DefaultMaxConcurrency
	}
	sem := make(chan struct{}, maxConc)
	results := make([]ContainerRunReport, len(containers))

	var wg sync.WaitGroup
	for i, cID := range containers {
		wg.Add(1)
		go func(idx int, containerID string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = ContainerRunReport{
					ContainerID: containerID,
					Errors:      []string{ctx.Err().Error()},
				}
				return
			}
			results[idx] = s.processContainer(ctx, containerID, dates, now, opts)
		}(i, cID)
	}
	wg.Wait()

	report.Containers = results
	report.FinishedAt = s.clock()

	var errs []error
	for _, r := range results {
		for _, es := range r.Errors {
			errs = append(errs, fmt.Errorf("%s: %s", r.ContainerID, es))
		}
	}
	return report, errors.Join(errs...)
}

// RunDaemon executes an immediate wake catch-up pass, then loops waiting for the daily
// scheduled window (default 03:30 local time), handling macOS sleep/wake catch-up cleanly.
func (s *Summarizer) RunDaemon(ctx context.Context, opts RunOptions) error {
	hour, minute, err := ParseDailyTime(s.cfg.Schedule.DailyTime)
	if err != nil {
		return err
	}

	s.logger.Printf("starting daemon (daily_time=%02d:%02d, wake_catchup_days=%d, max_concurrency=%d)",
		hour, minute, s.cfg.Schedule.WakeCatchupDays, s.cfg.Schedule.MaxConcurrency)

	// Immediate startup / wake catch-up pass (today-3 .. yesterday).
	if rep, runErr := s.RunOnce(ctx, opts); runErr != nil {
		s.logger.Printf("initial catch-up pass finished with errors: %v (containers=%d)", runErr, len(rep.Containers))
	} else {
		s.logger.Printf("initial catch-up pass complete (containers=%d)", len(rep.Containers))
	}

	lastRunDay := ""
	now := s.clock()
	if now.Hour() > hour || (now.Hour() == hour && now.Minute() >= minute) {
		lastRunDay = now.Format("2006-01-02")
	}

	// Poll every 30s against wall clock so laptop sleep/wake triggers missed runs promptly.
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			s.logger.Printf("daemon stopping: %v", ctx.Err())
			return nil
		case <-ticker.C:
			cur := s.clock()
			today := cur.Format("2006-01-02")
			due := cur.Hour() > hour || (cur.Hour() == hour && cur.Minute() >= minute)
			if !due || lastRunDay == today {
				continue
			}
			lastRunDay = today
			s.logger.Printf("scheduled daily run triggered for %s", today)
			rep, runErr := s.RunOnce(ctx, opts)
			if runErr != nil {
				s.logger.Printf("scheduled run errors: %v (containers=%d)", runErr, len(rep.Containers))
			} else {
				s.logger.Printf("scheduled run complete (containers=%d)", len(rep.Containers))
			}
		}
	}
}

func (s *Summarizer) resolveTargetDates(now time.Time, explicitDate string) ([]string, error) {
	explicitDate = strings.TrimSpace(explicitDate)
	if explicitDate != "" {
		if _, err := time.Parse("2006-01-02", explicitDate); err != nil {
			return nil, fmt.Errorf("invalid -date %q (expected YYYY-MM-DD): %w", explicitDate, err)
		}
		return []string{explicitDate}, nil
	}
	// Wake catch-up window: today-WakeCatchupDays .. yesterday (oldest first).
	days := s.cfg.Schedule.WakeCatchupDays
	if days <= 0 {
		days = DefaultWakeCatchupDays
	}
	out := make([]string, 0, days)
	for offset := days; offset >= 1; offset-- {
		out = append(out, now.AddDate(0, 0, -offset).Format("2006-01-02"))
	}
	return out, nil
}

func (s *Summarizer) resolveTargetContainers(explicit string) ([]string, error) {
	explicit = strings.TrimSpace(explicit)
	if explicit != "" {
		if _, err := SanitizeContainerID(explicit); err != nil {
			return nil, err
		}
		return []string{explicit}, nil
	}
	if len(s.cfg.Containers) > 0 {
		out := make([]string, 0, len(s.cfg.Containers))
		seen := map[string]bool{}
		for _, c := range s.cfg.Containers {
			c = strings.TrimSpace(c)
			if c == "" || seen[c] {
				continue
			}
			if _, err := SanitizeContainerID(c); err != nil {
				return nil, err
			}
			seen[c] = true
			out = append(out, c)
		}
		return out, nil
	}
	discovered, err := DiscoverContainers(s.cfg.HistoryDir)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(discovered))
	for _, dc := range discovered {
		out = append(out, dc.ContainerID)
	}
	return out, nil
}

func (s *Summarizer) processContainer(ctx context.Context, containerID string, targetDates []string, now time.Time, opts RunOptions) ContainerRunReport {
	sanitized, err := SanitizeContainerID(containerID)
	rep := ContainerRunReport{
		ContainerID:  containerID,
		SanitizedID:  sanitized,
		Layer1Status: "skipped_disabled",
	}
	if err != nil {
		rep.Errors = append(rep.Errors, err.Error())
		return rep
	}

	containerDir := filepath.Join(s.cfg.MemoryDir, sanitized)
	layer1Dir := filepath.Join(containerDir, "layer1")
	layer2Dir := filepath.Join(containerDir, "layer2")
	dailyDir := filepath.Join(layer2Dir, "daily")

	manifest, err := LoadManifest(containerDir, containerID, sanitized)
	if err != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("load manifest: %v", err))
		return rep
	}
	manifestDirty := false

	// 1. Layer 2: process each target date with idempotency check.
	if s.cfg.Layer2Enabled() {
		for _, day := range targetDates {
			records, loadErr := LoadHistoryDay(s.cfg.HistoryDir, containerID, day)
			if loadErr != nil {
				rep.DaysFailed = append(rep.DaysFailed, day)
				rep.Errors = append(rep.Errors, fmt.Sprintf("load history %s: %v", day, loadErr))
				continue
			}
			if len(records) == 0 {
				continue // no history file for this day
			}

			lastMsgID := records[len(records)-1].ID
			dayHash := ComputeDayHash(containerID, day, lastMsgID, len(records), SchemaVersion)
			prevDay, hasPrev := manifest.Days[day]
			if hasPrev && prevDay.Hash == dayHash && (prevDay.Status == DayStatusSummarized || prevDay.Status == DayStatusQuiet) {
				rep.DaysSkippedIdem = append(rep.DaysSkippedIdem, day)
				continue
			}

			// Count new human messages for Layer 1 accumulation tracking.
			humanDelta := countHumanMsgs(records)
			if hasPrev && prevDay.MsgCount > 0 && len(records) >= prevDay.MsgCount {
				// Avoid double-counting previously seen messages on rerun.
				if diff := len(records) - prevDay.MsgCount; diff < humanDelta {
					humanDelta = diff
				}
			}

			sumRes, sumErr := SummarizeDay(ctx, s.client, containerID, day, records, s.cfg, now.Location())
			attempts := prevDay.Attempts + 1
			if sumErr != nil {
				// Fail-closed: preserve any existing daily file and record failed attempt.
				rep.DaysFailed = append(rep.DaysFailed, day)
				rep.Errors = append(rep.Errors, fmt.Sprintf("layer2 %s: %v", day, sumErr))
				manifest.Days[day] = DayManifest{
					Date:          day,
					Hash:          prevDay.Hash, // keep old hash so next run retries
					Status:        DayStatusFailed,
					MsgCount:      len(records),
					LastMsgID:     lastMsgID,
					Attempts:      attempts,
					LastAttemptAt: now.UTC().Format(time.RFC3339),
					LastError:     TruncateRunes(sumErr.Error(), 240),
				}
				manifestDirty = true
				continue
			}

			if sumRes.QuietDay {
				rep.DaysQuiet = append(rep.DaysQuiet, day)
				if !opts.DryRun {
					// Omit/remove day file for quiet days.
					_ = os.Remove(filepath.Join(dailyDir, day+".md"))
				}
				manifest.Days[day] = DayManifest{
					Date:          day,
					Hash:          dayHash,
					Status:        DayStatusQuiet,
					MsgCount:      len(records),
					LastMsgID:     lastMsgID,
					ItemCount:     0,
					Attempts:      attempts,
					LastAttemptAt: now.UTC().Format(time.RFC3339),
				}
				manifest.Layer1HumanMsgsSince += humanDelta
				manifestDirty = true
				continue
			}

			dailyPath := filepath.Join(dailyDir, day+".md")
			if !opts.DryRun {
				if err := WriteFileAtomic(dailyPath, []byte(sumRes.RenderedContent)); err != nil {
					rep.DaysFailed = append(rep.DaysFailed, day)
					rep.Errors = append(rep.Errors, fmt.Sprintf("write daily %s: %v", day, err))
					continue
				}
			}
			rep.DaysProcessed = append(rep.DaysProcessed, day)
			manifest.Days[day] = DayManifest{
				Date:          day,
				Hash:          dayHash,
				Status:        DayStatusSummarized,
				MsgCount:      len(records),
				LastMsgID:     lastMsgID,
				ItemCount:     len(sumRes.Items),
				Attempts:      attempts,
				LastAttemptAt: now.UTC().Format(time.RFC3339),
			}
			manifest.Layer1HumanMsgsSince += humanDelta
			manifestDirty = true
		}

		// Weekly compaction (days 8..30) and >30d pruning.
		compacted, pruned, cerr := CompactAndPruneLayer2(layer2Dir, now, s.cfg.Layer2, opts.DryRun)
		if cerr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("compact/prune: %v", cerr))
		} else {
			rep.CompactedWeeks = compacted
			rep.PrunedFiles = len(pruned)
		}
	}

	// 2. Layer 1: deterministic stats + periodic LLM persona synthesis.
	if s.cfg.Layer1Enabled() {
		status, l1Err := s.maybeRunLayer1(ctx, containerID, layer1Dir, manifest, targetDates, now, opts)
		rep.Layer1Status = status
		if l1Err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("layer1: %v", l1Err))
			manifest.Layer1Attempts++
			manifest.Layer1LastError = TruncateRunes(l1Err.Error(), 240)
			manifestDirty = true
		} else if status == "updated" {
			manifest.LastLayer1At = now.UTC().Format(time.RFC3339)
			manifest.Layer1HumanMsgsSince = 0
			manifest.Layer1Attempts = 0
			manifest.Layer1LastError = ""
			manifestDirty = true
		}
	}

	// 3. Phase 0 combined memory.md render (<= 3,200 runes).
	if !opts.DryRun {
		combinedMD, merr := RenderCombinedMemoryMarkdown(containerDir, s.cfg.Layer2.DailyWindowDays, s.cfg.Layer2.MaxCombinedMemoryRunes)
		if merr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("render memory.md: %v", merr))
		} else if combinedMD != "" {
			if err := WriteFileAtomic(filepath.Join(containerDir, "memory.md"), []byte(combinedMD)); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("write memory.md: %v", err))
			} else {
				rep.MemoryMDUpdated = true
			}
		}
	}

	// 4. Persist manifest.json atomically.
	if !opts.DryRun && (manifestDirty || fileMissing(filepath.Join(containerDir, "manifest.json"))) {
		if err := SaveManifest(containerDir, manifest, now); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("save manifest: %v", err))
		}
	}

	return rep
}

func (s *Summarizer) maybeRunLayer1(
	ctx context.Context,
	containerID string,
	layer1Dir string,
	manifest *Manifest,
	targetDates []string,
	now time.Time,
	opts RunOptions,
) (string, error) {
	isSupport := s.cfg.IsSupportMode(containerID)
	supportToneOnly := false
	if isSupport {
		if s.cfg.SupportModeLayer1Policy == "skip" {
			return "skipped_support_mode", nil
		}
		supportToneOnly = true
	}

	// Load recent window history records for profiling & sampling.
	windowDays := s.cfg.Layer2.DailyWindowDays
	if windowDays <= 0 {
		windowDays = DefaultDailyWindowDays
	}
	daySet := map[string]bool{}
	for _, d := range targetDates {
		daySet[d] = true
	}
	// Also include rolling window ending at max(targetDates) or yesterday.
	anchor := now
	if len(targetDates) > 0 {
		if parsed, err := time.ParseInLocation("2006-01-02", targetDates[len(targetDates)-1], now.Location()); err == nil {
			anchor = parsed
		}
	}
	for i := 0; i < windowDays; i++ {
		daySet[anchor.AddDate(0, 0, -i).Format("2006-01-02")] = true
	}
	daysToLoad := mapKeysSorted(daySet)

	var allRecords []HistoryRecord
	var sampledDays []string
	for _, day := range daysToLoad {
		recs, err := LoadHistoryDay(s.cfg.HistoryDir, containerID, day)
		if err != nil || len(recs) == 0 {
			continue
		}
		allRecords = append(allRecords, recs...)
		sampledDays = append(sampledDays, day)
	}
	if len(allRecords) == 0 {
		return "skipped_sample_gate", nil
	}

	var since time.Time
	if len(sampledDays) > 0 {
		if t, err := time.ParseInLocation("2006-01-02", sampledDays[0], now.Location()); err == nil {
			since = t
		}
	}
	monStats, _ := LoadMonitorStats(s.cfg.MonitorFeedPath, containerID, since, now.Add(24*time.Hour))

	sampledFrom, sampledTo := "", ""
	if len(sampledDays) > 0 {
		sort.Strings(sampledDays)
		sampledFrom = sampledDays[0]
		sampledTo = sampledDays[len(sampledDays)-1]
	}
	stats := ComputeGroupStats(allRecords, monStats, len(sampledDays), sampledFrom, sampledTo, now.Location())

	// Trigger check: days_since >= MinDaysBetween || new_human_msgs >= MinNewHumanMsgs || ForceLayer1.
	triggered := opts.ForceLayer1
	if !triggered {
		lastTime, hasLast := manifest.LastLayer1Time()
		if !hasLast {
			triggered = true
		} else {
			daysSince := now.Sub(lastTime).Hours() / 24.0
			if daysSince >= float64(s.cfg.Layer1.MinDaysBetween) ||
				manifest.Layer1HumanMsgsSince >= s.cfg.Layer1.MinNewHumanMsgs {
				triggered = true
			}
		}
	}
	if !triggered {
		return "skipped_cadence", nil
	}

	// Minimum sample gate (skipped when ForceLayer1 is explicitly set for testing/manual runs).
	if !opts.ForceLayer1 {
		if stats.HumanMessages < s.cfg.Layer1.MinSampleHumanMsgs || stats.UniqueSpeakers < s.cfg.Layer1.MinUniqueSpeakers {
			return "skipped_sample_gate", nil
		}
	} else if stats.HumanMessages == 0 {
		return "skipped_sample_gate", nil
	}

	prev, err := LoadPersonaProfile(layer1Dir)
	if err != nil {
		// Corrupt persona.json should not crash; fail-closed on write only if synthesis fails.
		prev = nil
	}
	locked := s.cfg.LockedRulesFor(containerID)

	merged, renderedMD, err := SynthesizeLayer1(ctx, s.client, prev, allRecords, stats, locked, containerID, now, s.cfg, supportToneOnly)
	if err != nil {
		return "failed", err
	}

	if opts.DryRun {
		return "dry_run_ready", nil
	}
	if err := SavePersona(layer1Dir, *merged, renderedMD, s.cfg.Layer1.KeepSnapshots, now); err != nil {
		return "failed", err
	}
	return "updated", nil
}

func countHumanMsgs(records []HistoryRecord) int {
	n := 0
	for _, r := range records {
		if !r.IsEcho && strings.TrimSpace(r.Content) != "" {
			n++
		}
	}
	return n
}

func fileMissing(path string) bool {
	_, err := os.Stat(path)
	return os.IsNotExist(err)
}
