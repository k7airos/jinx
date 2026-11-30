package dispatcher

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"jinx/internal/contracts"
)

const (
	monitorFeedRetentionDays = 14
	monitorFeedMaxItems      = 2000
	monitorMaxMessageRunes   = 800
	monitorMaxReplyRunes     = 2000
	monitorDailyStatsDays    = 30
	monitorFeedDefaultLimit  = 100
	monitorFeedMaxLimit      = 500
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
	Category          string                 `json:"category"` // "replied" | "dry_run" | "useful" | "forwarded" | "silent" | "blocked" | "failed" | "unknown"
	Outcome           string                 `json:"outcome"`
	Delivery          string                 `json:"delivery"`
	Useful            bool                   `json:"useful"`
	Highlight         bool                   `json:"highlight"`
	Reason            string                 `json:"reason,omitempty"`
	Messages          []MonitorSourceMessage `json:"messages"`
	ReplyText         string                 `json:"reply_text,omitempty"`
}

type DailyContainerStats struct {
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

type MonitorSummary struct {
	Range          string                          `json:"range"` // "today" | "7d" | "all"
	TotalReceived  int64                           `json:"total_received"`
	TotalUseful    int64                           `json:"total_useful"`
	TotalReplied   int64                           `json:"total_replied"`
	TotalDryRun    int64                           `json:"total_dry_run"`
	TotalForwarded int64                           `json:"total_forwarded"`
	TotalFailed    int64                           `json:"total_failed"`
	TotalUnknown   int64                           `json:"total_unknown"`
	ByPlatform     map[string]*DailyContainerStats `json:"by_platform"`
	ByContainer    map[string]*DailyContainerStats `json:"by_container"`
}

type monitorFeedResponse struct {
	Items []MonitorItem `json:"items"`
	Total int           `json:"total"`
	Range string        `json:"range"`
}

type monitorFeedStore struct {
	mu        sync.Mutex
	path      string
	items     []MonitorItem
	seq       uint64
	diskLines int
}

func newMonitorFeedStore(path string) *monitorFeedStore {
	s := &monitorFeedStore{path: path}
	s.load()
	return s
}

func (s *monitorFeedStore) load() {
	if s.path == "" {
		return
	}
	f, err := os.Open(s.path)
	if err != nil {
		return
	}
	defer f.Close()

	cutoff := time.Now().Add(-monitorFeedRetentionDays * 24 * time.Hour)
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	var loaded []MonitorItem
	lines := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		lines++
		var item MonitorItem
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			continue
		}
		if item.OccurredAt.IsZero() || item.OccurredAt.Before(cutoff) {
			continue
		}
		if item.Messages == nil {
			item.Messages = []MonitorSourceMessage{}
		}
		loaded = append(loaded, item)
	}
	if len(loaded) > monitorFeedMaxItems {
		loaded = append([]MonitorItem(nil), loaded[len(loaded)-monitorFeedMaxItems:]...)
	}
	s.items = loaded
	s.diskLines = lines
}

func truncateRunes(text string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	if limit == 1 {
		return "…"
	}
	return string(runes[:limit-1]) + "…"
}

func normalizeMonitorItem(item MonitorItem, seq uint64) MonitorItem {
	if item.OccurredAt.IsZero() {
		item.OccurredAt = time.Now().UTC()
	} else {
		item.OccurredAt = item.OccurredAt.UTC()
	}
	if item.ID == "" {
		item.ID = fmt.Sprintf("mon-%d-%d", item.OccurredAt.UnixNano(), seq)
	}
	if item.Platform == "" {
		item.Platform = platformForContainer(item.SourceContainerID)
	}
	item.ReplyText = truncateRunes(item.ReplyText, monitorMaxReplyRunes)
	if len(item.Messages) == 0 {
		item.Messages = []MonitorSourceMessage{}
	} else {
		msgs := make([]MonitorSourceMessage, len(item.Messages))
		for i, m := range item.Messages {
			m.Content = truncateRunes(m.Content, monitorMaxMessageRunes)
			msgs[i] = m
		}
		item.Messages = msgs
	}
	return item
}

