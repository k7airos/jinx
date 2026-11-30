package console

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jinx/internal/connector"
	"jinx/internal/contracts"
)

type MonitorSourceMessage struct {
	ID         string `json:"id"`
	SenderName string `json:"sender_name"`
	Content    string `json:"content"`
	Timestamp  int64  `json:"timestamp"`
}

type MonitorItem struct {
	ID                string                 `json:"id"`
	RunID             string                 `json:"run_id,omitempty"`
	OccurredAt        time.Time              `json:"occurred_at"`
	Platform          string                 `json:"platform"`
	SourceContainerID string                 `json:"source_container_id"`
	TargetContainerID string                 `json:"target_container_id"`
	ContainerName     string                 `json:"container_name"`
	SourceURL         string                 `json:"source_url,omitempty"`
	Trigger           string                 `json:"trigger"`
	Category          string                 `json:"category"`
	Outcome           string                 `json:"outcome"`
	Delivery          string                 `json:"delivery"`
	Useful            bool                   `json:"useful"`
	Highlight         bool                   `json:"highlight"`
	Reason            string                 `json:"reason,omitempty"`
	Messages          []MonitorSourceMessage `json:"messages"`
	ReplyText         string                 `json:"reply_text,omitempty"`
}

type MonitorKPI struct {
	SentCount      int64 `json:"sent_count"`
	DryRunCount    int64 `json:"dry_run_count"`
	FetchedCount   int64 `json:"fetched_count"`
	UsefulCount    int64 `json:"useful_count"`
	ForwardedCount int64 `json:"forwarded_count"`
	AlertCount     int   `json:"alert_count"`
	ActiveTargets  int   `json:"active_targets"`
	GlobalPaused   bool  `json:"global_paused"`
}

type PlatformSummary struct {
	Platform          string     `json:"platform"`
	Label             string     `json:"label"`
	Online            bool       `json:"online"`
	DryRun            *bool      `json:"dry_run"`
	Configured        bool       `json:"configured"`
	StatusText        string     `json:"status_text"`
	Fetched           int64      `json:"fetched"`
	Useful            int64      `json:"useful"`
	Replied           int64      `json:"replied"`
	DryRunCount       int64      `json:"dry_run_count"`
	TargetCount       int        `json:"target_count"`
	ActiveTargetCount int        `json:"active_target_count"`
	LastActiveAt      *time.Time `json:"last_active_at"`
	AlertReason       string     `json:"alert_reason,omitempty"`
}

type MonitorAlert struct {
	ID            string    `json:"id"`
	Code          string    `json:"code"`
	Title         string    `json:"title"`
	Summary       string    `json:"summary"`
	Severity      string    `json:"severity"`
	OccurredAt    time.Time `json:"occurred_at"`
	TargetKind    string    `json:"target_kind,omitempty"`
	TargetID      string    `json:"target_id,omitempty"`
	ContainerName string    `json:"container_name,omitempty"`
	Acknowledged  bool      `json:"acknowledged"`
	Revision      string    `json:"revision,omitempty"`
}

type MonitorOverview struct {
	Range        string            `json:"range"`
	ObservedAt   time.Time         `json:"observed_at"`
	KPI          MonitorKPI        `json:"kpi"`
	Platforms    []PlatformSummary `json:"platforms"`
	RecentItems  []MonitorItem     `json:"recent_items"`
	Highlights   []MonitorItem     `json:"highlights"`
	Alerts       []MonitorAlert    `json:"alerts"`
	GlobalPaused bool              `json:"global_paused"`
}

type MonitorFeedPage struct {
	Items      []MonitorItem `json:"items"`
	Total      int           `json:"total"`
	Range      string        `json:"range"`
	ObservedAt time.Time     `json:"observed_at"`
}

type MonitorTargetStats struct {
	Fetched      int64      `json:"fetched"`
	Useful       int64      `json:"useful"`
	Replied      int64      `json:"replied"`
	DryRun       int64      `json:"dry_run"`
	Forwarded    int64      `json:"forwarded"`
	Failed       int64      `json:"failed"`
	LastActiveAt *time.Time `json:"last_active_at,omitempty"`
}

type MonitorRuleSummary struct {
	TargetLabel        string   `json:"target_label,omitempty"`
	MentionOnly        bool     `json:"mention_only"`
	Tone               string   `json:"tone,omitempty"`
	ResponseGoal       string   `json:"response_goal,omitempty"`
	Scenario           string   `json:"scenario,omitempty"`
	PromoKeywords      []string `json:"promo_keywords"`
	KeywordBlocklist   []string `json:"keyword_blocklist"`
	BlockedSenderIDs   []string `json:"blocked_sender_ids"`
	MaxReplyRunes      int      `json:"max_reply_runes"`
	ReplyWindowSec     int      `json:"reply_window_sec"`
	MaxRepliesInWindow int      `json:"max_replies_in_window"`
	PromoDailyCap      int      `json:"promo_daily_cap"`
	PromoShadow        bool     `json:"promo_shadow"`
	Skills             []string `json:"skills"`
	Tools              []string `json:"tools"`
	KnowledgeBases     []string `json:"knowledge_bases"`
}

type MonitorTarget struct {
	ContainerID      string              `json:"container_id"`
	Platform         string              `json:"platform"`
	Name             string              `json:"name"`
	URL              string              `json:"url,omitempty"`
	Source           string              `json:"source,omitempty"`
	ScrapingEnabled  bool                `json:"scraping_enabled"`
	AutoReplyEnabled bool                `json:"auto_reply_enabled"`
	Paused           bool                `json:"paused"`
	DryRun           bool                `json:"dry_run"`
	StatsToday       MonitorTargetStats  `json:"stats_today"`
	StatsTotal       MonitorTargetStats  `json:"stats_total"`
	LastActiveAt     *time.Time          `json:"last_active_at,omitempty"`
	Rule             *MonitorRuleSummary `json:"rule,omitempty"`
	CanToggleScrape  bool                `json:"can_toggle_scrape"`
	CanToggleReply   bool                `json:"can_toggle_reply"`
	CanDelete        bool                `json:"can_delete"`
}

type MonitorTargetsView struct {
	Targets       []MonitorTarget                `json:"targets"`
	SearchTargets []connector.SearchTargetStatus `json:"search_targets"`
	ForwardRules  []map[string]any               `json:"forward_rules"`
	GlobalPaused  bool                           `json:"global_paused"`
	ObservedAt    time.Time                      `json:"observed_at"`
}

type MonitorTargetToggleInput struct {
	RequestID   string         `json:"request_id"`
	ContainerID string         `json:"container_id,omitempty"`
	Platform    string         `json:"platform,omitempty"`
	Action      string         `json:"action"`
	Enabled     *bool          `json:"enabled,omitempty"`
	DryRun      *bool          `json:"dry_run,omitempty"`
	Label       string         `json:"label,omitempty"`
	URL         string         `json:"url,omitempty"`
	RulePatch   map[string]any `json:"rule_patch,omitempty"`
}

type MonitorTargetToggleResult struct {
	OK          bool           `json:"ok"`
	ContainerID string         `json:"container_id"`
	Platform    string         `json:"platform"`
	Action      string         `json:"action"`
	Persisted   bool           `json:"persisted"`
	Summary     string         `json:"summary"`
	Target      *MonitorTarget `json:"target,omitempty"`
}

