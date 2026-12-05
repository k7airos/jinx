package memorysummarizer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"jinx/internal/contracts"
)

const (
	SchemaVersion = 1

	DefaultTimeoutSec           = 60
	DefaultTemperature          = 0.2
	DefaultMaxTokens            = 1200
	DefaultMaxRetries           = 3
	DefaultRetryBaseDelayMs     = 1000
	DefaultMinDaysBetween       = 3
	DefaultMinNewHumanMsgs      = 150
	DefaultMinSampleHumanMsgs   = 50
	DefaultMinUniqueSpeakers    = 3
	DefaultMaxSampleMsgs        = 80
	DefaultMaxPerSpeakerShare   = 0.20
	DefaultMaxMutationRatio     = 0.30
	DefaultPromoteMinDays       = 2
	DefaultPromoteMinSpeakers   = 3
	DefaultMaxPersonaRunes      = 800
	DefaultKeepSnapshots        = 5
	DefaultTopK                 = 8
	MinTopK                     = 5
	MaxTopK                     = 12
	DefaultMaxItemRunes         = 120
	DefaultMaxDailyBytes        = 1500
	DefaultMinNonNoiseMsgs      = 10
	DefaultChunkRunes           = 12000
	DefaultMaxChunksPerDay      = 3
	DefaultDailyWindowDays      = 7
	DefaultWeeklyTopK           = 6
	DefaultMaxWeeklyRunes       = 1000
	DefaultArchiveRetentionDays = 30
	DefaultMaxCombinedRunes     = 3200
	DefaultDailyTime            = "03:30"
	DefaultWakeCatchupDays      = 3
	DefaultMaxConcurrency       = 2
)

// Config defines all runtime settings for jinx-memory-summarizer.
type Config struct {
	HistoryDir              string              `json:"history_dir"`
	MonitorFeedPath         string              `json:"monitor_feed_path,omitempty"`
	MemoryDir               string              `json:"memory_dir"`
	Containers              []string            `json:"containers,omitempty"`
	SupportModeGroups       []string            `json:"support_mode_groups,omitempty"`
	SupportModeLayer1Policy string              `json:"support_mode_layer1_policy,omitempty"` // "skip" (default) | "tone_only"
	LockedRules             map[string][]string `json:"locked_rules,omitempty"`
	LLM                     LLMConfig           `json:"llm"`
	Layer1                  Layer1Config        `json:"layer1"`
	Layer2                  Layer2Config        `json:"layer2"`
	Schedule                ScheduleConfig      `json:"schedule"`
}

// LLMConfig configures the stateless LLM invocation endpoint (no resident local model).
type LLMConfig struct {
	Provider         string   `json:"provider"` // "jinx_agent" | "openai"
	BaseURL          string   `json:"base_url"`
	Model            string   `json:"model"`
	AuthTokenEnv     string   `json:"auth_token_env,omitempty"`
	TimeoutSec       int      `json:"timeout_sec,omitempty"`
	Temperature      *float64 `json:"temperature,omitempty"`
	MaxTokens        int      `json:"max_tokens,omitempty"`
	MaxRetries       *int     `json:"max_retries,omitempty"`
	RetryBaseDelayMs int      `json:"retry_base_delay_ms,omitempty"`
}

// Layer1Config configures group persona / style profiling and synthesis.
type Layer1Config struct {
	Enabled            *bool   `json:"enabled,omitempty"`
	MinDaysBetween     int     `json:"min_days_between,omitempty"`
	MinNewHumanMsgs    int     `json:"min_new_human_msgs,omitempty"`
	MinSampleHumanMsgs int     `json:"min_sample_human_msgs,omitempty"`
	MinUniqueSpeakers  int     `json:"min_unique_speakers,omitempty"`
	MaxSampleMsgs      int     `json:"max_sample_msgs,omitempty"`
	MaxPerSpeakerShare float64 `json:"max_per_speaker_share,omitempty"`
	MaxMutationRatio   float64 `json:"max_mutation_ratio,omitempty"`
	PromoteMinDays     int     `json:"promote_min_days,omitempty"`
	PromoteMinSpeakers int     `json:"promote_min_speakers,omitempty"`
	MaxPersonaRunes    int     `json:"max_persona_runes,omitempty"`
	KeepSnapshots      int     `json:"keep_snapshots,omitempty"`
}