func (s *monitorFeedStore) Append(item MonitorItem) MonitorItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	item = normalizeMonitorItem(item, s.seq)
	s.items = append(s.items, item)
	pruned := s.pruneLocked(time.Now())
	if s.path == "" {
		return item
	}
	if pruned || s.diskLines >= monitorFeedMaxItems+200 {
		_ = s.rewriteLocked()
		return item
	}
	data, err := json.Marshal(item)
	if err != nil {
		return item
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return item
	}
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return item
	}
	_, writeErr := f.Write(append(data, '\n'))
	closeErr := f.Close()
	if writeErr == nil && closeErr == nil {
		s.diskLines++
	}
	return item
}

func (s *monitorFeedStore) UpdateDelivery(runID, delivery string) bool {
	runID = strings.TrimSpace(runID)
	delivery = strings.TrimSpace(delivery)
	if runID == "" || delivery == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	updated := false
	for i := range s.items {
		if s.items[i].RunID != runID {
			continue
		}
		if s.items[i].Delivery != delivery {
			s.items[i].Delivery = delivery
			if delivery == string(contracts.DeliveryConfirmed) && (s.items[i].Outcome == "" || s.items[i].Outcome == string(contracts.OutcomePending)) {
				s.items[i].Outcome = string(contracts.OutcomeReplied)
			}
			updated = true
		}
	}
	if updated && s.path != "" {
		_ = s.rewriteLocked()
	}
	return updated
}

func (s *monitorFeedStore) pruneLocked(now time.Time) bool {
	cutoff := now.Add(-monitorFeedRetentionDays * 24 * time.Hour)
	pruned := false
	kept := s.items[:0]
	for _, item := range s.items {
		if item.OccurredAt.Before(cutoff) {
			pruned = true
			continue
		}
		kept = append(kept, item)
	}
	if len(kept) > monitorFeedMaxItems {
		kept = append([]MonitorItem(nil), kept[len(kept)-monitorFeedMaxItems:]...)
		pruned = true
	} else if pruned {
		kept = append([]MonitorItem(nil), kept...)
	}
	s.items = kept
	return pruned
}

func (s *monitorFeedStore) rewriteLocked() error {
	if s.path == "" {
		return nil
	}
	var buf strings.Builder
	for _, item := range s.items {
		data, err := json.Marshal(item)
		if err != nil {
			continue
		}
		buf.Write(data)
		buf.WriteByte('\n')
	}
	if err := atomicWrite(s.path, []byte(buf.String())); err != nil {
		return err
	}
	s.diskLines = len(s.items)
	return nil
}

func (s *monitorFeedStore) Snapshot() []MonitorItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]MonitorItem, len(s.items))
	for i, item := range s.items {
		if len(item.Messages) > 0 {
			msgs := make([]MonitorSourceMessage, len(item.Messages))
			copy(msgs, item.Messages)
			item.Messages = msgs
		} else {
			item.Messages = []MonitorSourceMessage{}
		}
		out[i] = item
	}
	return out
}

func platformForContainer(containerID string) string {
	if platform, _, ok := contracts.ParseContainerID(strings.TrimSpace(containerID)); ok && platform != "" {
		return string(platform)
	}
	return string(contracts.PlatformWeChat)
}

