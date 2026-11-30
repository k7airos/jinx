package dispatcher

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestMonitorDeriveSourceURLAndPlatform(t *testing.T) {
	if got := platformForContainer(groupA); got != "wechat" {
		t.Fatalf("platformForContainer(%q) = %q, want wechat", groupA, got)
	}
	if got := platformForContainer("bilibili:BV1example0001"); got != "bilibili" {
		t.Fatalf("platformForContainer(bilibili) = %q, want bilibili", got)
	}
	if got := platformForContainer("v2ex:t-100001"); got != "v2ex" {
		t.Fatalf("platformForContainer(v2ex) = %q, want v2ex", got)
	}
	if got := platformForContainer("unknown-container"); got != "wechat" {
		t.Fatalf("platformForContainer(invalid) = %q, want wechat default", got)
	}

	// Explicit https page_url in ReplyContext takes precedence.
	msgsWithHTTPS := []RelayMessage{
		{ReplyContext: json.RawMessage(`{"page_url":"https://www.v2ex.com/t/999999#reply1"}`)},
	}
	if got := deriveSourceURL("v2ex:t-100001", msgsWithHTTPS); got != "https://www.v2ex.com/t/999999#reply1" {
		t.Fatalf("deriveSourceURL with https page_url = %q", got)
	}

	// Non-https page_url is ignored and falls back to container derivation.
	msgsWithHTTP := []RelayMessage{
		{ReplyContext: json.RawMessage(`{"page_url":"http://insecure.example.com/p/1"}`)},
	}
	if got := deriveSourceURL("bilibili:BV1example0001", msgsWithHTTP); got != "https://www.bilibili.com/video/BV1example0001" {
		t.Fatalf("deriveSourceURL bilibili fallback = %q", got)
	}
	if got := deriveSourceURL("v2ex:t-100001", nil); got != "https://www.v2ex.com/t/100001" {
		t.Fatalf("deriveSourceURL v2ex:t- = %q", got)
	}
	if got := deriveSourceURL("v2ex:200002", nil); got != "https://www.v2ex.com/t/200002" {
		t.Fatalf("deriveSourceURL v2ex:<id> = %q", got)
	}
	if got := deriveSourceURL(groupA, nil); got != "" {
		t.Fatalf("deriveSourceURL wechat = %q, want empty", got)
	}
}