// Layer2Config configures daily bounded high-value memory and weekly compaction.
type Layer2Config struct {
	Enabled                *bool `json:"enabled,omitempty"`
	TopK                   int   `json:"top_k,omitempty"`
	MaxItemRunes           int   `json:"max_item_runes,omitempty"`
	MaxDailyBytes          int   `json:"max_daily_bytes,omitempty"`
	MinNonNoiseMsgs        int   `json:"min_non_noise_msgs,omitempty"`
	ChunkRunes             int   `json:"chunk_runes,omitempty"`
	MaxChunksPerDay        int   `json:"max_chunks_per_day,omitempty"`
	DailyWindowDays        int   `json:"daily_window_days,omitempty"`
	WeeklyTopK             int   `json:"weekly_top_k,omitempty"`
	MaxWeeklyRunes         int   `json:"max_weekly_runes,omitempty"`
	ArchiveRetentionDays   int   `json:"archive_retention_days,omitempty"`
	MaxCombinedMemoryRunes int   `json:"max_combined_memory_runes,omitempty"`
}

// ScheduleConfig configures daemon cron timing and concurrency.
type ScheduleConfig struct {
	DailyTime       string `json:"daily_time,omitempty"` // "HH:MM" local 24h time
	WakeCatchupDays int    `json:"wake_catchup_days,omitempty"`
	MaxConcurrency  int    `json:"max_concurrency,omitempty"`
}