func deriveSourceURL(containerID string, msgs []RelayMessage) string {
	for _, msg := range msgs {
		if len(msg.ReplyContext) == 0 {
			continue
		}
		var ctx struct {
			PageURL string `json:"page_url"`
		}
		if err := json.Unmarshal(msg.ReplyContext, &ctx); err != nil {
			continue
		}
		raw := strings.TrimSpace(ctx.PageURL)
		if raw == "" {
			continue
		}
		parsed, err := url.Parse(raw)
		if err == nil && strings.EqualFold(parsed.Scheme, "https") && parsed.Host != "" {
			return raw
		}
	}
	trimmed := strings.TrimSpace(containerID)
	if strings.HasPrefix(trimmed, "bilibili:") {
		local := strings.TrimPrefix(trimmed, "bilibili:")
		if strings.HasPrefix(local, "BV") && len(local) > 2 && !strings.ContainsAny(local, "/ \t\r\n") {
			return "https://www.bilibili.com/video/" + local
		}
	}
	if strings.HasPrefix(trimmed, "v2ex:") {
		local := strings.TrimPrefix(trimmed, "v2ex:")
		local = strings.TrimPrefix(local, "t-")
		if local != "" && !strings.ContainsAny(local, "/ \t\r\n") {
			return "https://www.v2ex.com/t/" + local
		}
	}
	return ""
}

func monitorMessagesFromRelay(msgs []RelayMessage) []MonitorSourceMessage {
	if len(msgs) == 0 {
		return []MonitorSourceMessage{}
	}
	out := make([]MonitorSourceMessage, 0, len(msgs))
	for _, m := range msgs {
		sender := strings.TrimSpace(m.SenderName)
		if sender == "" {
			sender = strings.TrimSpace(m.SenderID)
		}
		out = append(out, MonitorSourceMessage{
			ID:         m.ID,
			SenderName: sender,
			Content:    truncateRunes(m.Content, monitorMaxMessageRunes),
			Timestamp:  m.Timestamp,
		})
	}
	return out
}

func localDayKey(t time.Time) string {
	return t.In(time.Local).Format("2006-01-02")
}

func (d *Dispatcher) pruneDailyStatsLocked(now time.Time) {
	if len(d.state.DailyStats) == 0 {
		return
	}
	cutoff := now.In(time.Local).AddDate(0, 0, -(monitorDailyStatsDays - 1)).Format("2006-01-02")
	for day := range d.state.DailyStats {
		if day < cutoff {
			delete(d.state.DailyStats, day)
		}
	}
}

func (d *Dispatcher) dailyContainerStatsLocked(containerID, name, sourceURL string, now time.Time) *DailyContainerStats {
	if containerID == "" {
		return nil
	}
	if d.state.DailyStats == nil {
		d.state.DailyStats = make(map[string]map[string]*DailyContainerStats)
	}
	day := localDayKey(now)
	dayMap := d.state.DailyStats[day]
	if dayMap == nil {
		dayMap = make(map[string]*DailyContainerStats)
		d.state.DailyStats[day] = dayMap
	}
	st := dayMap[containerID]
	if st == nil {
		st = &DailyContainerStats{
			Platform:    platformForContainer(containerID),
			ContainerID: containerID,
		}
		dayMap[containerID] = st
	}
	if st.Platform == "" {
		st.Platform = platformForContainer(containerID)
	}
	if name != "" && (st.Name == "" || st.Name == containerID) {
		st.Name = name
	}
	if sourceURL != "" && st.SourceURL == "" {
		st.SourceURL = sourceURL
	}
	ts := now.UTC()
	if st.LastActiveAt == nil || ts.After(*st.LastActiveAt) {
		st.LastActiveAt = &ts
	}
	d.pruneDailyStatsLocked(now)
	return st
}

func (d *Dispatcher) recordIncomingDailyStatsLocked(msg RelayMessage, rule GroupRule, routed bool, now time.Time) {
	if msg.GroupID == "" {
		return
	}
	name := ""
	if routed && rule.Target != "" {
		name = rule.Target
	} else if strings.TrimSpace(msg.GroupName) != "" {
		name = strings.TrimSpace(msg.GroupName)
	} else {
		name = msg.GroupID
	}
	sourceURL := deriveSourceURL(msg.GroupID, []RelayMessage{msg})
	st := d.dailyContainerStatsLocked(msg.GroupID, name, sourceURL, now)
	if st != nil {
		st.Received++
	}
}