func TestMonitorFeedFilteringTruncationAndSummaryRanges(t *testing.T) {
	d := newTestDispatcher(t, testConfig())
	cfgPath := d.cfgFile
	defer d.Close()

	now := time.Now().UTC()
	localNow := time.Now()
	startOfToday := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, time.Local)
	todayTime := startOfToday.Add(2 * time.Hour).UTC()
	if todayTime.After(now) {
		todayTime = now
	}
	threeDaysAgo := startOfToday.AddDate(0, 0, -3).Add(time.Hour).UTC()
	tenDaysAgo := startOfToday.AddDate(0, 0, -10).Add(time.Hour).UTC()

	longMsg := strings.Repeat("问", monitorMaxMessageRunes+150)
	longReply := strings.Repeat("答", monitorMaxReplyRunes+250)

	// Append items across today, 3d ago, and 10d ago.
	d.monitorFeed.Append(MonitorItem{
		RunID:             "run-today-replied",
		OccurredAt:        todayTime,
		Platform:          "bilibili",
		SourceContainerID: "bilibili:BV1example0001",
		TargetContainerID: "bilibili:BV1example0001",
		ContainerName:     "B站示例视频",
		SourceURL:         "https://www.bilibili.com/video/BV1example0001",
		Trigger:           "mention",
		Category:          "replied",
		Outcome:           "replied",
		Delivery:          "confirmed",
		Useful:            true,
		Highlight:         true,
		Reason:            "被 @ 提及 · AI 回复已发出",
		Messages: []MonitorSourceMessage{
			{ID: "m1", SenderName: "Alice", Content: longMsg, Timestamp: todayTime.UnixMilli()},
		},
		ReplyText: longReply,
	})
	d.monitorFeed.Append(MonitorItem{
		RunID:             "run-3d-failed",
		OccurredAt:        threeDaysAgo,
		Platform:          "v2ex",
		SourceContainerID: "v2ex:t-100001",
		TargetContainerID: "v2ex:t-100001",
		ContainerName:     "V2EX 示例贴",
		SourceURL:         "https://www.v2ex.com/t/100001",
		Trigger:           "debounce",
		Category:          "unknown",
		Outcome:           "unknown",
		Delivery:          "unknown",
		Useful:            false,
		Highlight:         true,
		Reason:            "发送状态未知",
		Messages: []MonitorSourceMessage{
			{ID: "m2", SenderName: "Bob", Content: "请教部署问题", Timestamp: threeDaysAgo.UnixMilli()},
		},
	})
	d.monitorFeed.Append(MonitorItem{
		RunID:             "run-10d-dryrun",
		OccurredAt:        tenDaysAgo,
		Platform:          "wechat",
		SourceContainerID: groupA,
		TargetContainerID: groupA,
		ContainerName:     "示例群A",
		Trigger:           "promo",
		Category:          "dry_run",
		Outcome:           "suppressed",
		Delivery:          "not_started",
		Useful:            true,
		Highlight:         true,
		Reason:            "命中业务关键词 · 试运行演练生成",
		Messages: []MonitorSourceMessage{
			{ID: "m3", SenderName: "Carol", Content: "有没有好用的监控工具", Timestamp: tenDaysAgo.UnixMilli()},
		},
		ReplyText: "可以试试我们的示例工具",
	})

	// Verify file permissions are 0600.
	feedPath := filepath.Join(filepath.Dir(cfgPath), "logs", "monitor_feed.jsonl")
	info, err := os.Stat(feedPath)
	if err != nil {
		t.Fatalf("stat monitor_feed.jsonl: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("monitor_feed.jsonl mode = %o, want 0600", perm)
	}

	handler := d.Handler()
	getFeed := func(rawQuery string) monitorFeedResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v1/monitor/feed?"+rawQuery, nil)
		req.Host = "127.0.0.1"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/monitor/feed?%s status=%d body=%s", rawQuery, rec.Code, rec.Body.String())
		}
		var resp monitorFeedResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode feed: %v", err)
		}
		return resp
	}

	// Range filtering: today vs 7d vs all.
	todayResp := getFeed("range=today")
	if todayResp.Total != 1 || len(todayResp.Items) != 1 || todayResp.Items[0].RunID != "run-today-replied" {
		t.Fatalf("today feed unexpected: %+v", todayResp)
	}
	if got := utf8.RuneCountInString(todayResp.Items[0].Messages[0].Content); got != monitorMaxMessageRunes {
		t.Fatalf("message content rune len = %d, want %d", got, monitorMaxMessageRunes)
	}
	if got := utf8.RuneCountInString(todayResp.Items[0].ReplyText); got != monitorMaxReplyRunes {
		t.Fatalf("reply text rune len = %d, want %d", got, monitorMaxReplyRunes)
	}

	sevenResp := getFeed("range=7d")
	if sevenResp.Total != 2 || len(sevenResp.Items) != 2 {
		t.Fatalf("7d feed total=%d len=%d, want 2", sevenResp.Total, len(sevenResp.Items))
	}
	// Newest first.
	if sevenResp.Items[0].RunID != "run-today-replied" || sevenResp.Items[1].RunID != "run-3d-failed" {
		t.Fatalf("7d feed ordering unexpected: %+v", sevenResp.Items)
	}

	allResp := getFeed("range=all&limit=2")
	if allResp.Total != 3 || len(allResp.Items) != 2 {
		t.Fatalf("all feed with limit=2: total=%d len=%d, want total=3 len=2", allResp.Total, len(allResp.Items))
	}

	// Category & query & platform filters.
	failedResp := getFeed("range=all&category=failed")
	if failedResp.Total != 1 || failedResp.Items[0].RunID != "run-3d-failed" {
		t.Fatalf("failed category should include unknown delivery: %+v", failedResp)
	}
	usefulResp := getFeed("range=all&category=useful")
	if usefulResp.Total != 2 {
		t.Fatalf("useful category total=%d, want 2", usefulResp.Total)
	}
	queryResp := getFeed("range=all&query=bob")
	if queryResp.Total != 1 || queryResp.Items[0].RunID != "run-3d-failed" {
		t.Fatalf("case-insensitive sender query failed: %+v", queryResp)
	}
	platResp := getFeed("range=all&platform=bilibili&containerId=bilibili:BV1example0001")
	if platResp.Total != 1 || platResp.Items[0].RunID != "run-today-replied" {
		t.Fatalf("platform+container filter failed: %+v", platResp)
	}

	// Summary fallback when DailyStats is empty on range=all.
	d.mu.Lock()
	d.state.Stats.TotalReceived = 42
	d.state.Stats.TotalReplied = 7
	d.state.Stats.TotalDryRun = 3
	d.state.Stats.TotalSendFailed = 2
	d.state.Stats.TotalUnknown = 1
	d.mu.Unlock()

	getSummary := func(rng string) MonitorSummary {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v1/monitor/summary?range="+rng, nil)
		req.Host = "127.0.0.1"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/monitor/summary?range=%s status=%d body=%s", rng, rec.Code, rec.Body.String())
		}
		var s MonitorSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
			t.Fatalf("decode summary: %v", err)
		}
		return s
	}

	fallbackAll := getSummary("all")
	if fallbackAll.TotalReceived != 42 || fallbackAll.TotalReplied != 7 || fallbackAll.TotalDryRun != 3 || fallbackAll.TotalFailed != 2 || fallbackAll.TotalUnknown != 1 {
		t.Fatalf("fallback all summary unexpected: %+v", fallbackAll)
	}

	// Populate DailyStats across today, 3d ago, and 10d ago, and verify summary aggregation.
	d.mu.Lock()
	d.state.DailyStats = map[string]map[string]*DailyContainerStats{
		localDayKey(todayTime): {
			"bilibili:BV1example0001": {
				Platform:    "bilibili",
				ContainerID: "bilibili:BV1example0001",
				Name:        "B站示例视频",
				SourceURL:   "https://www.bilibili.com/video/BV1example0001",
				Received:    10,
				Useful:      4,
				Replied:     3,
			},
		},
		localDayKey(threeDaysAgo): {
			"v2ex:t-100001": {
				Platform:    "v2ex",
				ContainerID: "v2ex:t-100001",
				Name:        "V2EX 示例贴",
				Received:    5,
				Useful:      1,
				Failed:      1,
			},
		},
		localDayKey(tenDaysAgo): {
			groupA: {
				Platform:    "wechat",
				ContainerID: groupA,
				Name:        "示例群A",
				Received:    20,
				Useful:      2,
				DryRun:      2,
			},
		},
	}
	d.mu.Unlock()

	sumToday := getSummary("today")
	if sumToday.TotalReceived != 10 || sumToday.TotalReplied != 3 || sumToday.ByPlatform["bilibili"].Received != 10 {
		t.Fatalf("today summary unexpected: %+v", sumToday)
	}
	sum7d := getSummary("7d")
	if sum7d.TotalReceived != 15 || sum7d.TotalReplied != 3 || sum7d.TotalFailed != 1 || sum7d.TotalUnknown != 1 {
		t.Fatalf("7d summary unexpected: %+v", sum7d)
	}
	sumAll := getSummary("all")
	if sumAll.TotalReceived != 35 || sumAll.TotalDryRun != 2 || len(sumAll.ByContainer) != 3 || len(sumAll.ByPlatform) != 3 {
		t.Fatalf("all summary unexpected: %+v", sumAll)
	}
}

