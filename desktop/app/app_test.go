package app

import (
	"context"
	"strings"
	"testing"

	"jinx-desktop/client"

	"github.com/egoist/mygo/ui"
)

var forbiddenDevJargon = []string{
	"JSON null",
	"JSON []",
	"reset_required",
	"persisted: false",
	"正交状态机",
	"四级权限证据链",
	"乐观锁",
	"SSE 域",
	"应用实时更新",
}

func newTestedStore(t *testing.T, scenario string) (*Store, *client.MockClient, *ui.Tester) {
	t.Helper()
	mock := client.NewMockClient(scenario)
	store := NewStore(mock, false)
	store.LoadAll(context.Background())
	tt := ui.NewTester(store.View, 1380, 900)
	tt.Frame()
	return store, mock, tt
}

func assertHasText(t *testing.T, tt *ui.Tester, needle string) {
	t.Helper()
	if tt.HasText(needle) {
		return
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, needle) {
			return
		}
	}
	t.Fatalf("expected UI to contain text %q; visible=%v", needle, tt.Texts())
}

func assertNoText(t *testing.T, tt *ui.Tester, forbidden string) {
	t.Helper()
	for _, txt := range tt.Texts() {
		if strings.Contains(strings.ToLower(txt), strings.ToLower(forbidden)) {
			t.Fatalf("unexpected forbidden text %q found in %q", forbidden, txt)
		}
	}
}

func assertZeroDeveloperJargon(t *testing.T, tt *ui.Tester, screen string) {
	t.Helper()
	for _, jargon := range forbiddenDevJargon {
		for _, txt := range tt.Texts() {
			if strings.Contains(strings.ToLower(txt), strings.ToLower(jargon)) {
				t.Fatalf("screen %s leaked developer jargon %q in %q", screen, jargon, txt)
			}
		}
	}
}

func clickMust(t *testing.T, tt *ui.Tester, target string) {
	t.Helper()
	if err := tt.Click(target); err != nil {
		t.Fatalf("tt.Click(%q) failed: %v", target, err)
	}
	tt.Frame()
}

func TestNavigationThemeTimeRangeAndZeroJargon(t *testing.T) {
	store, _, tt := newTestedStore(t, "full")

	// Brand header & 4-item navigation & quiet footer pill
	assertHasText(t, tt, "JINX 运营监看台")
	assertHasText(t, tt, "AI 渠道值守与互动中心")
	assertHasText(t, tt, "沙盒演示")
	assertHasText(t, tt, "实时同步中")
	assertNoText(t, tt, "127.0.0.1:8090")
	assertNoText(t, tt, "运维与审计")
	assertNoText(t, tt, "配置编排")
	assertZeroDeveloperJargon(t, tt, "运营总览")

	// Overview KPIs & activity
	assertHasText(t, tt, "AI 已发出回复")
	assertHasText(t, tt, "抓取评论与消息")
	assertHasText(t, tt, "筛出有效线索")
	assertHasText(t, tt, "当前运行状态")
	assertHasText(t, tt, "AI 刚刚做了什么")
	assertHasText(t, tt, "各渠道状态简报")
	assertHasText(t, tt, "需要关注")

	// Time range switcher: 今日 -> 近 7 天 -> 累计
	clickMust(t, tt, "近 7 天")
	if store.TimeRangeKey() != "7d" {
		t.Fatalf("expected TimeRangeKey=7d, got %q", store.TimeRangeKey())
	}
	clickMust(t, tt, "累计")
	if store.TimeRangeKey() != "all" {
		t.Fatalf("expected TimeRangeKey=all, got %q", store.TimeRangeKey())
	}
	clickMust(t, tt, "今日")
	if store.TimeRangeKey() != "today" {
		t.Fatalf("expected TimeRangeKey=today, got %q", store.TimeRangeKey())
	}

	// Light / Dark toggle
	clickMust(t, tt, "深色")
	if !store.DarkMode {
		t.Fatalf("expected DarkMode=true after toggle")
	}
	assertHasText(t, tt, "浅色")
	clickMust(t, tt, "浅色")
	if store.DarkMode {
		t.Fatalf("expected DarkMode=false after toggle back")
	}

	// Navigate all 4 views and verify zero developer jargon on every primary screen
	for _, nav := range []struct {
		item     string
		expected string
	}{
		{"互动明细", "AI 已回复"},
		{"监控管理", "新增群配置"},
		{"系统与设置", "紧急总闸"},
		{"运营总览", "AI 刚刚做了什么"},
	} {
		clickMust(t, tt, nav.item)
		assertHasText(t, tt, nav.expected)
		assertZeroDeveloperJargon(t, tt, nav.item)
	}
}