type dispatcherDailyContainerStats struct {
	Platform     string     `json:"platform"`
	ContainerID  string     `json:"container_id"`
	Name         string     `json:"name,omitempty"`
	SourceURL    string     `json:"source_url,omitempty"`
	Received     int64      `json:"received"`
	Useful       int64      `json:"useful"`
	Replied      int64      `json:"replied"`
	DryRun       int64      `json:"dry_run"`
	Forwarded    int64      `json:"forwarded"`
	Failed       int64      `json:"failed"`
	LastActiveAt *time.Time `json:"last_active_at,omitempty"`
}

type dispatcherMonitorSummary struct {
	Range          string                                    `json:"range"`
	TotalReceived  int64                                     `json:"total_received"`
	TotalUseful    int64                                     `json:"total_useful"`
	TotalReplied   int64                                     `json:"total_replied"`
	TotalDryRun    int64                                     `json:"total_dry_run"`
	TotalForwarded int64                                     `json:"total_forwarded"`
	TotalFailed    int64                                     `json:"total_failed"`
	TotalUnknown   int64                                     `json:"total_unknown"`
	ByPlatform     map[string]*dispatcherDailyContainerStats `json:"by_platform"`
	ByContainer    map[string]*dispatcherDailyContainerStats `json:"by_container"`
}

type dispatcherMonitorFeed struct {
	Items []MonitorItem `json:"items"`
	Total int           `json:"total"`
	Range string        `json:"range"`
}

type relayGroupInfo struct {
	GroupID      string    `json:"group_id"`
	GroupName    string    `json:"group_name"`
	IsMonitored  bool      `json:"is_monitored"`
	IsExposed    bool      `json:"is_exposed"`
	MessageCount int64     `json:"message_count"`
	ForwardCount int64     `json:"forward_count"`
	LastActiveAt time.Time `json:"last_active_at"`
}

type monitorScopeControl struct {
	Paused    bool      `json:"paused"`
	Revision  string    `json:"revision"`
	Boundary  uint64    `json:"boundary"`
	ChangedAt time.Time `json:"changedAt"`
}

type monitorControlSnapshot struct {
	Revision string                         `json:"revision"`
	Global   monitorScopeControl            `json:"global"`
	Groups   map[string]monitorScopeControl `json:"groups"`
}

var allowedMonitorRulePatchFields = map[string]string{
	"target":                "target",
	"target_label":          "target",
	"mention_only":          "mention_only",
	"tone":                  "tone",
	"response_goal":         "response_goal",
	"scenario":              "scenario",
	"promo_keywords":        "promo_keywords",
	"keyword_blocklist":     "keyword_blocklist",
	"blocked_sender_ids":    "blocked_sender_ids",
	"max_reply_runes":       "max_reply_runes",
	"reply_window_sec":      "reply_window_sec",
	"max_replies_in_window": "max_replies_in_window",
	"promo_daily_cap":       "promo_daily_cap",
	"promo_shadow":          "promo_shadow",
	"skills":                "skills",
	"tools":                 "tools",
	"knowledge_bases":       "knowledge_bases",
	"dry_run":               "dry_run",
	"decision_context":      "decision_context",
	"sensitive_criteria":    "sensitive_criteria",
	"noise_criteria":        "noise_criteria",
	"safe_criteria":         "safe_criteria",
	"decision_threshold":    "decision_threshold",
}

func normalizeMonitorRange(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "today", nil
	}
	switch trimmed {
	case "today", "7d", "all":
		return trimmed, nil
	default:
		return "", failure("validation", "range must be today, 7d, or all")
	}
}

func platformOfContainer(containerID string) string {
	trimmed := strings.TrimSpace(containerID)
	if trimmed == "" {
		return ""
	}
	if p, _, ok := contracts.ParseContainerID(trimmed); ok {
		return string(p)
	}
	if strings.HasSuffix(trimmed, "@chatroom") {
		return string(contracts.PlatformWeChat)
	}
	if prefix, _, found := strings.Cut(trimmed, ":"); found && prefix != "" {
		return strings.ToLower(strings.TrimSpace(prefix))
	}
	return string(contracts.PlatformWeChat)
}

func platformDisplayLabel(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "wechat":
		return "微信群"
	case "bilibili":
		return "B站"
	case "v2ex":
		return "V2EX"
	case "web":
		return "Web"
	case "zhihu":
		return "知乎"
	case "xiaohongshu":
		return "小红书"
	default:
		return platform
	}
}

func platformSortOrder(platform string) int {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "wechat":
		return 0
	case "bilibili":
		return 1
	case "v2ex":
		return 2
	case "web":
		return 3
	default:
		return 10
	}
}

func shortContainerID(containerID string) string {
	trimmed := strings.TrimSpace(containerID)
	if trimmed == "" {
		return ""
	}
	if strings.HasSuffix(trimmed, "@chatroom") {
		base := strings.TrimSuffix(trimmed, "@chatroom")
		if utf8.RuneCountInString(base) > 12 {
			runes := []rune(base)
			return string(runes[:8]) + "…"
		}
		return base
	}
	if _, rest, found := strings.Cut(trimmed, ":"); found && rest != "" {
		if utf8.RuneCountInString(rest) > 24 {
			runes := []rune(rest)
			return string(runes[:21]) + "…"
		}
		return rest
	}
	if utf8.RuneCountInString(trimmed) > 24 {
		runes := []rune(trimmed)
		return string(runes[:21]) + "…"
	}
	return trimmed
}

func deriveSourceURL(containerID string) string {
	trimmed := strings.TrimSpace(containerID)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "bilibili:") {
		rest := strings.TrimSpace(trimmed[len("bilibili:"):])
		if strings.HasPrefix(rest, "video:") {
			rest = strings.TrimPrefix(rest, "video:")
		}
		if rest != "" && !strings.ContainsAny(rest, " /?#") {
			candidate := "https://www.bilibili.com/video/" + rest
			if clean := sanitizeTargetURL(candidate); clean != nil {
				return *clean
			}
		}
	}
	if strings.HasPrefix(lower, "v2ex:") {
		rest := strings.TrimSpace(trimmed[len("v2ex:"):])
		switch {
		case strings.HasPrefix(rest, "t:"):
			id := strings.TrimPrefix(rest, "t:")
			if id != "" && !strings.ContainsAny(id, " /?#") {
				candidate := "https://www.v2ex.com/t/" + id
				if clean := sanitizeTargetURL(candidate); clean != nil {
					return *clean
				}
			}
		case strings.HasPrefix(rest, "topic:"):
			id := strings.TrimPrefix(rest, "topic:")
			if id != "" && !strings.ContainsAny(id, " /?#") {
				candidate := "https://www.v2ex.com/t/" + id
				if clean := sanitizeTargetURL(candidate); clean != nil {
					return *clean
				}
			}
		case strings.HasPrefix(rest, "node:"):
			node := strings.TrimPrefix(rest, "node:")
			if node != "" && !strings.ContainsAny(node, " /?#") {
				candidate := "https://www.v2ex.com/go/" + node
				if clean := sanitizeTargetURL(candidate); clean != nil {
					return *clean
				}
			}
		default:
			if _, err := strconv.ParseInt(rest, 10, 64); err == nil {
				candidate := "https://www.v2ex.com/t/" + rest
				if clean := sanitizeTargetURL(candidate); clean != nil {
					return *clean
				}
			}
		}
	}
	return ""
}

func maxTimePtr(a, b *time.Time) *time.Time {
	if a == nil || a.IsZero() {
		if b == nil || b.IsZero() {
			return nil
		}
		ts := b.UTC()
		return &ts
	}
	if b == nil || b.IsZero() {
		ts := a.UTC()
		return &ts
	}
	if b.After(*a) {
		ts := b.UTC()
		return &ts
	}
	ts := a.UTC()
	return &ts
}