// LoadConfig reads, defaults, and validates a JSON configuration file.
func LoadConfig(path string) (Config, error) {
	data, err := ReadRegularFile(path, 2<<20)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg Config
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.ApplyDefaultsAndValidate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// ApplyDefaultsAndValidate fills omitted defaults and validates all fields.
func (c *Config) ApplyDefaultsAndValidate() error {
	c.HistoryDir = strings.TrimSpace(c.HistoryDir)
	c.MonitorFeedPath = strings.TrimSpace(c.MonitorFeedPath)
	c.MemoryDir = strings.TrimSpace(c.MemoryDir)

	if c.HistoryDir == "" || !filepath.IsAbs(c.HistoryDir) {
		return errors.New("history_dir must be a non-empty absolute path")
	}
	if c.MemoryDir == "" || !filepath.IsAbs(c.MemoryDir) {
		return errors.New("memory_dir must be a non-empty absolute path")
	}
	if c.MonitorFeedPath != "" && !filepath.IsAbs(c.MonitorFeedPath) {
		return errors.New("monitor_feed_path must be an absolute path when set")
	}

	c.SupportModeLayer1Policy = strings.ToLower(strings.TrimSpace(c.SupportModeLayer1Policy))
	if c.SupportModeLayer1Policy == "" {
		c.SupportModeLayer1Policy = "skip"
	}
	if c.SupportModeLayer1Policy != "skip" && c.SupportModeLayer1Policy != "tone_only" {
		return fmt.Errorf("support_mode_layer1_policy must be \"skip\" or \"tone_only\", got %q", c.SupportModeLayer1Policy)
	}

	// LLM defaults & validation
	c.LLM.Provider = strings.ToLower(strings.TrimSpace(c.LLM.Provider))
	if c.LLM.Provider != "jinx_agent" && c.LLM.Provider != "openai" {
		return fmt.Errorf("llm.provider must be \"jinx_agent\" or \"openai\", got %q", c.LLM.Provider)
	}
	c.LLM.BaseURL = strings.TrimSpace(c.LLM.BaseURL)
	if c.LLM.BaseURL == "" {
		return errors.New("llm.base_url is required")
	}
	parsedURL, err := url.Parse(c.LLM.BaseURL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return fmt.Errorf("llm.base_url must be a valid http(s) URL, got %q", c.LLM.BaseURL)
	}
	c.LLM.Model = strings.TrimSpace(c.LLM.Model)
	if c.LLM.Model == "" {
		return errors.New("llm.model is required")
	}
	if c.LLM.TimeoutSec <= 0 {
		c.LLM.TimeoutSec = DefaultTimeoutSec
	}
	if c.LLM.TimeoutSec < 5 || c.LLM.TimeoutSec > 300 {
		return fmt.Errorf("llm.timeout_sec must be in [5, 300], got %d", c.LLM.TimeoutSec)
	}
	if c.LLM.Temperature == nil {
		t := DefaultTemperature
		c.LLM.Temperature = &t
	}
	if *c.LLM.Temperature < 0 || *c.LLM.Temperature > 1 {
		return fmt.Errorf("llm.temperature must be in [0, 1], got %v", *c.LLM.Temperature)
	}
	if c.LLM.MaxTokens <= 0 {
		c.LLM.MaxTokens = DefaultMaxTokens
	}
	if c.LLM.MaxTokens < 128 || c.LLM.MaxTokens > 8192 {
		return fmt.Errorf("llm.max_tokens must be in [128, 8192], got %d", c.LLM.MaxTokens)
	}
	if c.LLM.MaxRetries == nil {
		r := DefaultMaxRetries
		c.LLM.MaxRetries = &r
	}
	if *c.LLM.MaxRetries < 0 || *c.LLM.MaxRetries > 5 {
		return fmt.Errorf("llm.max_retries must be in [0, 5], got %d", *c.LLM.MaxRetries)
	}
	if c.LLM.RetryBaseDelayMs <= 0 {
		c.LLM.RetryBaseDelayMs = DefaultRetryBaseDelayMs
	}

	// Layer1 defaults & validation
	if c.Layer1.Enabled == nil {
		b := true
		c.Layer1.Enabled = &b
	}
	if c.Layer1.MinDaysBetween <= 0 {
		c.Layer1.MinDaysBetween = DefaultMinDaysBetween
	}
	if c.Layer1.MinNewHumanMsgs <= 0 {
		c.Layer1.MinNewHumanMsgs = DefaultMinNewHumanMsgs
	}
	if c.Layer1.MinSampleHumanMsgs <= 0 {
		c.Layer1.MinSampleHumanMsgs = DefaultMinSampleHumanMsgs
	}
	if c.Layer1.MinUniqueSpeakers <= 0 {
		c.Layer1.MinUniqueSpeakers = DefaultMinUniqueSpeakers
	}
	if c.Layer1.MaxSampleMsgs <= 0 {
		c.Layer1.MaxSampleMsgs = DefaultMaxSampleMsgs
	}
	if c.Layer1.MaxPerSpeakerShare <= 0 {
		c.Layer1.MaxPerSpeakerShare = DefaultMaxPerSpeakerShare
	}
	if c.Layer1.MaxPerSpeakerShare > 1 {
		return fmt.Errorf("layer1.max_per_speaker_share must be in (0, 1], got %v", c.Layer1.MaxPerSpeakerShare)
	}
	if c.Layer1.MaxMutationRatio <= 0 {
		c.Layer1.MaxMutationRatio = DefaultMaxMutationRatio
	}
	if c.Layer1.MaxMutationRatio > 1 {
		return fmt.Errorf("layer1.max_mutation_ratio must be in (0, 1], got %v", c.Layer1.MaxMutationRatio)
	}
	if c.Layer1.PromoteMinDays <= 0 {
		c.Layer1.PromoteMinDays = DefaultPromoteMinDays
	}
	if c.Layer1.PromoteMinSpeakers <= 0 {
		c.Layer1.PromoteMinSpeakers = DefaultPromoteMinSpeakers
	}
	if c.Layer1.MaxPersonaRunes <= 0 {
		c.Layer1.MaxPersonaRunes = DefaultMaxPersonaRunes
	}
	if c.Layer1.KeepSnapshots <= 0 {
		c.Layer1.KeepSnapshots = DefaultKeepSnapshots
	}

	// Layer2 defaults & validation
	if c.Layer2.Enabled == nil {
		b := true
		c.Layer2.Enabled = &b
	}
	if c.Layer2.TopK == 0 {
		c.Layer2.TopK = DefaultTopK
	}
	if c.Layer2.TopK < MinTopK || c.Layer2.TopK > MaxTopK {
		return fmt.Errorf("layer2.top_k must be in [%d, %d], got %d", MinTopK, MaxTopK, c.Layer2.TopK)
	}
	if c.Layer2.MaxItemRunes <= 0 {
		c.Layer2.MaxItemRunes = DefaultMaxItemRunes
	}
	if c.Layer2.MaxDailyBytes <= 0 {
		c.Layer2.MaxDailyBytes = DefaultMaxDailyBytes
	}
	if c.Layer2.MinNonNoiseMsgs <= 0 {
		c.Layer2.MinNonNoiseMsgs = DefaultMinNonNoiseMsgs
	}
	if c.Layer2.ChunkRunes <= 0 {
		c.Layer2.ChunkRunes = DefaultChunkRunes
	}
	if c.Layer2.MaxChunksPerDay <= 0 {
		c.Layer2.MaxChunksPerDay = DefaultMaxChunksPerDay
	}
	if c.Layer2.DailyWindowDays <= 0 {
		c.Layer2.DailyWindowDays = DefaultDailyWindowDays
	}
	if c.Layer2.WeeklyTopK <= 0 {
		c.Layer2.WeeklyTopK = DefaultWeeklyTopK
	}
	if c.Layer2.MaxWeeklyRunes <= 0 {
		c.Layer2.MaxWeeklyRunes = DefaultMaxWeeklyRunes
	}
	if c.Layer2.ArchiveRetentionDays <= 0 {
		c.Layer2.ArchiveRetentionDays = DefaultArchiveRetentionDays
	}
	if c.Layer2.MaxCombinedMemoryRunes <= 0 {
		c.Layer2.MaxCombinedMemoryRunes = DefaultMaxCombinedRunes
	}

	// Schedule defaults & validation
	c.Schedule.DailyTime = strings.TrimSpace(c.Schedule.DailyTime)
	if c.Schedule.DailyTime == "" {
		c.Schedule.DailyTime = DefaultDailyTime
	}
	if _, _, err := ParseDailyTime(c.Schedule.DailyTime); err != nil {
		return fmt.Errorf("schedule.daily_time: %w", err)
	}
	if c.Schedule.WakeCatchupDays <= 0 {
		c.Schedule.WakeCatchupDays = DefaultWakeCatchupDays
	}
	if c.Schedule.MaxConcurrency <= 0 {
		c.Schedule.MaxConcurrency = DefaultMaxConcurrency
	}
	if c.Schedule.MaxConcurrency > 8 {
		c.Schedule.MaxConcurrency = 8
	}

	return nil
}

// ParseDailyTime parses an "HH:MM" 24-hour local clock string.
func ParseDailyTime(s string) (int, int, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, 0, fmt.Errorf("invalid HH:MM time %q", s)
	}
	return t.Hour(), t.Minute(), nil
}