func (d *Dispatcher) recordAuditMonitorItem(b batch, outcome, detail string) {
	if d.monitorFeed == nil {
		return
	}
	if outcome == "support_sync" || outcome == "support_backend" {
		return
	}
	now := time.Now().UTC()
	containerName := strings.TrimSpace(b.Rule.Target)
	if containerName == "" && len(b.Messages) > 0 {
		containerName = strings.TrimSpace(b.Messages[0].GroupName)
	}
	if containerName == "" {
		containerName = b.GroupID
	}
	targetContainerID := b.Rule.TargetGroupID
	if targetContainerID == "" {
		targetContainerID = b.GroupID
	}
	sourceURL := deriveSourceURL(b.GroupID, b.Messages)
	trigger := b.Reason
	if trigger == "" {
		if b.Mentioned {
			trigger = "mention"
		} else if b.Promo {
			trigger = "promo"
		}
	}

	item := MonitorItem{
		RunID:             b.TraceID,
		OccurredAt:        now,
		Platform:          platformForContainer(b.GroupID),
		SourceContainerID: b.GroupID,
		TargetContainerID: targetContainerID,
		ContainerName:     containerName,
		SourceURL:         sourceURL,
		Trigger:           trigger,
		Messages:          monitorMessagesFromRelay(b.Messages),
	}

	var traceDelivery contracts.Delivery
	var traceOutcome contracts.Outcome
	if b.TraceID != "" && d.trace != nil {
		d.traceMu.Lock()
		if run, err := d.trace.GetRun(b.TraceID); err == nil {
			traceDelivery = run.Delivery
			traceOutcome = run.Outcome
		}
		d.traceMu.Unlock()
	}

	var incUseful, incReplied, incDryRun, incFailed bool
	switch outcome {
	case "sent":
		item.Category = "replied"
		item.Outcome = string(contracts.OutcomeReplied)
		if traceDelivery != "" {
			item.Delivery = string(traceDelivery)
		} else {
			item.Delivery = string(contracts.DeliveryConfirmed)
		}
		item.Useful = true
		item.Highlight = true
		item.ReplyText = detail
		switch {
		case b.Mentioned || b.Reason == "mention":
			item.Reason = "被 @ 提及 · AI 回复已发出"
		case b.Promo:
			item.Reason = "命中业务关键词 · AI 回复已发出"
		default:
			item.Reason = "AI 回复已发出"
		}
		incUseful = true
		incReplied = true
	case "dry_run":
		item.Category = "dry_run"
		item.Outcome = string(contracts.OutcomeSuppressed)
		item.Delivery = string(contracts.DeliveryNotStarted)
		item.Useful = true
		item.Highlight = true
		item.ReplyText = detail
		switch {
		case b.Mentioned || b.Reason == "mention":
			item.Reason = "被 @ 提及 · 试运行演练生成"
		case b.Promo:
			item.Reason = "命中业务关键词 · 试运行演练生成"
		default:
			item.Reason = "试运行演练生成"
		}
		incUseful = true
		incDryRun = true
	case "promo_shadow":
		item.Category = "dry_run"
		item.Outcome = string(contracts.OutcomeSuppressed)
		item.Delivery = string(contracts.DeliveryNotStarted)
		item.Useful = true
		item.Highlight = true
		item.ReplyText = detail
		item.Reason = "命中业务关键词 · 试运行演练生成"
		incUseful = true
		incDryRun = true
	case "send_failed":
		if traceDelivery == contracts.DeliveryUnknown || traceOutcome == contracts.OutcomeUnknown {
			item.Category = "unknown"
			item.Outcome = string(contracts.OutcomeUnknown)
			item.Delivery = string(contracts.DeliveryUnknown)
		} else {
			item.Category = "failed"
			item.Outcome = string(contracts.OutcomeFailed)
			item.Delivery = string(contracts.DeliveryFailed)
		}
		item.Useful = b.Mentioned || b.Promo
		item.Highlight = true
		if detail != "" {
			item.Reason = "发送失败: " + truncateRunes(detail, 120)
		} else {
			item.Reason = "发送失败"
		}
		incUseful = item.Useful
		incFailed = true
	case "hermes_error":
		item.Category = "failed"
		item.Outcome = string(contracts.OutcomeFailed)
		item.Delivery = string(contracts.DeliveryNotStarted)
		item.Useful = b.Mentioned || b.Promo
		item.Highlight = true
		if detail != "" {
			item.Reason = "模型推理异常: " + truncateRunes(detail, 120)
		} else {
			item.Reason = "模型推理异常"
		}
		incUseful = item.Useful
		incFailed = true
	case "gate_blocked":
		item.Category = "blocked"
		item.Outcome = string(contracts.OutcomeBlocked)
		item.Delivery = string(contracts.DeliveryNotStarted)
		item.Useful = b.Mentioned || b.Promo
		item.Highlight = false
		item.Reason = "过滤拦截"
		incUseful = item.Useful
	case "invalid_reply":
		item.Category = "blocked"
		item.Outcome = string(contracts.OutcomeBlocked)
		item.Delivery = string(contracts.DeliveryNotStarted)
		item.Useful = b.Mentioned || b.Promo
		item.Highlight = false
		if detail != "" {
			item.Reason = "过滤拦截: " + truncateRunes(detail, 120)
		} else {
			item.Reason = "过滤拦截"
		}
		incUseful = item.Useful
	case "none":
		item.Category = "silent"
		item.Outcome = string(contracts.OutcomeSilent)
		item.Delivery = string(contracts.DeliveryNotStarted)
		item.Useful = b.Mentioned || b.Promo
		item.Highlight = b.Mentioned || b.Promo
		switch {
		case b.Mentioned || b.Reason == "mention":
			item.Reason = "被 @ 提及 · 静默未回复"
		case b.Promo:
			item.Reason = "命中业务关键词 · 静默未回复"
		default:
			item.Reason = "静默未回复"
		}
		incUseful = item.Useful
	case "rate_limited":
		item.Category = "silent"
		item.Outcome = string(contracts.OutcomeSuppressed)
		item.Delivery = string(contracts.DeliveryNotStarted)
		item.Useful = b.Mentioned || b.Promo
		item.Highlight = false
		item.Reason = "静默未回复 (发言过频跳过)"
		incUseful = item.Useful
	case "expired":
		item.Category = "silent"
		item.Outcome = string(contracts.OutcomeExpired)
		item.Delivery = string(contracts.DeliveryNotStarted)
		item.Useful = b.Mentioned || b.Promo
		item.Highlight = false
		item.Reason = "静默未回复 (消息超时丢弃)"
		incUseful = item.Useful
	default:
		item.Category = "unknown"
		item.Outcome = outcome
		item.Delivery = string(contracts.DeliveryNotStarted)
		item.Reason = outcome
	}

	d.monitorFeed.Append(item)

	if incUseful || incReplied || incDryRun || incFailed {
		d.mu.Lock()
		if st := d.dailyContainerStatsLocked(b.GroupID, containerName, sourceURL, now); st != nil {
			if incUseful {
				st.Useful++
			}
			if incReplied {
				st.Replied++
			}
			if incDryRun {
				st.DryRun++
			}
			if incFailed {
				st.Failed++
			}
			_ = d.saveStateLocked()
		}
		d.mu.Unlock()
	}
}