func maxInt64(a, b int64) int64 {
	if b > a {
		return b
	}
	return a
}

func (facade *Facade) fetchRelayGroups(ctx context.Context) map[string]relayGroupInfo {
	result := map[string]relayGroupInfo{}
	data, _, status, err := facade.backend.request(ctx, "relay", http.MethodGet, "/api/v1/groups", "", nil)
	if err != nil || status != http.StatusOK {
		return result
	}
	var list []relayGroupInfo
	if json.Unmarshal(data, &list) != nil {
		return result
	}
	for _, g := range list {
		id := strings.TrimSpace(g.GroupID)
		if id == "" {
			continue
		}
		g.GroupID = id
		g.GroupName = strings.TrimSpace(g.GroupName)
		result[id] = g
	}
	return result
}

func (facade *Facade) fetchControlSnapshot(ctx context.Context) *monitorControlSnapshot {
	data, _, status, err := facade.backend.request(ctx, "dispatcher", http.MethodGet, "/api/control/snapshot", "", nil)
	if err != nil || status != http.StatusOK {
		return nil
	}
	var snap monitorControlSnapshot
	if json.Unmarshal(data, &snap) != nil {
		return nil
	}
	if snap.Groups == nil {
		snap.Groups = map[string]monitorScopeControl{}
	}
	return &snap
}

func (facade *Facade) fetchDispatcherMonitorSummary(ctx context.Context, rangeKey string) (dispatcherMonitorSummary, error) {
	path := "/api/v1/monitor/summary?range=" + url.QueryEscape(rangeKey)
	data, _, status, err := facade.backend.request(ctx, "dispatcher", http.MethodGet, path, "", nil)
	if err != nil {
		return dispatcherMonitorSummary{}, err
	}
	if status == http.StatusBadRequest {
		return dispatcherMonitorSummary{}, failure("validation", "Invalid monitor summary range")
	}
	if status != http.StatusOK {
		return dispatcherMonitorSummary{}, failure("unavailable", "Dispatcher monitor summary is unavailable")
	}
	var summary dispatcherMonitorSummary
	if json.Unmarshal(data, &summary) != nil {
		return dispatcherMonitorSummary{}, failure("unavailable", "Dispatcher monitor summary has an invalid shape")
	}
	if summary.Range == "" {
		summary.Range = rangeKey
	}
	if summary.ByPlatform == nil {
		summary.ByPlatform = map[string]*dispatcherDailyContainerStats{}
	}
	if summary.ByContainer == nil {
		summary.ByContainer = map[string]*dispatcherDailyContainerStats{}
	}
	return summary, nil
}

func (facade *Facade) fetchDispatcherMonitorFeed(ctx context.Context, params url.Values) (dispatcherMonitorFeed, error) {
	path := "/api/v1/monitor/feed"
	if encoded := params.Encode(); encoded != "" {
		path += "?" + encoded
	}
	data, _, status, err := facade.backend.request(ctx, "dispatcher", http.MethodGet, path, "", nil)
	if err != nil {
		return dispatcherMonitorFeed{}, err
	}
	if status == http.StatusBadRequest {
		return dispatcherMonitorFeed{}, failure("validation", "Invalid monitor feed query")
	}
	if status != http.StatusOK {
		return dispatcherMonitorFeed{}, failure("unavailable", "Dispatcher monitor feed is unavailable")
	}
	var feed dispatcherMonitorFeed
	if json.Unmarshal(data, &feed) != nil {
		return dispatcherMonitorFeed{}, failure("unavailable", "Dispatcher monitor feed has an invalid shape")
	}
	if feed.Items == nil {
		feed.Items = []MonitorItem{}
	}
	for i := range feed.Items {
		if feed.Items[i].Messages == nil {
			feed.Items[i].Messages = []MonitorSourceMessage{}
		}
	}
	return feed, nil
}

type monitorEnrichment struct {
	relayGroups       map[string]relayGroupInfo
	connectorLabels   map[string]string
	connectorURLs     map[string]string
	dispatcherTargets map[string]string
}

func buildMonitorEnrichment(relayGroups map[string]relayGroupInfo, connectors []ConnectorView, cfg *snapshot) monitorEnrichment {
	e := monitorEnrichment{
		relayGroups:       relayGroups,
		connectorLabels:   map[string]string{},
		connectorURLs:     map[string]string{},
		dispatcherTargets: map[string]string{},
	}
	for _, c := range connectors {
		for _, t := range c.Targets {
			if t.Label != nil && strings.TrimSpace(*t.Label) != "" {
				e.connectorLabels[t.ContainerID] = strings.TrimSpace(*t.Label)
			}
			if t.URL != nil && strings.TrimSpace(*t.URL) != "" {
				e.connectorURLs[t.ContainerID] = strings.TrimSpace(*t.URL)
			}
		}
	}
	if cfg != nil {
		for id, raw := range groups(*cfg) {
			if m, ok := raw.(map[string]any); ok {
				if target, ok := m["target"].(string); ok && strings.TrimSpace(target) != "" {
					e.dispatcherTargets[id] = strings.TrimSpace(target)
				}
			}
		}
	}
	return e
}

func (e monitorEnrichment) resolveName(containerID, fallback string) string {
	if g, ok := e.relayGroups[containerID]; ok && g.GroupName != "" && g.GroupName != containerID {
		return g.GroupName
	}
	if label, ok := e.connectorLabels[containerID]; ok && label != "" && label != containerID {
		return label
	}
	if target, ok := e.dispatcherTargets[containerID]; ok && target != "" && target != containerID {
		return target
	}
	if trimmed := strings.TrimSpace(fallback); trimmed != "" && trimmed != containerID {
		return trimmed
	}
	return shortContainerID(containerID)
}

func (e monitorEnrichment) resolveURL(containerID, fallback string) string {
	if u, ok := e.connectorURLs[containerID]; ok && u != "" {
		return u
	}
	if clean := sanitizeTargetURL(fallback); clean != nil {
		return *clean
	}
	return deriveSourceURL(containerID)
}

func (e monitorEnrichment) enrichItem(item MonitorItem) MonitorItem {
	cid := item.SourceContainerID
	if cid == "" {
		cid = item.TargetContainerID
	}
	if item.Platform == "" {
		item.Platform = platformOfContainer(cid)
	}
	item.ContainerName = e.resolveName(cid, item.ContainerName)
	item.SourceURL = e.resolveURL(cid, item.SourceURL)
	if item.Messages == nil {
		item.Messages = []MonitorSourceMessage{}
	}
	return item
}

func connectorsFromEnvelope(env Envelope) []ConnectorView {
	if items, ok := env.Data.([]ConnectorView); ok {
		return items
	}
	return []ConnectorView{}
}

func servicesFromEnvelope(env Envelope) []ServiceView {
	if items, ok := env.Data.([]ServiceView); ok {
		return items
	}
	return []ServiceView{}
}