// SanitizeContainerID converts a container ID using JINX's canonical SanitizeProfileSuffix
// and rejects unsafe path traversal outputs.
func SanitizeContainerID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errors.New("empty container id")
	}
	s := contracts.SanitizeProfileSuffix(id)
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `/\`) || strings.Contains(s, "..") {
		return "", fmt.Errorf("unsafe sanitized container id %q from %q", s, id)
	}
	return s, nil
}

// IsSupportMode reports whether containerID is listed in SupportModeGroups.
func (c Config) IsSupportMode(containerID string) bool {
	wantSanitized, err := SanitizeContainerID(containerID)
	if err != nil {
		return false
	}
	for _, g := range c.SupportModeGroups {
		if strings.TrimSpace(g) == containerID {
			return true
		}
		if gs, err := SanitizeContainerID(g); err == nil && gs == wantSanitized {
			return true
		}
	}
	return false
}

// LockedRulesFor returns operator-locked rules for containerID (matching raw or sanitized key).
func (c Config) LockedRulesFor(containerID string) []string {
	if len(c.LockedRules) == 0 {
		return nil
	}
	wantSanitized, err := SanitizeContainerID(containerID)
	if err != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(rules []string) {
		for _, r := range rules {
			r = strings.TrimSpace(r)
			if r != "" && !seen[r] {
				seen[r] = true
				out = append(out, r)
			}
		}
	}
	if rules, ok := c.LockedRules[containerID]; ok {
		add(rules)
	}
	for k, rules := range c.LockedRules {
		if k == containerID {
			continue
		}
		if ks, err := SanitizeContainerID(k); err == nil && ks == wantSanitized {
			add(rules)
		}
	}
	return out
}

// Layer1Enabled returns whether Layer 1 summarization is enabled.
func (c Config) Layer1Enabled() bool {
	return c.Layer1.Enabled == nil || *c.Layer1.Enabled
}

// Layer2Enabled returns whether Layer 2 summarization is enabled.
func (c Config) Layer2Enabled() bool {
	return c.Layer2.Enabled == nil || *c.Layer2.Enabled
}

// EnsureDirPrivate creates dir (and parents) with 0700 permissions and rejects symlinks.
func EnsureDirPrivate(dir string) error {
	if fi, err := os.Lstat(dir); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink directory %s", dir)
		}
		if !fi.IsDir() {
			return fmt.Errorf("path is not a directory: %s", dir)
		}
		return os.Chmod(dir, 0700)
	}
	return os.MkdirAll(dir, 0700)
}