func TestMonitorAuditAndIncomingDailyStats(t *testing.T) {
	cfg := testConfig()
	rule := cfg.Rules.GroupRules[groupA]
	rule.BatchSize = 10
	rule.IdleTimeoutSec = 60
	rule.MaxBatchWaitSec = 60
	cfg.Rules.GroupRules[groupA] = rule
	d := newTestDispatcher(t, cfg)
	defer d.Close()

	// Non-echo incoming message increments DailyStats.Received; echo does not.
	msg := testMessage(groupA, "inc-1")
	msg.SenderName = "张三"
	msg.Content = "你好，请问怎么配置"
	if err := d.handleIncomingMessage(msg, "ev-1"); err != nil {
		t.Fatalf("handleIncomingMessage: %v", err)
	}
	echo := testMessage(groupA, "inc-echo-1")
	echo.IsEcho = true
	echo.Content = "这是回声"
	if err := d.handleIncomingMessage(echo, "ev-2"); err != nil {
		t.Fatalf("handleIncomingMessage echo: %v", err)
	}

	b := batch{
		TraceID:   "run-audit-sent-1",
		GroupID:   groupA,
		Messages:  []RelayMessage{msg},
		Rule:      GroupRule{Target: "测试群A", TargetGroupID: groupA},
		Reason:    "mention",
		Mentioned: true,
	}
	d.audit(b, "sent", "你好，可以直接在控制台配置。")
	d.audit(batch{
		TraceID:  "run-audit-blocked-1",
		GroupID:  groupA,
		Messages: []RelayMessage{msg},
		Rule:     GroupRule{Target: "测试群A", TargetGroupID: groupA},
		Reason:   "debounce",
	}, "gate_blocked", "content gate rejected: noise")

	items := d.monitorFeed.Snapshot()
	if len(items) != 2 {
		t.Fatalf("expected 2 monitor items, got %d", len(items))
	}
	sentItem := items[0]
	if sentItem.Category != "replied" || !sentItem.Useful || !sentItem.Highlight {
		t.Fatalf("sent item classification unexpected: %+v", sentItem)
	}
	if sentItem.ReplyText != "你好，可以直接在控制台配置。" {
		t.Fatalf("sent item ReplyText = %q", sentItem.ReplyText)
	}
	if len(sentItem.Messages) != 1 || sentItem.Messages[0].SenderName != "张三" || sentItem.Messages[0].Content != msg.Content {
		t.Fatalf("sent item Messages unexpected: %+v", sentItem.Messages)
	}

	blockedItem := items[1]
	if blockedItem.Category != "blocked" || blockedItem.ReplyText != "" {
		t.Fatalf("blocked item unexpected: %+v", blockedItem)
	}

	d.mu.Lock()
	todayStats := d.state.DailyStats[localDayKey(time.Now())][groupA]
	d.mu.Unlock()
	if todayStats == nil || todayStats.Received != 1 || todayStats.Replied != 1 || todayStats.Useful != 1 {
		t.Fatalf("daily stats unexpected: %+v", todayStats)
	}
}