func (facade *Facade) MonitorOverview(ctx context.Context, rangeKey string) (MonitorOverview, error) {
	normalizedRange, err := normalizeMonitorRange(rangeKey)
	if err != nil {
		return MonitorOverview{}, err
	}

	summary, err := facade.fetchDispatcherMonitorSummary(ctx, normalizedRange)
	if err != nil {
		return MonitorOverview{}, err
	}

	feedParams := url.Values{}
	feedParams.Set("range", normalizedRange)
	feedParams.Set("limit", "30")
	feed, feedErr := facade.fetchDispatcherMonitorFeed(ctx, feedParams)
	if feedErr != nil {
		feed = dispatcherMonitorFeed{Items: []MonitorItem{}, Range: normalizedRange}
	}

	var cfgPtr *snapshot
	if cfg, cfgErr := facade.backend.config(ctx); cfgErr == nil {
		cfgPtr = &cfg
	}
	relayGroups := facade.fetchRelayGroups(ctx)
	connectors := connectorsFromEnvelope(facade.ListConnectors(ctx))
	services := servicesFromEnvelope(facade.Services(ctx))
	controlSnap := facade.fetchControlSnapshot(ctx)
	traceSnap, traceErr := facade.backend.traceSnapshot(ctx)
	attentionItems := facade.attention(traceSnap, traceErr)

	globalPaused := controlSnap != nil && controlSnap.Global.Paused
	enrichment := buildMonitorEnrichment(relayGroups, connectors, cfgPtr)

	recentItems := make([]MonitorItem, 0, len(feed.Items))
	highlights := []MonitorItem{}
	for _, item := range feed.Items {
		enriched := enrichment.enrichItem(item)
		recentItems = append(recentItems, enriched)
		if enriched.Highlight {
			highlights = append(highlights, enriched)
		}
	}

	serviceByID := map[string]ServiceView{}
	for _, svc := range services {
		serviceByID[svc.ID] = svc
	}
	connectorByPlatform := map[string]ConnectorView{}
	for _, c := range connectors {
		connectorByPlatform[string(c.Platform)] = c
	}

	platformSet := map[string]bool{"wechat": true}
	for p := range summary.ByPlatform {
		if p != "" {
			platformSet[p] = true
		}
	}
	for _, c := range connectors {
		if c.Configured || len(c.Targets) > 0 {
			platformSet[string(c.Platform)] = true
		}
	}
	if cfgPtr != nil {
		for id := range groups(*cfgPtr) {
			if p := platformOfContainer(id); p != "" {
				platformSet[p] = true
			}
		}
	}

	platformNames := make([]string, 0, len(platformSet))
	for p := range platformSet {
		platformNames = append(platformNames, p)
	}
	sort.Slice(platformNames, func(i, j int) bool {
		oi, oj := platformSortOrder(platformNames[i]), platformSortOrder(platformNames[j])
		if oi != oj {
			return oi < oj
		}
		return platformNames[i] < platformNames[j]
	})

	globalDryRun := false
	if cfgPtr != nil {
		if bridge, ok := cfgPtr.root["bridge"].(map[string]any); ok {
			if dr, ok := bridge["dry_run"].(bool); ok {
				globalDryRun = dr
			}
		}
	}

	platforms := make([]PlatformSummary, 0, len(platformNames))
	var totalFetched int64
	activeTargetsTotal := 0

	for _, p := range platformNames {
		ps := PlatformSummary{
			Platform: p,
			Label:    platformDisplayLabel(p),
		}
		if st := summary.ByPlatform[p]; st != nil {
			ps.Fetched = st.Received
			ps.Useful = st.Useful
			ps.Replied = st.Replied
			ps.DryRunCount = st.DryRun
			ps.LastActiveAt = maxTimePtr(ps.LastActiveAt, st.LastActiveAt)
		}

		if p == "wechat" {
			relaySvc, hasRelay := serviceByID["relay"]
			dispSvc, hasDisp := serviceByID["dispatcher"]
			bridgeSvc, hasBridge := serviceByID["bridge"]
			ps.Configured = (hasRelay && relaySvc.Health != "unsupported") || (hasDisp && dispSvc.Health != "unsupported") || cfgPtr != nil
			ps.Online = (!hasDisp || dispSvc.Health == "ready") && (!hasRelay || relaySvc.Health == "ready" || relaySvc.Health == "unsupported")
			dr := globalDryRun
			if hasBridge {
				if bdr, ok := bridgeSvc.Facts["dry_run"].(bool); ok && bdr {
					dr = true
				}
			}
			ps.DryRun = &dr

			seenWechat := map[string]bool{}
			activeWechat := map[string]bool{}
			for id, g := range relayGroups {
				if platformOfContainer(id) != "wechat" {
					continue
				}
				seenWechat[id] = true
				if g.IsMonitored || g.IsExposed {
					activeWechat[id] = true
				}
				if !g.LastActiveAt.IsZero() {
					ts := g.LastActiveAt.UTC()
					ps.LastActiveAt = maxTimePtr(ps.LastActiveAt, &ts)
				}
			}
			if cfgPtr != nil {
				for id, raw := range groups(*cfgPtr) {
					if platformOfContainer(id) != "wechat" {
						continue
					}
					seenWechat[id] = true
					if gm, ok := raw.(map[string]any); ok {
						if enabled, _ := gm["enabled"].(bool); enabled && includes(cfgPtr.rules["group_whitelist"], id) {
							activeWechat[id] = true
						}
					}
				}
			}
			ps.TargetCount = len(seenWechat)
			ps.ActiveTargetCount = len(activeWechat)
			if !ps.Online {
				if hasRelay && relaySvc.Health != "ready" && relaySvc.Health != "unsupported" {
					ps.AlertReason = "Relay 离线或未就绪"
				} else if hasDisp && dispSvc.Health != "ready" {
					ps.AlertReason = "Dispatcher 离线或未就绪"
				}
			}
		} else if c, ok := connectorByPlatform[p]; ok {
			ps.Configured = c.Configured
			ps.Online = c.State == "ready"
			if c.DryRun != nil {
				dr := *c.DryRun
				ps.DryRun = &dr
			}
			seenTargets := map[string]bool{}
			activeTargets := map[string]bool{}
			var connFetched int64
			for _, t := range c.Targets {
				seenTargets[t.ContainerID] = true
				if t.Enabled {
					activeTargets[t.ContainerID] = true
				}
				if t.Stats != nil {
					if normalizedRange == "today" {
						connFetched += t.Stats.TodayFetched
					} else {
						connFetched += t.Stats.TotalFetched
					}
					ps.LastActiveAt = maxTimePtr(ps.LastActiveAt, t.Stats.LastFetchedAt)
				}
			}
			if cfgPtr != nil {
				for id, raw := range groups(*cfgPtr) {
					if platformOfContainer(id) != p {
						continue
					}
					seenTargets[id] = true
					if gm, ok := raw.(map[string]any); ok {
						if enabled, _ := gm["enabled"].(bool); enabled && includes(cfgPtr.rules["group_whitelist"], id) {
							activeTargets[id] = true
						}
					}
				}
			}
			ps.TargetCount = len(seenTargets)
			ps.ActiveTargetCount = len(activeTargets)
			ps.Fetched = maxInt64(ps.Fetched, connFetched)
			if c.LastPollAt != nil {
				ps.LastActiveAt = maxTimePtr(ps.LastActiveAt, c.LastPollAt)
			}
			if !ps.Online && ps.Configured {
				if c.Reason != nil && *c.Reason != "" {
					ps.AlertReason = *c.Reason
				} else if c.LastPollErrorCode != nil && *c.LastPollErrorCode != "" {
					ps.AlertReason = *c.LastPollErrorCode
				} else {
					ps.AlertReason = "连接器离线"
				}
			} else if c.LastPollErrorCode != nil && *c.LastPollErrorCode != "" {
				ps.AlertReason = *c.LastPollErrorCode
			}
		} else {
			ps.Configured = false
			ps.Online = false
		}

		ps.StatusText = platformStatusText(ps.Configured, ps.Online, ps.DryRun, globalPaused)
		totalFetched += ps.Fetched
		activeTargetsTotal += ps.ActiveTargetCount
		platforms = append(platforms, ps)
	}

	alerts := buildMonitorAlerts(attentionItems, services, connectors, enrichment)
	unackAlerts := 0
	for _, a := range alerts {
		if !a.Acknowledged {
			unackAlerts++
		}
	}

	kpi := MonitorKPI{
		SentCount:      summary.TotalReplied,
		DryRunCount:    summary.TotalDryRun,
		FetchedCount:   maxInt64(summary.TotalReceived, totalFetched),
		UsefulCount:    summary.TotalUseful,
		ForwardedCount: summary.TotalForwarded,
		AlertCount:     unackAlerts,
		ActiveTargets:  activeTargetsTotal,
		GlobalPaused:   globalPaused,
	}

	return MonitorOverview{
		Range:        normalizedRange,
		ObservedAt:   time.Now().UTC(),
		KPI:          kpi,
		Platforms:    platforms,
		RecentItems:  recentItems,
		Highlights:   highlights,
		Alerts:       alerts,
		GlobalPaused: globalPaused,
	}, nil
}