func TestOverviewRecentRepliesAndCuratedLeadsTab(t *testing.T) {
	store, _, tt := newTestedStore(t, "full")

	// Default tab shows recent replies with full reply text
	assertHasText(t, tt, "产品体验交流群")
	assertHasText(t, tt, "支持把 B站评论和 V2EX 的线索统一汇总")

	// Switch to 精选线索 tab
	clickMust(t, tt, "精选线索")
	if store.OverviewTab != 1 {
		t.Fatalf("expected OverviewTab=1, got %d", store.OverviewTab)
	}
	assertHasText(t, tt, "MacOS 效率工具深度评测")
}

func TestFeedFiltersConversationDrawerAndExternalURL(t *testing.T) {
	origOpen := openExternalURL
	defer func() { openExternalURL = origOpen }()

	var openedURLs []string
	openExternalURL = func(raw string) error {
		openedURLs = append(openedURLs, raw)
		return nil
	}

	store, _, tt := newTestedStore(t, "full")
	clickMust(t, tt, "互动明细")

	// Default tab is AI 已回复 (index 0)
	if store.FeedTab != 0 {
		t.Fatalf("expected default FeedTab=0, got %d", store.FeedTab)
	}
	assertHasText(t, tt, "产品体验交流群")

	// Switch to 试运行预览 to see Bilibili video item with SourceURL
	clickMust(t, tt, "试运行预览")
	assertHasText(t, tt, "MacOS 效率工具深度评测")
	assertHasText(t, tt, "打开原视频")

	// Click external URL button and verify hook called without opening drawer
	clickMust(t, tt, "打开原视频")
	if len(openedURLs) != 1 || !strings.Contains(openedURLs[0], "bilibili.com/video/BV1example0001") {
		t.Fatalf("expected bilibili external URL to be opened, got %v", openedURLs)
	}

	// Open conversation drawer for the item
	if store.MonitorFeed == nil || len(store.MonitorFeed.Items) == 0 {
		t.Fatalf("expected dry_run feed items")
	}
	store.OpenFeedItemDrawer(nil, store.MonitorFeed.Items[0])
	tt.Frame()
	if !store.FeedDrawerOpen {
		t.Fatalf("expected FeedDrawerOpen=true")
	}
	assertHasText(t, tt, "完整对话内容")
	assertHasText(t, tt, "试运行生成（未发出）")
	assertHasText(t, tt, "Apple Silicon 原生安装包")
	assertZeroDeveloperJargon(t, tt, "对话详情抽屉")
}

func TestUnknownDeliverySafetyInvariantAndAlertJump(t *testing.T) {
	store, _, tt := newTestedStore(t, "unknown-delivery")

	// Overview shows alert count and clickable alert row
	assertHasText(t, tt, "项待关注")
	if store.MonitorOverview == nil || len(store.MonitorOverview.Alerts) == 0 {
		t.Fatalf("expected alerts in unknown-delivery scenario")
	}

	// Bug Fix #3: Clicking an alert jumps directly to the relevant interaction drawer
	store.JumpToAlert(nil, store.MonitorOverview.Alerts[0])
	tt.Frame()
	if store.ActiveView != ViewFeed || !store.FeedDrawerOpen {
		t.Fatalf("expected JumpToAlert to open Feed conversation drawer (view=%s, open=%v)", store.ActiveView, store.FeedDrawerOpen)
	}

	// Safety invariant: clear human warning, NEVER offer a blind resend button!
	assertHasText(t, tt, "发送结果暂未确认，请先去原页面核对，避免重复发送")
	assertNoText(t, tt, "重新发送")
	assertNoText(t, tt, "重发")
	assertZeroDeveloperJargon(t, tt, "异常待核对抽屉")
}