func TestMonitorConfirmationUpdateSurvivesRestart(t *testing.T) {
	d := newTestDispatcher(t, testConfig())
	cfgPath := d.cfgFile

	replyText := "已收到，正在处理"
	startedAt := time.Now().UTC().Add(-2 * time.Second)
	conf := prepareConfirmation(t, d, "src-msg-1", replyText, startedAt)
	runID := conf.RunID

	d.monitorFeed.Append(MonitorItem{
		RunID:             runID,
		OccurredAt:        conf.SubmissionStartedAt,
		Platform:          "wechat",
		SourceContainerID: groupA,
		TargetContainerID: groupA,
		ContainerName:     "群A",
		Trigger:           "mention",
		Category:          "replied",
		Outcome:           "pending",
		Delivery:          "submitted",
		Useful:            true,
		Highlight:         true,
		Messages:          []MonitorSourceMessage{{ID: "src-msg-1", SenderName: "User", Content: "@bot hi"}},
		ReplyText:         replyText,
	})

	d.mu.Lock()
	echo := testMessage(groupA, "echo-confirm-1")
	echo.IsEcho = true
	echo.Content = replyText
	echo.Timestamp = conf.SubmissionStartedAt.Add(time.Second).UnixMilli()
	if err := d.receiveConfirmationLocked(conf, echo, "ev-echo-1", time.Now().UTC(), 10); err != nil {
		d.mu.Unlock()
		t.Fatalf("receiveConfirmationLocked: %v", err)
	}
	d.mu.Unlock()
	d.Close()

	// Reopen dispatcher from the same config/state directory and verify persistence.
	reloaded, err := NewDispatcher(cfgPath)
	if err != nil {
		t.Fatalf("NewDispatcher reload: %v", err)
	}
	defer reloaded.Close()

	items := reloaded.monitorFeed.Snapshot()
	if len(items) != 1 {
		t.Fatalf("reloaded monitorFeed len = %d, want 1", len(items))
	}
	if items[0].RunID != runID || items[0].Delivery != "confirmed" || items[0].Outcome != "replied" {
		t.Fatalf("reloaded item confirmation not persisted: %+v", items[0])
	}
}