func platformStatusText(configured, online bool, dryRun *bool, globalPaused bool) string {
	if globalPaused {
		return "已全局暂停"
	}
	if !configured {
		return "未配置"
	}
	if !online {
		return "离线"
	}
	if dryRun != nil && *dryRun {
		return "演练中"
	}
	return "运行中"
}

func alertTitleForCode(code string) string {
	switch code {
	case "run_failed":
		return "回复执行失败"
	case "delivery_unknown":
		return "投递状态未确认"
	case "publication_failed":
		return "配置发布失败"
	case "publication_partial_apply":
		return "配置部分生效"
	case "publication_unknown":
		return "配置发布状态未知"
	case "connector_offline":
		return "平台连接器离线"
	case "service_offline":
		return "核心服务异常"
	default:
		return "系统告警"
	}
}

func buildMonitorAlerts(attentionItems []AttentionItem, services []ServiceView, connectors []ConnectorView, enrichment monitorEnrichment) []MonitorAlert {
	alerts := []MonitorAlert{}
	now := time.Now().UTC()
	for _, item := range attentionItems {
		severity := "warning"
		if item.Code == "run_failed" || item.Code == "publication_failed" {
			severity = "error"
		}
		alert := MonitorAlert{
			ID:           item.ID,
			Code:         item.Code,
			Title:        alertTitleForCode(item.Code),
			Summary:      item.Summary,
			Severity:     severity,
			OccurredAt:   item.OccurredAt,
			Acknowledged: item.Acknowledged,
			Revision:     item.Revision,
		}
		if item.Target != nil {
			alert.TargetKind = item.Target.Kind
			alert.TargetID = item.Target.ID
		}
		alerts = append(alerts, alert)
	}
	for _, svc := range services {
		if svc.Health == "unreachable" || svc.Health == "not_ready" {
			alerts = append(alerts, MonitorAlert{
				ID:         "service:" + svc.ID + ":" + svc.Health,
				Code:       "service_offline",
				Title:      alertTitleForCode("service_offline"),
				Summary:    fmt.Sprintf("服务 %s 当前状态为 %s", svc.ID, svc.Health),
				Severity:   "error",
				OccurredAt: svc.HealthObservedAt,
				TargetKind: "service",
				TargetID:   svc.ID,
			})
		}
	}
	for _, c := range connectors {
		if c.Configured && c.State != "ready" {
			reason := c.State
			if c.Reason != nil && *c.Reason != "" {
				reason = *c.Reason
			}
			alerts = append(alerts, MonitorAlert{
				ID:            "connector:" + string(c.Platform) + ":" + c.State,
				Code:          "connector_offline",
				Title:         alertTitleForCode("connector_offline"),
				Summary:       fmt.Sprintf("%s 连接器当前不可用 (%s)", platformDisplayLabel(string(c.Platform)), reason),
				Severity:      "error",
				OccurredAt:    now,
				TargetKind:    "connector",
				TargetID:      string(c.Platform),
				ContainerName: platformDisplayLabel(string(c.Platform)),
			})
		}
	}
	_ = enrichment
	return alerts
}

func (facade *Facade) MonitorFeed(ctx context.Context, query url.Values) (MonitorFeedPage, error) {
	rangeKey, err := normalizeMonitorRange(query.Get("range"))
	if err != nil {
		return MonitorFeedPage{}, err
	}
	params := url.Values{}
	params.Set("range", rangeKey)
	for _, key := range []string{"platform", "containerId", "category", "query", "limit"} {
		if val := strings.TrimSpace(query.Get(key)); val != "" {
			params.Set(key, val)
		}
	}
	feed, err := facade.fetchDispatcherMonitorFeed(ctx, params)
	if err != nil {
		return MonitorFeedPage{}, err
	}

	var cfgPtr *snapshot
	if cfg, cfgErr := facade.backend.config(ctx); cfgErr == nil {
		cfgPtr = &cfg
	}
	relayGroups := facade.fetchRelayGroups(ctx)
	connectors := connectorsFromEnvelope(facade.ListConnectors(ctx))
	enrichment := buildMonitorEnrichment(relayGroups, connectors, cfgPtr)

	items := make([]MonitorItem, 0, len(feed.Items))
	for _, item := range feed.Items {
		items = append(items, enrichment.enrichItem(item))
	}
	return MonitorFeedPage{
		Items:      items,
		Total:      feed.Total,
		Range:      rangeKey,
		ObservedAt: time.Now().UTC(),
	}, nil
}