func (d *Dispatcher) recordDirectMonitorItem(
	run contracts.Run,
	targetID string,
	targetName string,
	rawSource string,
	trigger string,
	trimmedText string,
	isDryRun bool,
	deliverErr error,
	directMsg RelayMessage,
	origin *directDeliverOrigin,
) {
	if d.monitorFeed == nil {
		return
	}
	now := time.Now().UTC()
	sourceContainerID := targetID
	containerName := targetName
	sourceURL := deriveSourceURL(targetID, []RelayMessage{directMsg})
	var sourceMsgs []MonitorSourceMessage
	if origin != nil {
		if origin.SourceContainerID != "" {
			sourceContainerID = origin.SourceContainerID
		}
		if origin.ContainerName != "" {
			containerName = origin.ContainerName
		}
		if origin.SourceURL != "" {
			sourceURL = origin.SourceURL
		}
		if len(origin.Messages) > 0 {
			sourceMsgs = monitorMessagesFromRelay(origin.Messages)
		}
	}
	if containerName == "" {
		containerName = sourceContainerID
	}
	targetContainerID := run.TargetGroupID
	if targetContainerID == "" {
		targetContainerID = targetID
	}

	isForward := strings.EqualFold(rawSource, "forward")
	failed := !isDryRun && (deliverErr != nil || run.Outcome == contracts.OutcomeFailed || run.Delivery == contracts.DeliveryFailed)
	unknown := !isDryRun && (run.Delivery == contracts.DeliveryUnknown || run.Outcome == contracts.OutcomeUnknown)

	var category, reason string
	switch {
	case unknown:
		category = "unknown"
		if isForward {
			reason = "跨平台转告状态未知"
		} else {
			reason = "直发状态未知"
		}
	case failed:
		category = "failed"
		if isForward {
			reason = "跨平台转告失败"
		} else {
			reason = "直发失败"
		}
	case isForward:
		category = "forwarded"
		if isDryRun {
			reason = "跨平台转告 (试运行演练)"
		} else {
			reason = "跨平台转告"
		}
	case isDryRun:
		category = "dry_run"
		reason = "试运行演练生成"
	default:
		category = "replied"
		reason = "AI 回复已发出"
	}

	outcome := string(run.Outcome)
	if outcome == "" {
		if isDryRun {
			outcome = string(contracts.OutcomeSuppressed)
		} else if unknown {
			outcome = string(contracts.OutcomeUnknown)
		} else if failed {
			outcome = string(contracts.OutcomeFailed)
		} else {
			outcome = string(contracts.OutcomeReplied)
		}
	}
	delivery := string(run.Delivery)
	if delivery == "" {
		if isDryRun {
			delivery = string(contracts.DeliveryNotStarted)
		} else if unknown {
			delivery = string(contracts.DeliveryUnknown)
		} else if failed {
			delivery = string(contracts.DeliveryFailed)
		} else {
			delivery = string(contracts.DeliveryConfirmed)
		}
	}

	item := MonitorItem{
		RunID:             run.ID,
		OccurredAt:        now,
		Platform:          platformForContainer(sourceContainerID),
		SourceContainerID: sourceContainerID,
		TargetContainerID: targetContainerID,
		ContainerName:     containerName,
		SourceURL:         sourceURL,
		Trigger:           trigger,
		Category:          category,
		Outcome:           outcome,
		Delivery:          delivery,
		Useful:            true,
		Highlight:         true,
		Reason:            reason,
		Messages:          sourceMsgs,
		ReplyText:         trimmedText,
	}
	d.monitorFeed.Append(item)

	d.mu.Lock()
	if st := d.dailyContainerStatsLocked(sourceContainerID, containerName, sourceURL, now); st != nil {
		st.Useful++
		switch {
		case isDryRun:
			st.DryRun++
		case unknown || failed:
			st.Failed++
		case isForward:
			st.Forwarded++
		default:
			st.Replied++
		}
		_ = d.saveStateLocked()
	}
	d.mu.Unlock()
}