func TestTargetsOneClickTogglesLiveConfirmModalAddRemoveAndRuleDrawer(t *testing.T) {
	store, _, tt := newTestedStore(t, "full")
	clickMust(t, tt, "监控管理")
	clickMust(t, tt, "B站视频")
	assertHasText(t, tt, "MacOS 效率工具深度评测")
	assertHasText(t, tt, "关键词自动发现视频")

	// 1. One-click toggle scraping OFF and ON (no modal!)
	biliTarget, ok := store.findMonitorTarget("bilibili:BV1example0001")
	if !ok || !biliTarget.ScrapingEnabled {
		t.Fatalf("expected bilibili:BV1example0001 with ScrapingEnabled=true")
	}
	store.ToggleTargetScrape(nil, biliTarget, false)
	tt.Frame()
	if store.LiveConfirmOpen {
		t.Fatalf("turning off scraping MUST NOT open confirmation modal")
	}
	biliTarget, _ = store.findMonitorTarget("bilibili:BV1example0001")
	if biliTarget.ScrapingEnabled {
		t.Fatalf("expected ScrapingEnabled=false after one-click toggle")
	}
	store.ToggleTargetScrape(nil, biliTarget, true)
	tt.Frame()

	// 2. One-click toggle auto-reply OFF and ON (no modal!)
	store.ToggleTargetReply(nil, biliTarget, false)
	tt.Frame()
	biliTarget, _ = store.findMonitorTarget("bilibili:BV1example0001")
	if biliTarget.AutoReplyEnabled {
		t.Fatalf("expected AutoReplyEnabled=false")
	}
	store.ToggleTargetReply(nil, biliTarget, true)
	tt.Frame()

	// 3. Single-step confirmation modal ONLY for 试运行 → 正式对外发信
	clickMust(t, tt, "切为正式发信 MacOS 效率工具深度评测")
	if !store.LiveConfirmOpen {
		t.Fatalf("expected LiveConfirmOpen=true when switching 试运行 -> 正式对外发信")
	}
	assertHasText(t, tt, "开启后 AI 将直接向真实用户发出回复，确认开启吗？")
	// Safety invariant: Confirm button disabled until checkbox checked
	store.ConfirmEnableLiveSend(nil)
	if !store.LiveConfirmOpen {
		t.Fatalf("expected confirm to be blocked before checkbox is checked")
	}
	clickMust(t, tt, "我已确认，允许 AI 直接向真实用户发出回复")
	clickMust(t, tt, "确认开启正式发信")
	if store.LiveConfirmOpen {
		t.Fatalf("expected LiveConfirmOpen=false after confirmed apply")
	}
	biliTarget, _ = store.findMonitorTarget("bilibili:BV1example0001")
	if biliTarget.DryRun {
		t.Fatalf("expected DryRun=false after confirming live send")
	}

	// Switching BACK to 试运行 is instant 1-click (no modal!)
	store.RequestTargetDryRunSwitch(nil, biliTarget, true)
	tt.Frame()
	if store.LiveConfirmOpen {
		t.Fatalf("switching back to 试运行 MUST be instant 1-click without modal")
	}
	biliTarget, _ = store.findMonitorTarget("bilibili:BV1example0001")
	if !biliTarget.DryRun {
		t.Fatalf("expected DryRun=true after 1-click switch back")
	}

	// 4. Add & Remove a new Bilibili video target
	store.AddMonitorTarget(nil, "bilibili", "https://www.bilibili.com/video/BV1example0099", "新增测试视频")
	tt.Frame()
	if _, found := store.findMonitorTarget("bilibili:BV1example0099"); !found {
		t.Fatalf("expected added video target bilibili:BV1example0099 to exist")
	}
	store.RemoveMonitorTarget(nil, "bilibili:BV1example0099", "bilibili")
	tt.Frame()
	if _, found := store.findMonitorTarget("bilibili:BV1example0099"); found {
		t.Fatalf("expected removed video target bilibili:BV1example0099 to be gone")
	}

	// 5. Open target rule drawer & save with single click
	store.OpenTargetDrawer(biliTarget)
	tt.Frame()
	assertHasText(t, tt, "目标规则设置")
	assertHasText(t, tt, "业务触发关键词")
	store.TargetDraft.Tone = "沉稳友好、简明扼要"
	clickMust(t, tt, "保存设置")
	biliTarget, _ = store.findMonitorTarget("bilibili:BV1example0001")
	if biliTarget.Rule.Tone != "沉稳友好、简明扼要" {
		t.Fatalf("expected saved tone, got %q", biliTarget.Rule.Tone)
	}
}