func (facade *Facade) MonitorTargets(ctx context.Context) (MonitorTargetsView, error) {
	var cfgPtr *snapshot
	if cfg, err := facade.backend.config(ctx); err == nil {
		cfgPtr = &cfg
	} else {
		return MonitorTargetsView{}, err
	}
	relayGroups := facade.fetchRelayGroups(ctx)
	var relaySnap *relaySnapshot
	if rs, err := facade.backend.relayConfig(ctx); err == nil {
		relaySnap = &rs
	}
	connectors := connectorsFromEnvelope(facade.ListConnectors(ctx))
	controlSnap := facade.fetchControlSnapshot(ctx)
	summaryToday, _ := facade.fetchDispatcherMonitorSummary(ctx, "today")
	summaryAll, _ := facade.fetchDispatcherMonitorSummary(ctx, "all")

	globalPaused := controlSnap != nil && controlSnap.Global.Paused
	globalDryRun := false
	if bridge, ok := cfgPtr.root["bridge"].(map[string]any); ok {
		if dr, ok := bridge["dry_run"].(bool); ok {
			globalDryRun = dr
		}
	}

	enrichment := buildMonitorEnrichment(relayGroups, connectors, cfgPtr)
	connectorByPlatform := map[string]ConnectorView{}
	connectorTargetByID := map[string]ConnectorTargetView{}
	searchTargets := []connector.SearchTargetStatus{}
	for _, c := range connectors {
		connectorByPlatform[string(c.Platform)] = c
		for _, t := range c.Targets {
			connectorTargetByID[t.ContainerID] = t
		}
		if len(c.SearchTargets) > 0 {
			searchTargets = append(searchTargets, c.SearchTargets...)
		}
	}

	allIDs := map[string]bool{}
	for id := range groups(*cfgPtr) {
		allIDs[id] = true
	}
	for id := range relayGroups {
		allIDs[id] = true
	}
	for id := range connectorTargetByID {
		allIDs[id] = true
	}

	targets := make([]MonitorTarget, 0, len(allIDs))
	for id := range allIDs {
		platform := platformOfContainer(id)
		rawGroup, routeExists := groups(*cfgPtr)[id].(map[string]any)
		rg, hasRelayGroup := relayGroups[id]
		ct, hasConnTarget := connectorTargetByID[id]
		connView, hasConn := connectorByPlatform[platform]

		t := MonitorTarget{
			ContainerID:    id,
			Platform:       platform,
			Name:           enrichment.resolveName(id, ""),
			URL:            enrichment.resolveURL(id, ""),
			CanToggleReply: true,
		}

		if hasConnTarget {
			t.ScrapingEnabled = ct.Enabled
			if ct.Source != nil {
				t.Source = *ct.Source
			}
		} else if platform == "wechat" {
			t.Source = "relay"
			if hasRelayGroup {
				t.ScrapingEnabled = rg.IsMonitored || rg.IsExposed
			} else if relaySnap != nil {
				if relaySnap.rules.GroupControl.MonitorAll {
					t.ScrapingEnabled = true
				} else {
					t.ScrapingEnabled = containsString(relaySnap.rules.GroupControl.MonitoredGroups, id) || containsString(relaySnap.rules.GroupControl.ExposedGroups, id)
				}
			}
		}

		if platform == "wechat" {
			t.CanToggleScrape = relaySnap != nil && !relaySnap.rules.GroupControl.MonitorAll
			t.CanDelete = routeExists
		} else {
			t.CanToggleScrape = hasConn && hasControl(connView.Controls, "targets")
			t.CanDelete = routeExists || (hasConn && hasControl(connView.Controls, "targets") && hasConnTarget)
		}

		if routeExists {
			groupFields := fields(*cfgPtr, rawGroup)
			enabled, _ := rawGroup["enabled"].(bool)
			whitelisted := includes(cfgPtr.rules["group_whitelist"], id)
			t.AutoReplyEnabled = enabled && whitelisted
			if dr, ok := groupFields["dry_run"].Effective.(bool); ok {
				t.DryRun = dr
			} else {
				t.DryRun = globalDryRun
			}
			t.Rule = buildMonitorRuleSummary(groupFields)
		} else {
			t.AutoReplyEnabled = false
			t.DryRun = globalDryRun
			if hasConn && connView.DryRun != nil && *connView.DryRun {
				t.DryRun = true
			}
		}

		if controlSnap != nil {
			if gc, ok := controlSnap.Groups[id]; ok && gc.Paused {
				t.Paused = true
			}
		}

		if st := summaryToday.ByContainer[id]; st != nil {
			t.StatsToday = convertMonitorTargetStats(st)
		}
		if st := summaryAll.ByContainer[id]; st != nil {
			t.StatsTotal = convertMonitorTargetStats(st)
		}
		if hasConnTarget && ct.Stats != nil {
			t.StatsToday.Fetched = maxInt64(t.StatsToday.Fetched, ct.Stats.TodayFetched)
			t.StatsTotal.Fetched = maxInt64(t.StatsTotal.Fetched, ct.Stats.TotalFetched)
			t.StatsToday.LastActiveAt = maxTimePtr(t.StatsToday.LastActiveAt, ct.Stats.LastFetchedAt)
			t.StatsTotal.LastActiveAt = maxTimePtr(t.StatsTotal.LastActiveAt, ct.Stats.LastFetchedAt)
		}
		if hasRelayGroup && !rg.LastActiveAt.IsZero() {
			ts := rg.LastActiveAt.UTC()
			t.LastActiveAt = maxTimePtr(t.LastActiveAt, &ts)
		}
		t.LastActiveAt = maxTimePtr(t.LastActiveAt, t.StatsToday.LastActiveAt)
		t.LastActiveAt = maxTimePtr(t.LastActiveAt, t.StatsTotal.LastActiveAt)

		targets = append(targets, t)
	}

	sort.Slice(targets, func(i, j int) bool {
		pi, pj := platformSortOrder(targets[i].Platform), platformSortOrder(targets[j].Platform)
		if pi != pj {
			return pi < pj
		}
		ai := targets[i].AutoReplyEnabled || targets[i].ScrapingEnabled
		aj := targets[j].AutoReplyEnabled || targets[j].ScrapingEnabled
		if ai != aj {
			return ai
		}
		if targets[i].Name != targets[j].Name {
			return targets[i].Name < targets[j].Name
		}
		return targets[i].ContainerID < targets[j].ContainerID
	})

	forwardRules, err := canonicalForwardRules(cfgPtr.rules["forward_rules"])
	if err != nil || forwardRules == nil {
		forwardRules = []map[string]any{}
	}

	return MonitorTargetsView{
		Targets:       targets,
		SearchTargets: searchTargets,
		ForwardRules:  forwardRules,
		GlobalPaused:  globalPaused,
		ObservedAt:    time.Now().UTC(),
	}, nil
}

func convertMonitorTargetStats(st *dispatcherDailyContainerStats) MonitorTargetStats {
	if st == nil {
		return MonitorTargetStats{}
	}
	var lastAt *time.Time
	if st.LastActiveAt != nil && !st.LastActiveAt.IsZero() {
		ts := st.LastActiveAt.UTC()
		lastAt = &ts
	}
	return MonitorTargetStats{
		Fetched:      st.Received,
		Useful:       st.Useful,
		Replied:      st.Replied,
		DryRun:       st.DryRun,
		Forwarded:    st.Forwarded,
		Failed:       st.Failed,
		LastActiveAt: lastAt,
	}
}

func buildMonitorRuleSummary(groupFields map[string]FieldValue) *MonitorRuleSummary {
	return &MonitorRuleSummary{
		TargetLabel:        fieldString(groupFields["target"].Effective),
		MentionOnly:        fieldBool(groupFields["mention_only"].Effective),
		Tone:               fieldString(groupFields["tone"].Effective),
		ResponseGoal:       fieldString(groupFields["response_goal"].Effective),
		Scenario:           fieldString(groupFields["scenario"].Effective),
		PromoKeywords:      fieldStringSlice(groupFields["promo_keywords"].Effective),
		KeywordBlocklist:   fieldStringSlice(groupFields["keyword_blocklist"].Effective),
		BlockedSenderIDs:   fieldStringSlice(groupFields["blocked_sender_ids"].Effective),
		MaxReplyRunes:      fieldInt(groupFields["max_reply_runes"].Effective),
		ReplyWindowSec:     fieldInt(groupFields["reply_window_sec"].Effective),
		MaxRepliesInWindow: fieldInt(groupFields["max_replies_in_window"].Effective),
		PromoDailyCap:      fieldInt(groupFields["promo_daily_cap"].Effective),
		PromoShadow:        fieldBool(groupFields["promo_shadow"].Effective),
		Skills:             fieldStringSlice(groupFields["skills"].Effective),
		Tools:              fieldStringSlice(groupFields["tools"].Effective),
		KnowledgeBases:     fieldStringSlice(groupFields["knowledge_bases"].Effective),
	}
}

func fieldString(v any) string {
	s, _ := v.(string)
	return s
}

func fieldBool(v any) bool {
	b, _ := v.(bool)
	return b
}

func fieldInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	default:
		return 0
	}
}