func parseMonitorRange(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "today":
		return "today", true
	case "7d":
		return "7d", true
	case "all":
		return "all", true
	default:
		return "", false
	}
}

func monitorRangeStart(rangeName string, now time.Time) time.Time {
	localNow := now.In(time.Local)
	startOfToday := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, time.Local)
	switch rangeName {
	case "today":
		return startOfToday
	case "7d":
		return startOfToday.AddDate(0, 0, -6)
	default:
		return time.Time{}
	}
}

func matchesMonitorCategory(item MonitorItem, category string) bool {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "", "all":
		return true
	case "useful":
		return item.Useful
	case "highlight":
		return item.Highlight
	case "failed":
		return item.Category == "failed" || item.Category == "unknown" ||
			item.Delivery == string(contracts.DeliveryFailed) || item.Delivery == string(contracts.DeliveryUnknown)
	default:
		return strings.EqualFold(item.Category, category)
	}
}

func matchesMonitorQuery(item MonitorItem, lowerQuery string) bool {
	if lowerQuery == "" {
		return true
	}
	if strings.Contains(strings.ToLower(item.ContainerName), lowerQuery) ||
		strings.Contains(strings.ToLower(item.ReplyText), lowerQuery) ||
		strings.Contains(strings.ToLower(item.Reason), lowerQuery) {
		return true
	}
	for _, msg := range item.Messages {
		if strings.Contains(strings.ToLower(msg.Content), lowerQuery) ||
			strings.Contains(strings.ToLower(msg.SenderName), lowerQuery) {
			return true
		}
	}
	return false
}