func TestSettingsGlobalPauseAndCollapsibleAdvanced(t *testing.T) {
	store, _, tt := newTestedStore(t, "full")
	clickMust(t, tt, "系统与设置")

	assertHasText(t, tt, "紧急总闸")
	assertHasText(t, tt, "渠道运行模式总控")
	assertHasText(t, tt, "系统健康简报")
	assertHasText(t, tt, "消息采集通道")
	assertHasText(t, tt, "AI 调度引擎")
	assertZeroDeveloperJargon(t, tt, "系统与设置")

	// Advanced section is collapsed by default
	if store.AdvancedSettingsOpen {
		t.Fatalf("expected AdvancedSettingsOpen=false by default")
	}
	assertNoText(t, tt, "后台服务启停管理")

	// Global pause & resume
	clickMust(t, tt, "全部暂停工作")
	if !store.IsGlobalPaused() {
		t.Fatalf("expected IsGlobalPaused=true after clicking 全部暂停工作")
	}
	assertHasText(t, tt, "恢复正常工作")
	clickMust(t, tt, "恢复正常工作")
	if store.IsGlobalPaused() {
		t.Fatalf("expected IsGlobalPaused=false after clicking 恢复正常工作")
	}

	// Expand collapsible advanced section
	clickMust(t, tt, "展开高级设置")
	if !store.AdvancedSettingsOpen {
		t.Fatalf("expected AdvancedSettingsOpen=true after expand")
	}
	assertHasText(t, tt, "后台服务启停管理")
	assertHasText(t, tt, "AI 执行引擎与模型路由概览")
	assertHasText(t, tt, "历史配置变更记录")
}

func TestBugFixesV2EXPlatformAndCancelRunRevision(t *testing.T) {
	store, mock, _ := newTestedStore(t, "full")

	// Bug Fix #2: ContainerPlatform recognizes v2ex: prefix -> "V2EX"
	if got := store.ContainerPlatform("v2ex:t-100001"); got != "V2EX" {
		t.Fatalf("ContainerPlatform(v2ex:t-100001) = %q, want V2EX", got)
	}
	if got := store.ContainerPlatform("bilibili:BV1example0001"); got != "B站" {
		t.Fatalf("ContainerPlatform(bilibili:...) = %q, want B站", got)
	}
	if got := store.ContainerPlatform("100001@chatroom"); got != "微信" {
		t.Fatalf("ContainerPlatform(...@chatroom) = %q, want 微信", got)
	}

	// Bug Fix #1: CancelRun passes run.Revision (NOT s.Controls.Revision)
	runsPage, err := mock.ListRuns(context.Background(), client.RunFilter{Limit: 20})
	if err != nil {
		t.Fatalf("ListRuns failed: %v", err)
	}
	var targetRun *client.RunView
	for i := range runsPage.Data.Items {
		r := runsPage.Data.Items[i]
		if r.Actions.BlockDelivery.Enabled || r.Actions.StopExecution.Enabled {
			targetRun = &r
			break
		}
	}
	if targetRun != nil {
		// Force Controls.Revision to differ from targetRun.Revision to verify CancelRun uses run.Revision
		store.Controls.Revision = "wrong-controls-revision"
		store.CancelRun(nil, *targetRun, "stop_execution")
		if strings.Contains(store.LastToast, "409") || strings.Contains(store.LastToast, "revision") {
			t.Fatalf("CancelRun should pass run.Revision, got toast=%q", store.LastToast)
		}
	}
}