func fieldStringSlice(v any) []string {
	out := []string{}
	switch list := v.(type) {
	case []string:
		out = append(out, list...)
	case []any:
		for _, item := range list {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func subRequestID(base, suffix string) string {
	combined := base + "-" + suffix
	if len(combined) <= 128 {
		return combined
	}
	return digest(combined)[:32]
}

func (facade *Facade) planAndPublishEdits(ctx context.Context, requestID string, base Versions, edits []Edit) (bool, string, error) {
	planReqID := subRequestID(requestID, "plan")
	plan, err := facade.PlanChange(ctx, PlanInput{
		RequestID:     planReqID,
		Base:          base,
		SchemaVersion: SchemaVersion,
		Edits:         edits,
	})
	if err != nil {
		if p, ok := err.(*Problem); ok && p.Code == "validation" && strings.Contains(p.Message, "no changes") {
			return true, "已是目标状态", nil
		}
		return false, "", err
	}
	pubReqID := subRequestID(requestID, "pub")
	op, err := facade.PublishChange(ctx, PublishInput{
		RequestID: pubReqID,
		PlanID:    plan.ID,
		Token:     plan.Token,
	})
	if err != nil {
		return false, "", err
	}
	if op.Status != "succeeded" {
		return false, op.Summary, failure("unavailable", op.Summary)
	}
	return true, op.Summary, nil
}

func (facade *Facade) ToggleMonitorTarget(ctx context.Context, input MonitorTargetToggleInput) (MonitorTargetToggleResult, error) {
	if !validRequestID(input.RequestID) {
		return MonitorTargetToggleResult{}, failure("validation", "request_id is required")
	}
	action := strings.TrimSpace(input.Action)
	if action == "" {
		return MonitorTargetToggleResult{}, failure("validation", "action is required")
	}
	cid := strings.TrimSpace(input.ContainerID)
	platform := strings.ToLower(strings.TrimSpace(input.Platform))
	if platform == "" && cid != "" {
		platform = platformOfContainer(cid)
	}

	var result MonitorTargetToggleResult
	switch action {
	case "set_scrape":
		if cid == "" || input.Enabled == nil {
			return MonitorTargetToggleResult{}, failure("validation", "container_id and enabled are required for set_scrape")
		}
		if platform == "wechat" {
			cfg, err := facade.backend.config(ctx)
			if err != nil {
				return MonitorTargetToggleResult{}, err
			}
			relay, err := facade.backend.relayConfig(ctx)
			if err != nil {
				return MonitorTargetToggleResult{}, err
			}
			base := versions(cfg)
			base.Relay = relay.digest
			edits := []Edit{}
			if _, exists := groups(cfg)[cid]; !exists {
				label := strings.TrimSpace(input.Label)
				if label == "" {
					relayGroups := facade.fetchRelayGroups(ctx)
					if g, ok := relayGroups[cid]; ok && g.GroupName != "" {
						label = g.GroupName
					} else {
						label = shortContainerID(cid)
					}
				}
				edits = append(edits,
					Edit{Kind: "create_group", GroupID: cid, TargetLabel: label},
					Edit{Kind: "field", Scope: Scope{Kind: "group", GroupID: cid}, Field: "dry_run", Value: json.RawMessage("true")},
				)
			}
			edits = append(edits, Edit{Kind: "group_collection", GroupID: cid, Enabled: *input.Enabled})
			persisted, summary, err := facade.planAndPublishEdits(ctx, input.RequestID, base, edits)
			if err != nil {
				return MonitorTargetToggleResult{}, err
			}
			result = MonitorTargetToggleResult{
				OK:          true,
				ContainerID: cid,
				Platform:    platform,
				Action:      action,
				Persisted:   persisted,
				Summary:     summary,
			}
		} else {
			resp, err := facade.ControlConnectorTarget(ctx, contracts.Platform(platform), connector.TargetControlRequest{
				RequestID:   input.RequestID,
				Action:      "set_enabled",
				ContainerID: cid,
				Enabled:     input.Enabled,
			})
			if err != nil {
				return MonitorTargetToggleResult{}, err
			}
			summary := "已开启抓取"
			if !resp.Enabled {
				summary = "已暂停抓取"
			}
			result = MonitorTargetToggleResult{
				OK:          true,
				ContainerID: cid,
				Platform:    platform,
				Action:      action,
				Persisted:   resp.Persisted,
				Summary:     summary,
			}
		}

	case "set_reply":
		if cid == "" || input.Enabled == nil {
			return MonitorTargetToggleResult{}, failure("validation", "container_id and enabled are required for set_reply")
		}
		cfg, err := facade.backend.config(ctx)
		if err != nil {
			return MonitorTargetToggleResult{}, err
		}
		base := versions(cfg)
		edits := []Edit{}
		if _, exists := groups(cfg)[cid]; !exists {
			label := strings.TrimSpace(input.Label)
			if label == "" {
				relayGroups := facade.fetchRelayGroups(ctx)
				connectors := connectorsFromEnvelope(facade.ListConnectors(ctx))
				label = buildMonitorEnrichment(relayGroups, connectors, &cfg).resolveName(cid, "")
			}
			if label == "" {
				label = shortContainerID(cid)
			}
			edits = append(edits,
				Edit{Kind: "create_group", GroupID: cid, TargetLabel: label},
				Edit{Kind: "group_admission", GroupID: cid, Enabled: *input.Enabled},
				Edit{Kind: "field", Scope: Scope{Kind: "group", GroupID: cid}, Field: "dry_run", Value: json.RawMessage("true")},
			)
		} else {
			edits = append(edits, Edit{Kind: "group_admission", GroupID: cid, Enabled: *input.Enabled})
		}
		persisted, summary, err := facade.planAndPublishEdits(ctx, input.RequestID, base, edits)
		if err != nil {
			return MonitorTargetToggleResult{}, err
		}
		result = MonitorTargetToggleResult{
			OK:          true,
			ContainerID: cid,
			Platform:    platform,
			Action:      action,
			Persisted:   persisted,
			Summary:     summary,
		}

	case "set_pause":
		if input.Enabled == nil {
			return MonitorTargetToggleResult{}, failure("validation", "enabled is required for set_pause")
		}
		snap := facade.fetchControlSnapshot(ctx)
		if snap == nil {
			return MonitorTargetToggleResult{}, failure("unavailable", "Dispatcher control snapshot is unavailable")
		}
		ctrlKind := "resume"
		if *input.Enabled {
			ctrlKind = "pause"
		}
		scope := map[string]any{"kind": "global"}
		if cid != "" {
			scope = map[string]any{"kind": "group", "groupId": cid}
		}
		payload := map[string]any{
			"requestId":        input.RequestID,
			"expectedRevision": snap.Revision,
			"action": map[string]any{
				"kind":  ctrlKind,
				"scope": scope,
			},
		}
		body, _ := json.Marshal(payload)
		respData, _, status, err := facade.backend.request(ctx, "dispatcher", http.MethodPost, "/api/control/action", "", body)
		if err != nil {
			return MonitorTargetToggleResult{}, err
		}
		if status < 200 || status >= 300 {
			switch status {
			case http.StatusBadRequest:
				return MonitorTargetToggleResult{}, failure("validation", "Dispatcher rejected pause control action")
			case http.StatusConflict:
				return MonitorTargetToggleResult{}, failure("conflict", "Dispatcher control revision changed; retry")
			case http.StatusNotFound:
				return MonitorTargetToggleResult{}, failure("not_found", "Control target was not found")
			case http.StatusNotImplemented:
				return MonitorTargetToggleResult{}, failure("unsupported", "Dispatcher control action is not supported")
			default:
				_ = respData
				return MonitorTargetToggleResult{}, failure("unavailable", "Dispatcher pause control action failed")
			}
		}
		summary := "已恢复运行"
		if *input.Enabled {
			summary = "已暂停运行"
		}
		result = MonitorTargetToggleResult{
			OK:          true,
			ContainerID: cid,
			Platform:    platform,
			Action:      action,
			Persisted:   true,
			Summary:     summary,
		}

	case "set_dry_run":
		dr := input.DryRun
		if dr == nil {
			dr = input.Enabled
		}
		if cid == "" || dr == nil {
			return MonitorTargetToggleResult{}, failure("validation", "container_id and dry_run are required for set_dry_run")
		}
		cfg, err := facade.backend.config(ctx)
		if err != nil {
			return MonitorTargetToggleResult{}, err
		}
		if _, exists := groups(cfg)[cid]; !exists {
			return MonitorTargetToggleResult{}, failure("not_found", "Target route does not exist in dispatcher configuration")
		}
		rawVal, _ := json.Marshal(*dr)
		edits := []Edit{{
			Kind:  "field",
			Scope: Scope{Kind: "group", GroupID: cid},
			Field: "dry_run",
			Value: rawVal,
		}}
		persisted, summary, err := facade.planAndPublishEdits(ctx, input.RequestID, versions(cfg), edits)
		if err != nil {
			return MonitorTargetToggleResult{}, err
		}
		result = MonitorTargetToggleResult{
			OK:          true,
			ContainerID: cid,
			Platform:    platform,
			Action:      action,
			Persisted:   persisted,
			Summary:     summary,
		}

	case "update_rule":
		if cid == "" || len(input.RulePatch) == 0 {
			return MonitorTargetToggleResult{}, failure("validation", "container_id and non-empty rule_patch are required for update_rule")
		}
		cfg, err := facade.backend.config(ctx)
		if err != nil {
			return MonitorTargetToggleResult{}, err
		}
		if _, exists := groups(cfg)[cid]; !exists {
			return MonitorTargetToggleResult{}, failure("not_found", "Target route does not exist in dispatcher configuration")
		}
		keys := make([]string, 0, len(input.RulePatch))
		for k := range input.RulePatch {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		edits := make([]Edit, 0, len(keys))
		for _, k := range keys {
			fieldName, allowed := allowedMonitorRulePatchFields[k]
			if !allowed {
				return MonitorTargetToggleResult{}, failure("validation", fmt.Sprintf("Field %q is not allowed in rule_patch", k))
			}
			rawVal, err := json.Marshal(input.RulePatch[k])
			if err != nil {
				return MonitorTargetToggleResult{}, invalidField(fieldName)
			}
			edits = append(edits, Edit{
				Kind:  "field",
				Scope: Scope{Kind: "group", GroupID: cid},
				Field: fieldName,
				Value: rawVal,
			})
		}
		persisted, summary, err := facade.planAndPublishEdits(ctx, input.RequestID, versions(cfg), edits)
		if err != nil {
			return MonitorTargetToggleResult{}, err
		}
		result = MonitorTargetToggleResult{
			OK:          true,
			ContainerID: cid,
			Platform:    platform,
			Action:      action,
			Persisted:   persisted,
			Summary:     summary,
		}

	case "add_target":
		if platform == "" {
			return MonitorTargetToggleResult{}, failure("validation", "platform is required for add_target")
		}
		if platform == "wechat" {
			if cid == "" {
				return MonitorTargetToggleResult{}, failure("validation", "container_id is required for wechat add_target")
			}
			cfg, err := facade.backend.config(ctx)
			if err != nil {
				return MonitorTargetToggleResult{}, err
			}
			label := strings.TrimSpace(input.Label)
			if label == "" {
				label = shortContainerID(cid)
			}
			edits := []Edit{
				{Kind: "create_group", GroupID: cid, TargetLabel: label},
				{Kind: "field", Scope: Scope{Kind: "group", GroupID: cid}, Field: "dry_run", Value: json.RawMessage("true")},
			}
			if input.Enabled != nil && *input.Enabled {
				edits = append(edits, Edit{Kind: "group_admission", GroupID: cid, Enabled: true})
			}
			persisted, summary, err := facade.planAndPublishEdits(ctx, input.RequestID, versions(cfg), edits)
			if err != nil {
				return MonitorTargetToggleResult{}, err
			}
			result = MonitorTargetToggleResult{
				OK:          true,
				ContainerID: cid,
				Platform:    platform,
				Action:      action,
				Persisted:   persisted,
				Summary:     summary,
			}
		} else {
			if cid == "" && strings.TrimSpace(input.URL) == "" {
				return MonitorTargetToggleResult{}, failure("validation", "container_id or url is required for add_target")
			}
			resp, err := facade.ControlConnectorTarget(ctx, contracts.Platform(platform), connector.TargetControlRequest{
				RequestID:   input.RequestID,
				Action:      "add",
				ContainerID: cid,
				URL:         strings.TrimSpace(input.URL),
				Label:       strings.TrimSpace(input.Label),
				Enabled:     input.Enabled,
			})
			if err != nil {
				return MonitorTargetToggleResult{}, err
			}
			addedID := resp.ContainerID
			if addedID == "" {
				addedID = cid
			}
			cid = addedID
			result = MonitorTargetToggleResult{
				OK:          true,
				ContainerID: addedID,
				Platform:    platform,
				Action:      action,
				Persisted:   resp.Persisted,
				Summary:     "已添加监控目标",
			}
		}

	case "remove_target":
		if cid == "" {
			return MonitorTargetToggleResult{}, failure("validation", "container_id is required for remove_target")
		}
		removedConnector := false
		persisted := true
		if platform != "" && platform != "wechat" {
			resp, err := facade.ControlConnectorTarget(ctx, contracts.Platform(platform), connector.TargetControlRequest{
				RequestID:   input.RequestID,
				Action:      "remove",
				ContainerID: cid,
			})
			if err == nil {
				removedConnector = true
				persisted = resp.Persisted
			} else if p, ok := err.(*Problem); !ok || (p.Code != "not_found" && p.Code != "unsupported") {
				return MonitorTargetToggleResult{}, err
			}
		}
		removedDispatcher := false
		if cfg, err := facade.backend.config(ctx); err == nil {
			if _, exists := groups(cfg)[cid]; exists {
				dispReqID := input.RequestID
				if removedConnector {
					dispReqID = subRequestID(input.RequestID, "disp")
				}
				dispPersisted, _, err := facade.planAndPublishEdits(ctx, dispReqID, versions(cfg), []Edit{{
					Kind:    "delete_group",
					GroupID: cid,
				}})
				if err != nil {
					return MonitorTargetToggleResult{}, err
				}
				removedDispatcher = true
				persisted = persisted && dispPersisted
			}
		} else if !removedConnector {
			return MonitorTargetToggleResult{}, err
		}
		if !removedConnector && !removedDispatcher {
			return MonitorTargetToggleResult{}, failure("not_found", "Target was not found")
		}
		return MonitorTargetToggleResult{
			OK:          true,
			ContainerID: cid,
			Platform:    platform,
			Action:      action,
			Persisted:   persisted,
			Summary:     "已移除监控目标",
		}, nil

	default:
		return MonitorTargetToggleResult{}, failure("validation", "Unsupported monitor target action")
	}

	if cid != "" {
		if view, err := facade.MonitorTargets(ctx); err == nil {
			for i := range view.Targets {
				if view.Targets[i].ContainerID == cid {
					t := view.Targets[i]
					result.Target = &t
					break
				}
			}
		}
	}
	return result, nil
}