func (d *Dispatcher) handleMonitorFeed(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	rangeName, ok := parseMonitorRange(q.Get("range"))
	if !ok {
		http.Error(w, "invalid range; expected today, 7d, or all", http.StatusBadRequest)
		return
	}
	platformFilter := strings.ToLower(strings.TrimSpace(q.Get("platform")))
	containerFilter := strings.TrimSpace(q.Get("containerId"))
	categoryFilter := strings.TrimSpace(q.Get("category"))
	lowerQuery := strings.ToLower(strings.TrimSpace(q.Get("query")))
	limit := monitorFeedDefaultLimit
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 {
			limit = monitorFeedDefaultLimit
		} else if parsed > monitorFeedMaxLimit {
			limit = monitorFeedMaxLimit
		} else {
			limit = parsed
		}
	}

	cutoff := monitorRangeStart(rangeName, time.Now())
	var snapshot []MonitorItem
	if d.monitorFeed != nil {
		snapshot = d.monitorFeed.Snapshot()
	}

	type indexedItem struct {
		idx  int
		item MonitorItem
	}
	matched := make([]indexedItem, 0, len(snapshot))
	for idx, item := range snapshot {
		if !cutoff.IsZero() && item.OccurredAt.In(time.Local).Before(cutoff) {
			continue
		}
		if platformFilter != "" && !strings.EqualFold(item.Platform, platformFilter) {
			continue
		}
		if containerFilter != "" && item.SourceContainerID != containerFilter && item.TargetContainerID != containerFilter {
			continue
		}
		if !matchesMonitorCategory(item, categoryFilter) {
			continue
		}
		if !matchesMonitorQuery(item, lowerQuery) {
			continue
		}
		matched = append(matched, indexedItem{idx: idx, item: item})
	}

	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].item.OccurredAt.Equal(matched[j].item.OccurredAt) {
			return matched[i].item.OccurredAt.After(matched[j].item.OccurredAt)
		}
		return matched[i].idx > matched[j].idx
	})

	total := len(matched)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	items := make([]MonitorItem, len(matched))
	for i, entry := range matched {
		items[i] = entry.item
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(monitorFeedResponse{
		Items: items,
		Total: total,
		Range: rangeName,
	})
}