func TestMonitorForwardPreservesOriginAndReply(t *testing.T) {
	cfg := testConfig()
	cfg.Rules.ForwardRules = []ForwardRule{
		{
			ID:                "v2ex-to-wx-monitor",
			Enabled:           true,
			SourceContainerID: "v2ex:t-100001",
			TargetContainerID: groupA,
			DryRun:            true,
			Template:          "[V2EX] {{sender}}: {{content}}",
		},
	}
	d := newTestDispatcher(t, cfg)
	cfgPath := d.cfgFile

	msg := RelayMessage{
		ID:         "v2ex-reply-1",
		Platform:   "v2ex",
		Source:     "v2ex:ego",
		GroupID:    "v2ex:t-100001",
		GroupName:  "V2EX 示例主题",
		SenderID:   "member-1",
		SenderName: "V友小明",
		Type:       1,
		Content:    "这个新工具支持多平台转发吗？",
		Action:     "forward",
		Timestamp:  time.Now().UnixMilli(),
	}
	d.runForwardRule(cfg.Rules.ForwardRules[0], msg)

	items := d.monitorFeed.Snapshot()
	if len(items) != 1 {
		t.Fatalf("expected 1 forwarded monitor item, got %d", len(items))
	}
	got := items[0]
	if got.Category != "forwarded" {
		t.Fatalf("forwarded item category = %q, want forwarded", got.Category)
	}
	if got.SourceContainerID != "v2ex:t-100001" || got.TargetContainerID != groupA {
		t.Fatalf("forwarded containers unexpected: src=%q dst=%q", got.SourceContainerID, got.TargetContainerID)
	}
	if got.Platform != "v2ex" || got.ContainerName != "V2EX 示例主题" {
		t.Fatalf("forwarded metadata unexpected: platform=%q name=%q", got.Platform, got.ContainerName)
	}
	if got.SourceURL != "https://www.v2ex.com/t/100001" {
		t.Fatalf("forwarded source_url = %q, want https://www.v2ex.com/t/100001", got.SourceURL)
	}
	if len(got.Messages) != 1 || got.Messages[0].SenderName != "V友小明" || got.Messages[0].Content != msg.Content {
		t.Fatalf("forwarded origin message not preserved: %+v", got.Messages)
	}
	wantReply := fmt.Sprintf("[V2EX] %s: %s", msg.SenderName, msg.Content)
	if got.ReplyText != wantReply {
		t.Fatalf("forwarded ReplyText = %q, want %q", got.ReplyText, wantReply)
	}
	d.Close()

	// Verify restart preserves forwarded item and daily stats.
	reloaded, err := NewDispatcher(cfgPath)
	if err != nil {
		t.Fatalf("reload dispatcher: %v", err)
	}
	defer reloaded.Close()

	reloadedItems := reloaded.monitorFeed.Snapshot()
	if len(reloadedItems) != 1 || reloadedItems[0].ReplyText != wantReply || len(reloadedItems[0].Messages) != 1 {
		t.Fatalf("reloaded forwarded item unexpected: %+v", reloadedItems)
	}
	reloaded.mu.Lock()
	st := reloaded.state.DailyStats[localDayKey(time.Now())]["v2ex:t-100001"]
	reloaded.mu.Unlock()
	if st == nil || st.DryRun != 1 || st.Useful != 1 {
		t.Fatalf("reloaded daily stats unexpected: %+v", st)
	}
}

func TestMonitorDirectDeliverRecordsNonForwardItem(t *testing.T) {
	cfg := testConfig()
	d := newTestDispatcher(t, cfg)
	defer d.Close()

	resp, err := d.DirectDeliver(context.Background(), DirectDeliverRequest{
		TargetContainerID: groupA,
		Text:              "直发演练正文",
		IdempotencyKey:    "direct-mon-1",
		Source:            "ops",
		DryRun:            true,
	})
	if err != nil {
		t.Fatalf("DirectDeliver: %v", err)
	}
	if !resp.DryRun {
		t.Fatalf("expected dry_run response")
	}

	items := d.monitorFeed.Snapshot()
	if len(items) != 1 {
		t.Fatalf("expected 1 direct monitor item, got %d", len(items))
	}
	if items[0].Category != "dry_run" || items[0].ReplyText != "直发演练正文" || items[0].RunID != resp.RunID {
		t.Fatalf("direct monitor item unexpected: %+v", items[0])
	}
}