func (d *Dispatcher) handleMonitorSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rangeName, ok := parseMonitorRange(r.URL.Query().Get("range"))
	if !ok {
		http.Error(w, "invalid range; expected today, 7d, or all", http.StatusBadRequest)
		return
	}

	now := time.Now()
	cutoff := monitorRangeStart(rangeName, now)
	todayKey := localDayKey(now)
	sevenDayCutoff := now.In(time.Local).AddDate(0, 0, -6).Format("2006-01-02")

	summary := MonitorSummary{
		Range:       rangeName,
		ByPlatform:  make(map[string]*DailyContainerStats),
		ByContainer: make(map[string]*DailyContainerStats),
	}

	d.mu.Lock()
	hasDailyStats := len(d.state.DailyStats) > 0
	for day, containers := range d.state.DailyStats {
		switch rangeName {
		case "today":
			if day != todayKey {
				continue
			}
		case "7d":
			if day < sevenDayCutoff {
				continue
			}
		}
		for cid, st := range containers {
			if st == nil {
				continue
			}
			platform := st.Platform
			if platform == "" {
				platform = platformForContainer(cid)
			}
			summary.TotalReceived += st.Received
			summary.TotalUseful += st.Useful
			summary.TotalReplied += st.Replied
			summary.TotalDryRun += st.DryRun
			summary.TotalForwarded += st.Forwarded
			summary.TotalFailed += st.Failed

			cAgg := summary.ByContainer[cid]
			if cAgg == nil {
				cAgg = &DailyContainerStats{
					Platform:    platform,
					ContainerID: cid,
				}
				summary.ByContainer[cid] = cAgg
			}
			cAgg.Received += st.Received
			cAgg.Useful += st.Useful
			cAgg.Replied += st.Replied
			cAgg.DryRun += st.DryRun
			cAgg.Forwarded += st.Forwarded
			cAgg.Failed += st.Failed
			if st.Name != "" && (cAgg.Name == "" || cAgg.Name == cid) {
				cAgg.Name = st.Name
			}
			if st.SourceURL != "" && cAgg.SourceURL == "" {
				cAgg.SourceURL = st.SourceURL
			}
			if st.LastActiveAt != nil && (cAgg.LastActiveAt == nil || st.LastActiveAt.After(*cAgg.LastActiveAt)) {
				ts := *st.LastActiveAt
				cAgg.LastActiveAt = &ts
			}

			pAgg := summary.ByPlatform[platform]
			if pAgg == nil {
				pAgg = &DailyContainerStats{
					Platform: platform,
				}
				summary.ByPlatform[platform] = pAgg
			}
			pAgg.Received += st.Received
			pAgg.Useful += st.Useful
			pAgg.Replied += st.Replied
			pAgg.DryRun += st.DryRun
			pAgg.Forwarded += st.Forwarded
			pAgg.Failed += st.Failed
			if st.LastActiveAt != nil && (pAgg.LastActiveAt == nil || st.LastActiveAt.After(*pAgg.LastActiveAt)) {
				ts := *st.LastActiveAt
				pAgg.LastActiveAt = &ts
			}
		}
	}
	fallbackStats := d.state.Stats
	d.mu.Unlock()

	if d.monitorFeed != nil {
		for _, item := range d.monitorFeed.Snapshot() {
			if !cutoff.IsZero() && item.OccurredAt.In(time.Local).Before(cutoff) {
				continue
			}
			if item.Category == "unknown" || item.Delivery == string(contracts.DeliveryUnknown) {
				summary.TotalUnknown++
			}
		}
	}

	if rangeName == "all" && !hasDailyStats {
		summary.TotalReceived = fallbackStats.TotalReceived
		summary.TotalReplied = fallbackStats.TotalReplied
		summary.TotalDryRun = fallbackStats.TotalDryRun
		summary.TotalFailed = fallbackStats.TotalSendFailed
		if fallbackStats.TotalUnknown > summary.TotalUnknown {
			summary.TotalUnknown = fallbackStats.TotalUnknown
		}
	} else if rangeName == "all" && fallbackStats.TotalUnknown > summary.TotalUnknown {
		summary.TotalUnknown = fallbackStats.TotalUnknown
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(summary)
}
