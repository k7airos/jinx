// Package app implements the JINX executive operations console ("JINX 运营监看台")
// state store, 4-view navigation shell, live-send confirmation workflow, and views.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"jinx-desktop/assets"
	"jinx-desktop/client"
	"jinx-desktop/components"
	"jinx-desktop/theme"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	ViewOverview = "overview"
	ViewFeed     = "feed"
	ViewTargets  = "targets"
	ViewSettings = "settings"
)

// openExternalURL is a package-level hook around components.OpenExternalURL so
// headless UI tests can verify external link launches without spawning macOS `open`.
var openExternalURL = components.OpenExternalURL

// TargetRuleDraft holds human-language edits for a monitored target inside the
// slide-over settings drawer.
type TargetRuleDraft struct {
	ContainerID          string
	Dirty                bool
	TargetLabel          string
	MentionOnly          bool
	Tone                 string
	ResponseGoal         string
	Scenario             string
	PromoKeywordsText    string
	KeywordBlocklistText string
	MaxReplyRunes        string
	ReplyWindowSec       string
	MaxRepliesInWindow   string
	PromoDailyCap        string
}

// Store owns desktop console state, background SSE subscriptions, and workflows.
type Store struct {
	client     client.ConsoleClient
	runCtx     context.Context
	connEpoch  uint64
	connCtx    context.Context
	connCancel context.CancelFunc
	win        *mygo.Window
	dispatch   func(func())
	syncOps    bool
	reqSeq     atomic.Uint64
	logoBitmap *ui.Bitmap

	// Silent SSE refresh throttling
	sseMu           sync.Mutex
	sseRefreshTimer *time.Timer
	sseRefreshing   bool

	// Shell & Navigation
	ActiveView       string
	DarkMode         bool
	SidebarCollapsed bool
	themeInit        bool
	themeExplicit    bool
	lastSystemDark   bool

	// Global Time Range: 0=today("今日"), 1=7d("近 7 天"), 2=all("累计")
	TimeRangeIdx int

	// Status & Feedback
	Busy         bool
	LastError    string
	LastToast    string
	pendingToast string
	Freshness    string
	SSEState     string

	// Connection Settings Modal
	ConnModalOpen bool
	ConnMode      int // 0: 本地服务, 1: 沙盒演示
	ConnAPIURL    string
	ConnScenario  string
	ConnModalErr  string

	// Core Executive Monitor Data
	MonitorOverview *client.MonitorOverview
	MonitorFeed     *client.MonitorFeedPage
	MonitorTargets  *client.MonitorTargetsView

	// Supporting Control-Plane Data (for Settings, Diagnostics, and Actions)
	Boot            *client.Bootstrap
	Overview        *client.Envelope[client.Overview]
	Arch            *client.ArchitectureSnapshot
	Connectors      []client.ConnectorView
	Catalog         *client.Envelope[client.CatalogView]
	Groups          []client.GroupView
	GlobalRules     *client.Envelope[client.GlobalRulesView]
	RelayRules      *client.Envelope[client.RelayRulesView]
	Backends        []client.Backend
	ExecutionSnap   *client.ExecutionSnapshot
	Controls        *client.ControlSnapshot
	RuntimeSvcs     *client.RuntimeServices
	Services        []client.ServiceView
	ChangesPage     *client.Envelope[client.ChangePage]
	SelectedChange  *client.Envelope[client.ChangeRecord]

	// Overview View State
	OverviewTab int // 0: 最新回复, 1: 精选线索

	// Feed View State
	FeedTab            int // 0: AI 已回复, 1: 精选线索, 2: 试运行预览, 3: 全部互动, 4: 异常待核对
	FeedPlatformFilter string
	FeedTargetLabel    string
	FeedTargetID       string
	FeedQuery          string
	SelectedFeedItem   *client.MonitorItem
	FeedDrawerOpen     bool
	FeedDiagOpen       bool
	SelectedRun        *client.Envelope[client.RunDetail]

	// Historical Snapshot Modal (opened from collapsible diagnostics)
	SnapshotModalOpen     bool
	ActiveSnapshot        *client.ConfigSnapshot
	SnapshotMissingReason string

	// Targets View State
	TargetsTab       int // 0: 微信群, 1: B站视频, 2: V2EX 帖子, 3: 转告与代发
	AddBiliInput     string
	AddBiliTitle     string
	AddV2EXInput     string
	AddV2EXTitle     string
	AddWechatID      string
	AddWechatName    string
	TargetDrawerOpen bool
	EditingTargetID  string
	TargetDraft      TargetRuleDraft

	// Forwarding & Direct Send State
	NewFwdSource      string
	NewFwdTargetLabel string
	NewFwdTemplate    string
	NewFwdDryRun      bool
	DirectTargetLabel string
	DirectText        string
	DirectDryRun      bool
	LastDirectResult  *client.DirectDeliverResult

	// Settings View State
	AdvancedSettingsOpen bool
	ServicePlanModalOpen bool
	ActiveServicePlan    *client.ServicePlan
	LastServiceOp        *client.ServiceOperation
	ChangePlanModalOpen  bool
	ActivePlan           *client.ChangePlan
	PublishConflict      string
	LastOperation        *client.Operation

	// Single-step Live Send Confirmation Modal (ONLY for 试运行 → 正式对外发信)
	LiveConfirmOpen       bool
	LiveConfirmChecked    bool
	LiveConfirmScope      string // "target" | "connector" | "global"
	LiveConfirmTargetID   string // containerID or platform
	LiveConfirmTargetName string
	LiveConfirmPlan       *client.ConnectorDryRunPlan

	stopRunSSE   func()
	stopArchSSE  func()
	stopConnPoll func()
}

var (
	logoDecodeOnce sync.Once
	logoBitmapInst *ui.Bitmap
)

func cachedLogoBitmap() *ui.Bitmap {
	logoDecodeOnce.Do(func() {
		bmp, err := ui.DecodeBitmapScaled(assets.LogoPNG, 128)
		if err == nil {
			logoBitmapInst = bmp
		}
	})
	return logoBitmapInst
}

// NewStore constructs a console Store backed by c. In headless tests syncOps
// runs client calls inline on the UI thread for deterministic frames;
// SetWindow switches to non-blocking background calls with Window.Update.
func NewStore(c client.ConsoleClient, dark bool) *Store {
	apiURL := "http://127.0.0.1:8090"
	connMode := 0
	connScenario := "标准演示"
	if c != nil {
		if c.IsMock() {
			connMode = 1
			connScenario = scenarioCN(strings.TrimPrefix(c.Label(), "mock:"))
		} else if c.Label() != "" {
			apiURL = c.Label()
		}
	}
	return &Store{
		client:             c,
		dispatch:           func(fn func()) { fn() },
		syncOps:            true,
		logoBitmap:         cachedLogoBitmap(),
		ConnMode:           connMode,
		ConnAPIURL:         apiURL,
		ConnScenario:       connScenario,
		ActiveView:         ViewOverview,
		DarkMode:           dark,
		themeExplicit:      dark,
		TimeRangeIdx:       0,
		Freshness:          "unknown",
		SSEState:           "disconnected",
		FeedTab:            0, // default: AI 已回复
		FeedPlatformFilter: "全部渠道",
		FeedTargetLabel:    "全部目标",
		NewFwdDryRun:       true,
		DirectDryRun:       true,
	}
}

// SetWindow binds a native MyGo window so background callbacks marshal onto the UI thread.
func (s *Store) SetWindow(win *mygo.Window) {
	s.win = win
	s.syncOps = false
	s.dispatch = func(fn func()) {
		if s.win != nil && !s.win.IsDestroyed() {
			s.win.Update(func() {
				fn()
				s.win.Invalidate()
			})
		}
	}
}

// SetDispatcher overrides async UI marshaling for testing.
func (s *Store) SetDispatcher(fn func(func())) {
	if fn != nil {
		s.dispatch = fn
	}
}

// SetSyncOps controls whether actions execute inline or in background goroutines.
func (s *Store) SetSyncOps(sync bool) {
	s.syncOps = sync
}

func (s *Store) Client() client.ConsoleClient { return s.client }
func (s *Store) LogoBitmap() *ui.Bitmap       { return s.logoBitmap }
func (s *Store) Palette() theme.Palette       { return theme.Get(s.DarkMode) }
func (s *Store) ToggleSidebar()               { s.SidebarCollapsed = !s.SidebarCollapsed }

func (s *Store) TimeRangeKey() string {
	switch s.TimeRangeIdx {
	case 1:
		return "7d"
	case 2:
		return "all"
	default:
		return "today"
	}
}

func (s *Store) TimeRangeLabel() string {
	switch s.TimeRangeIdx {
	case 1:
		return "近 7 天"
	case 2:
		return "累计"
	default:
		return "今日"
	}
}

func (s *Store) FeedCategoryKey() string {
	switch s.FeedTab {
	case 0:
		return "replied"
	case 1:
		return "highlight"
	case 2:
		return "dry_run"
	case 3:
		return "all"
	case 4:
		return "failed"
	default:
		return "replied"
	}
}

func (s *Store) nextRequestID(prefix string) string {
	n := s.reqSeq.Add(1)
	return fmt.Sprintf("req-%s-%06d", prefix, n)
}

func (s *Store) Capability(name string) client.Availability {
	if s.Boot != nil {
		if a, ok := s.Boot.Capabilities[name]; ok {
			return a
		}
	}
	return client.Availability{Supported: false, Reason: "当前服务暂不支持该能力"}
}

func (s *Store) cancelConn() {
	s.connEpoch++
	s.sseMu.Lock()
	if s.sseRefreshTimer != nil {
		s.sseRefreshTimer.Stop()
		s.sseRefreshTimer = nil
	}
	s.sseRefreshing = false
	s.sseMu.Unlock()
	if s.connCancel != nil {
		s.connCancel()
		s.connCancel = nil
	}
	s.connCtx = nil
}

func (s *Store) ensureConn() (context.Context, client.ConsoleClient, uint64) {
	if s.connCtx == nil {
		base := s.runCtx
		if base == nil {
			base = context.Background()
		}
		s.connCtx, s.connCancel = context.WithCancel(base)
	}
	return s.connCtx, s.client, s.connEpoch
}

func (s *Store) dispatchEpoch(epoch uint64, fn func()) {
	s.dispatch(func() {
		if epoch != s.connEpoch {
			return
		}
		fn()
	})
}

func (s *Store) stopStreamHandles() {
	if s.stopRunSSE != nil {
		s.stopRunSSE()
		s.stopRunSSE = nil
	}
	if s.stopArchSSE != nil {
		s.stopArchSSE()
		s.stopArchSSE = nil
	}
	if s.stopConnPoll != nil {
		s.stopConnPoll()
		s.stopConnPoll = nil
	}
}

// StopStreams cancels active SSE subscriptions and background polling cleanly.
func (s *Store) StopStreams() {
	s.stopStreamHandles()
	s.cancelConn()
}

// Start performs an initial non-blocking load and arms resumable SSE streams.
func (s *Store) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.runCtx = ctx
	s.cancelConn()
	connCtx, cli, epoch := s.ensureConn()
	rk := s.TimeRangeKey()
	ff := s.currentFeedFilter()
	s.Busy = true
	s.runOp(func() {
		b := s.fetchBundle(connCtx, cli, rk, ff)
		s.dispatchEpoch(epoch, func() {
			s.applyBundle(b)
			s.StartStreams(connCtx)
		})
	})
}

// StartStreams subscribes to live events and triggers throttled silent refreshes.
func (s *Store) StartStreams(ctx context.Context) {
	s.stopStreamHandles()
	connCtx, cli, epoch := s.ensureConn()
	if ctx != nil && s.connCtx == nil {
		connCtx = ctx
	}
	runCursor := ""
	if s.Boot != nil && s.Boot.Cursor != nil {
		runCursor = *s.Boot.Cursor
	}
	archCursor := runCursor
	if s.Arch != nil {
		for _, es := range s.Arch.EventStreams {
			if es.Domain == "processing" && es.Cursor != nil {
				archCursor = *es.Cursor
			}
		}
	}
	if runCursor != "" && s.Capability("events.resume").Supported {
		s.stopRunSSE = cli.SubscribeRuns(connCtx, runCursor, client.RunCallbacks{
			OnEvent: func(ev client.RunEvent) {
				s.dispatchEpoch(epoch, func() {
					s.SSEState = "fresh"
					s.scheduleSilentRefresh(epoch, false)
				})
			},
			OnResetRequired: func(p client.Problem) {
				s.dispatchEpoch(epoch, func() {
					s.SSEState = "stale"
					s.scheduleSilentRefresh(epoch, true)
				})
			},
			OnUnavailable: func(p client.Problem) {
				s.dispatchEpoch(epoch, func() {
					s.SSEState = "stale"
				})
			},
			OnConnection: func(state string) {
				s.dispatchEpoch(epoch, func() {
					s.SSEState = state
				})
			},
		})
	}
	if archCursor != "" {
		s.stopArchSSE = cli.SubscribeArchitecture(connCtx, archCursor, "", client.ArchitectureCallbacks{
			OnEvent: func(ev client.ArchitectureEvent, cursor string) {
				s.dispatchEpoch(epoch, func() {
					s.SSEState = "fresh"
					s.scheduleSilentRefresh(epoch, false)
				})
			},
			OnResetRequired: func(p client.Problem) {
				s.dispatchEpoch(epoch, func() {
					s.scheduleSilentRefresh(epoch, true)
				})
			},
		})
	}
	if !s.syncOps && cli != nil && !cli.IsMock() {
		pollCtx, pollCancel := context.WithCancel(connCtx)
		s.stopConnPoll = pollCancel
		go func() {
			ticker := time.NewTicker(12 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-pollCtx.Done():
					return
				case <-ticker.C:
					s.dispatchEpoch(epoch, func() {
						if !s.Busy {
							s.scheduleSilentRefresh(epoch, false)
						}
					})
				}
			}
		}()
	}
}

// scheduleSilentRefresh triggers a throttled background reload when SSE events
// arrive so fresh replies appear smoothly without banners or disrupting drawers.
func (s *Store) scheduleSilentRefresh(epoch uint64, rearmStreams bool) {
	if s.syncOps {
		if !s.Busy {
			s.runSilentRefresh(epoch, rearmStreams)
		}
		return
	}
	s.sseMu.Lock()
	if s.sseRefreshing || s.sseRefreshTimer != nil {
		s.sseMu.Unlock()
		return
	}
	s.sseRefreshTimer = time.AfterFunc(450*time.Millisecond, func() {
		s.sseMu.Lock()
		s.sseRefreshTimer = nil
		s.sseMu.Unlock()
		s.dispatchEpoch(epoch, func() {
			if !s.Busy {
				s.runSilentRefresh(epoch, rearmStreams)
			}
		})
	})
	s.sseMu.Unlock()
}

func (s *Store) runSilentRefresh(epoch uint64, rearmStreams bool) {
	s.sseMu.Lock()
	if s.sseRefreshing {
		s.sseMu.Unlock()
		return
	}
	s.sseRefreshing = true
	s.sseMu.Unlock()

	connCtx, cli, curEpoch := s.ensureConn()
	if curEpoch != epoch {
		s.sseMu.Lock()
		s.sseRefreshing = false
		s.sseMu.Unlock()
		return
	}
	rk := s.TimeRangeKey()
	ff := s.currentFeedFilter()
	s.runOp(func() {
		b := s.fetchBundle(connCtx, cli, rk, ff)
		s.dispatchEpoch(epoch, func() {
			s.sseMu.Lock()
			s.sseRefreshing = false
			s.sseMu.Unlock()
			s.applyBundle(b)
			if rearmStreams {
				s.StartStreams(connCtx)
			}
		})
	})
}

type dataBundle struct {
	err           string
	monOverview   *client.MonitorOverview
	monFeed       *client.MonitorFeedPage
	monTargets    *client.MonitorTargetsView
	boot          *client.Bootstrap
	overview      *client.Envelope[client.Overview]
	arch          *client.ArchitectureSnapshot
	connectors    []client.ConnectorView
	catalog       *client.Envelope[client.CatalogView]
	groups        []client.GroupView
	globalRules   *client.Envelope[client.GlobalRulesView]
	relayRules    *client.Envelope[client.RelayRulesView]
	backends      []client.Backend
	execSnap      *client.ExecutionSnapshot
	controls      *client.ControlSnapshot
	services      []client.ServiceView
	runtimeSvcs   *client.RuntimeServices
	changesPage   *client.Envelope[client.ChangePage]
}

func (s *Store) fetchBundle(ctx context.Context, cli client.ConsoleClient, rangeKey string, ff client.MonitorFeedFilter) dataBundle {
	var b dataBundle
	if cli == nil {
		b.err = "尚未配置数据源连接"
		return b
	}

	if mo, err := cli.GetMonitorOverview(ctx, rangeKey); err == nil {
		b.monOverview = &mo
	} else {
		b.err = err.Error()
	}
	if mf, err := cli.GetMonitorFeed(ctx, ff); err == nil {
		b.monFeed = &mf
	}
	if mt, err := cli.GetMonitorTargets(ctx); err == nil {
		b.monTargets = &mt
	}

	if boot, err := cli.Bootstrap(ctx); err == nil {
		b.boot = &boot
		ov := boot.Overview
		b.overview = &ov
	} else if b.err == "" {
		b.err = err.Error()
	}
	if arch, err := cli.GetArchitecture(ctx); err == nil {
		b.arch = &arch
	}
	if conns, err := cli.ListConnectors(ctx); err == nil {
		b.connectors = conns.Data
	}
	if cat, err := cli.GetCatalog(ctx); err == nil {
		b.catalog = &cat
	}
	if gp, err := cli.ListGroups(ctx); err == nil {
		b.groups = gp.Data.Items
	}
	if gr, err := cli.GetGlobalRules(ctx); err == nil {
		b.globalRules = &gr
	}
	if rr, err := cli.GetRelayRules(ctx); err == nil {
		b.relayRules = &rr
	}
	if bk, err := cli.ListBackends(ctx); err == nil {
		b.backends = bk
	}
	if es, err := cli.GetExecutionSnapshot(ctx); err == nil {
		b.execSnap = &es
	}
	if ctl, err := cli.GetControls(ctx); err == nil {
		b.controls = &ctl
	}
	if svcs, err := cli.ListServices(ctx); err == nil {
		b.services = svcs.Data
	}
	if rt, err := cli.GetRuntimeServices(ctx); err == nil {
		b.runtimeSvcs = &rt
	}
	if cp, err := cli.ListChanges(ctx, client.ChangeFilter{Limit: 30}); err == nil {
		b.changesPage = &cp
	}
	return b
}

func (s *Store) applyBundle(b dataBundle) {
	s.Busy = false
	if b.monOverview != nil {
		s.MonitorOverview = b.monOverview
	}
	if b.monFeed != nil {
		s.MonitorFeed = b.monFeed
	}
	if b.monTargets != nil {
		s.MonitorTargets = b.monTargets
	}
	if b.boot != nil {
		s.Boot = b.boot
	}
	if b.overview != nil {
		s.Overview = b.overview
		s.Freshness = b.overview.Freshness
	} else if b.monOverview != nil {
		s.Freshness = "fresh"
	} else if b.err != "" {
		s.Freshness = "disconnected"
	}
	if b.arch != nil {
		s.Arch = b.arch
	}
	if b.connectors != nil {
		s.Connectors = b.connectors
	}
	if b.catalog != nil {
		s.Catalog = b.catalog
	}
	if b.groups != nil {
		s.Groups = b.groups
	}
	if b.globalRules != nil {
		s.GlobalRules = b.globalRules
	}
	if b.relayRules != nil {
		s.RelayRules = b.relayRules
	}
	if b.backends != nil {
		s.Backends = b.backends
	}
	if b.execSnap != nil {
		s.ExecutionSnap = b.execSnap
	}
	if b.controls != nil {
		s.Controls = b.controls
	}
	if b.services != nil {
		s.Services = b.services
	}
	if b.runtimeSvcs != nil {
		s.RuntimeSvcs = b.runtimeSvcs
	}
	if b.changesPage != nil {
		s.ChangesPage = b.changesPage
	}
	if b.err != "" && b.monOverview == nil {
		s.LastError = b.err
	} else {
		s.LastError = ""
	}
	if s.Freshness == "fresh" && (s.SSEState == "disconnected" || s.SSEState == "") {
		if s.client != nil && s.client.IsMock() {
			s.SSEState = "fresh"
		}
	}
}

// LoadAll performs a full synchronous refresh of console state on the caller's thread.
func (s *Store) LoadAll(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	b := s.fetchBundle(ctx, s.client, s.TimeRangeKey(), s.currentFeedFilter())
	s.applyBundle(b)
}

// TriggerRefresh manually refreshes all console data.
func (s *Store) TriggerRefresh(c *ui.Context) {
	connCtx, cli, epoch := s.ensureConn()
	rk := s.TimeRangeKey()
	ff := s.currentFeedFilter()
	s.Busy = true
	s.runOp(func() {
		b := s.fetchBundle(connCtx, cli, rk, ff)
		s.dispatchEpoch(epoch, func() {
			s.applyBundle(b)
			if c != nil && b.err == "" {
				s.showToast(c, "数据已更新")
			}
		})
	})
}

// SetTimeRange updates the global time range (今日 / 近 7 天 / 累计) and reloads Overview & Feed.
func (s *Store) SetTimeRange(c *ui.Context, idx int) {
	if idx < 0 || idx > 2 {
		return
	}
	s.TimeRangeIdx = idx
	connCtx, cli, epoch := s.ensureConn()
	rk := s.TimeRangeKey()
	ff := s.currentFeedFilter()
	s.Busy = true
	s.runOp(func() {
		mo, moErr := cli.GetMonitorOverview(connCtx, rk)
		mf, mfErr := cli.GetMonitorFeed(connCtx, ff)
		s.dispatchEpoch(epoch, func() {
			s.Busy = false
			if moErr == nil {
				s.MonitorOverview = &mo
			}
			if mfErr == nil {
				s.MonitorFeed = &mf
			}
		})
	})
}

func (s *Store) currentFeedFilter() client.MonitorFeedFilter {
	plat := ""
	switch s.FeedPlatformFilter {
	case "微信群":
		plat = "wechat"
	case "B站":
		plat = "bilibili"
	case "V2EX":
		plat = "v2ex"
	}
	return client.MonitorFeedFilter{
		Range:       s.TimeRangeKey(),
		Platform:    plat,
		ContainerID: s.FeedTargetID,
		Category:    s.FeedCategoryKey(),
		Query:       strings.TrimSpace(s.FeedQuery),
		Limit:       80,
	}
}

// ReloadFeed fetches the monitor feed using the current filter settings.
func (s *Store) ReloadFeed(c *ui.Context) {
	connCtx, cli, epoch := s.ensureConn()
	ff := s.currentFeedFilter()
	s.Busy = true
	s.runOp(func() {
		mf, err := cli.GetMonitorFeed(connCtx, ff)
		s.dispatchEpoch(epoch, func() {
			s.Busy = false
			if err != nil {
				s.LastError = err.Error()
				return
			}
			s.MonitorFeed = &mf
		})
	})
}

// OpenFeedItemDrawer opens the right slide-over conversation drawer for an item
// and loads its underlying RunDetail on demand for collapsible diagnostics.
func (s *Store) OpenFeedItemDrawer(c *ui.Context, item client.MonitorItem) {
	cp := item
	s.SelectedFeedItem = &cp
	s.FeedDrawerOpen = true
	s.FeedDiagOpen = false
	s.SelectedRun = nil
	if strings.TrimSpace(item.RunID) == "" {
		return
	}
	runID := item.RunID
	connCtx, cli, epoch := s.ensureConn()
	s.runOp(func() {
		detail, err := cli.GetRun(connCtx, runID)
		s.dispatchEpoch(epoch, func() {
			if err == nil && s.SelectedFeedItem != nil && s.SelectedFeedItem.RunID == runID {
				s.SelectedRun = &detail
			}
		})
	})
}

// JumpToAlert handles clicking an alert item from Overview: jumps directly to
// the relevant interaction drawer (for run alerts) or target settings drawer.
func (s *Store) JumpToAlert(c *ui.Context, alert client.MonitorAlert) {
	kind := strings.ToLower(strings.TrimSpace(alert.TargetKind))
	tid := strings.TrimSpace(alert.TargetID)

	if kind == "run" || strings.HasPrefix(tid, "run-") {
		// Search Overview & Feed items first for a matching MonitorItem.
		if item, ok := s.findMonitorItemByRunID(tid); ok {
			s.ActiveView = ViewFeed
			s.OpenFeedItemDrawer(c, item)
			return
		}
		// Load all feed items to find it, or load GetRun directly and synthesize item.
		s.ActiveView = ViewFeed
		s.FeedTab = 4 // 异常待核对
		connCtx, cli, epoch := s.ensureConn()
		s.runOp(func() {
			mf, _ := cli.GetMonitorFeed(connCtx, client.MonitorFeedFilter{Range: "all", Category: "all", Limit: 100})
			var found *client.MonitorItem
			for i := range mf.Items {
				if mf.Items[i].RunID == tid || mf.Items[i].ID == tid {
					it := mf.Items[i]
					found = &it
					break
				}
			}
			detail, runErr := cli.GetRun(connCtx, tid)
			s.dispatchEpoch(epoch, func() {
				if found != nil {
					s.SelectedFeedItem = found
					s.FeedDrawerOpen = true
					s.FeedDiagOpen = false
					if runErr == nil {
						s.SelectedRun = &detail
					}
					return
				}
				if runErr == nil {
					r := detail.Data.Run
					ref := runContainerRef(r)
					reply := ""
					if r.Excerpt != nil {
						reply = *r.Excerpt
					}
					item := client.MonitorItem{
						ID:                r.ID,
						RunID:             r.ID,
						OccurredAt:        r.UpdatedAt,
						Platform:          strings.ToLower(s.platformKeyForContainer(ref.ID)),
						SourceContainerID: r.Source.ID,
						TargetContainerID: r.Target.ID,
						ContainerName:     s.ContainerDisplayName(ref.ID, ref.Label),
						Trigger:           r.Trigger,
						Category:          "failed",
						Outcome:           r.Outcome,
						Delivery:          r.Delivery,
						Reason:            components.RunHeadlineCN(r),
						ReplyText:         reply,
					}
					s.SelectedFeedItem = &item
					s.SelectedRun = &detail
					s.FeedDrawerOpen = true
					s.FeedDiagOpen = false
				}
			})
		})
		return
	}

	if kind == "group" || kind == "container" || kind == "target" {
		if target, ok := s.findMonitorTarget(tid); ok {
			s.ActiveView = ViewTargets
			s.selectTargetsTabForPlatform(target.Platform)
			s.OpenTargetDrawer(target)
			return
		}
		s.ActiveView = ViewTargets
		return
	}

	// Default: jump to Settings if it's a service/system alert, else Feed.
	if kind == "service" || kind == "maintenance" || alert.Code == "maintenance_blocked" {
		s.ActiveView = ViewSettings
		return
	}
	s.ActiveView = ViewFeed
	s.FeedTab = 4
	s.ReloadFeed(c)
}

func (s *Store) findMonitorItemByRunID(runID string) (client.MonitorItem, bool) {
	if s.MonitorFeed != nil {
		for _, it := range s.MonitorFeed.Items {
			if it.RunID == runID || it.ID == runID {
				return it, true
			}
		}
	}
	if s.MonitorOverview != nil {
		for _, it := range s.MonitorOverview.RecentItems {
			if it.RunID == runID || it.ID == runID {
				return it, true
			}
		}
		for _, it := range s.MonitorOverview.Highlights {
			if it.RunID == runID || it.ID == runID {
				return it, true
			}
		}
	}
	return client.MonitorItem{}, false
}

func (s *Store) findMonitorTarget(cid string) (client.MonitorTarget, bool) {
	if s.MonitorTargets == nil {
		return client.MonitorTarget{}, false
	}
	for _, t := range s.MonitorTargets.Targets {
		if t.ContainerID == cid {
			return t, true
		}
	}
	return client.MonitorTarget{}, false
}

func (s *Store) selectTargetsTabForPlatform(platform string) {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "bilibili":
		s.TargetsTab = 1
	case "v2ex":
		s.TargetsTab = 2
	default:
		s.TargetsTab = 0
	}
}

// JumpToTargetsForPlatform switches to 监控管理 on the specified channel tab.
func (s *Store) JumpToTargetsForPlatform(platform string) {
	s.ActiveView = ViewTargets
	s.selectTargetsTabForPlatform(platform)
}

// OpenTargetDrawer opens the slide-over target rule settings drawer.
func (s *Store) OpenTargetDrawer(t client.MonitorTarget) {
	s.EditingTargetID = t.ContainerID
	s.TargetDrawerOpen = true
	scen := strings.TrimSpace(t.Rule.Scenario)
	if scen == "" {
		scen = unsetScenarioLabel
	}
	s.TargetDraft = TargetRuleDraft{
		ContainerID:          t.ContainerID,
		Dirty:                false,
		TargetLabel:          nonEmptyOr(t.Rule.TargetLabel, t.Name),
		MentionOnly:          t.Rule.MentionOnly,
		Tone:                 t.Rule.Tone,
		ResponseGoal:         t.Rule.ResponseGoal,
		Scenario:             scen,
		PromoKeywordsText:    strings.Join(t.Rule.PromoKeywords, "，"),
		KeywordBlocklistText: strings.Join(t.Rule.KeywordBlocklist, "，"),
		MaxReplyRunes:        intToDraftStr(t.Rule.MaxReplyRunes),
		ReplyWindowSec:       intToDraftStr(t.Rule.ReplyWindowSec),
		MaxRepliesInWindow:   intToDraftStr(t.Rule.MaxRepliesInWindow),
		PromoDailyCap:        intToDraftStr(t.Rule.PromoDailyCap),
	}
}

func intToDraftStr(v int) string {
	if v <= 0 {
		return ""
	}
	return strconv.Itoa(v)
}

func splitKeywordList(raw string) []string {
	replacer := strings.NewReplacer("，", ",", "、", ",", "\n", ",", ";", ",", "；", ",")
	parts := strings.Split(replacer.Replace(raw), ",")
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			out = append(out, trimmed)
		}
	}
	return out
}

// ToggleTargetScrape immediately turns scraping on/off for a target (1-click, no modal).
func (s *Store) ToggleTargetScrape(c *ui.Context, t client.MonitorTarget, enabled bool) {
	s.runMonitorTargetMutation(c, client.MonitorTargetToggleInput{
		RequestID:   s.nextRequestID("scrape"),
		ContainerID: t.ContainerID,
		Platform:    t.Platform,
		Action:      "set_scrape",
		Enabled:     &enabled,
	})
}

// ToggleTargetReply immediately turns auto-reply on/off for a target (1-click, no modal).
func (s *Store) ToggleTargetReply(c *ui.Context, t client.MonitorTarget, enabled bool) {
	s.runMonitorTargetMutation(c, client.MonitorTargetToggleInput{
		RequestID:   s.nextRequestID("reply"),
		ContainerID: t.ContainerID,
		Platform:    t.Platform,
		Action:      "set_reply",
		Enabled:     &enabled,
	})
}

// ToggleTargetPause immediately pauses/resumes a target (1-click, no modal).
func (s *Store) ToggleTargetPause(c *ui.Context, t client.MonitorTarget, paused bool) {
	s.runMonitorTargetMutation(c, client.MonitorTargetToggleInput{
		RequestID:   s.nextRequestID("pause"),
		ContainerID: t.ContainerID,
		Platform:    t.Platform,
		Action:      "set_pause",
		Enabled:     &paused,
	})
}

// RequestTargetDryRunSwitch switches a target between 试运行 and 正式对外发信.
// Switching TO 试运行 (dryRun=true) is instant 1-click; switching TO 正式对外发信
// (dryRun=false) opens the single-step confirmation modal.
func (s *Store) RequestTargetDryRunSwitch(c *ui.Context, t client.MonitorTarget, targetDryRun bool) {
	if targetDryRun {
		s.runMonitorTargetMutation(c, client.MonitorTargetToggleInput{
			RequestID:   s.nextRequestID("dryrun"),
			ContainerID: t.ContainerID,
			Platform:    t.Platform,
			Action:      "set_dry_run",
			DryRun:      &targetDryRun,
		})
		return
	}
	s.LiveConfirmScope = "target"
	s.LiveConfirmTargetID = t.ContainerID
	s.LiveConfirmTargetName = t.Name
	s.LiveConfirmPlan = nil
	s.LiveConfirmChecked = false
	s.LiveConfirmOpen = true
}

// RequestConnectorModeSwitch switches a channel connector between 试运行 and 正式对外发信.
// Switching TO 试运行 is instant 1-click; switching TO 正式对外发信 opens the confirmation modal.
func (s *Store) RequestConnectorModeSwitch(c *ui.Context, conn client.ConnectorView, targetDryRun bool) {
	if conn.DryRun == nil {
		return
	}
	reqID := s.nextRequestID("conn-plan")
	input := client.ConnectorDryRunPlanInput{
		RequestID:      reqID,
		ExpectedDryRun: *conn.DryRun,
		TargetDryRun:   targetDryRun,
	}
	platform := conn.Platform
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		plan, err := cli.PlanConnectorDryRun(connCtx, platform, input)
		if err != nil {
			s.dispatchEpoch(epoch, func() {
				s.Busy = false
				s.showToast(c, "切换模式失败："+err.Error())
			})
			return
		}
		if targetDryRun {
			// Instant 1-click switch to 试运行
			_, applyErr := cli.ApplyConnectorDryRun(connCtx, platform, client.ConnectorDryRunApplyInput{
				RequestID: s.nextRequestID("conn-apply"),
				PlanID:    plan.ID,
				Token:     plan.Token,
				Confirm:   true,
			})
			rk := s.TimeRangeKey()
			ff := s.currentFeedFilter()
			b := s.fetchBundle(connCtx, cli, rk, ff)
			s.dispatchEpoch(epoch, func() {
				s.applyBundle(b)
				if applyErr != nil {
					s.showToast(c, "切换试运行失败："+applyErr.Error())
					return
				}
				s.showToast(c, components.HumanPlatformLabel(platform)+"已切换为试运行模式")
			})
			return
		}
		s.dispatchEpoch(epoch, func() {
			s.Busy = false
			s.LiveConfirmScope = "connector"
			s.LiveConfirmTargetID = platform
			s.LiveConfirmTargetName = components.HumanPlatformLabel(platform)
			s.LiveConfirmPlan = &plan
			s.LiveConfirmChecked = false
			s.LiveConfirmOpen = true
		})
	})
}

// RequestGlobalModeSwitch switches global dry_run mode.
func (s *Store) RequestGlobalModeSwitch(c *ui.Context, targetDryRun bool) {
	if targetDryRun {
		s.applyGlobalDryRun(c, true)
		return
	}
	s.LiveConfirmScope = "global"
	s.LiveConfirmTargetID = "global"
	s.LiveConfirmTargetName = "全局默认模式"
	s.LiveConfirmPlan = nil
	s.LiveConfirmChecked = false
	s.LiveConfirmOpen = true
}

// ConfirmEnableLiveSend executes the confirmed 试运行 → 正式对外发信 transition.
func (s *Store) ConfirmEnableLiveSend(c *ui.Context) {
	if !s.LiveConfirmChecked {
		return
	}
	scope := s.LiveConfirmScope
	tid := s.LiveConfirmTargetID
	plan := s.LiveConfirmPlan
	s.LiveConfirmOpen = false
	s.LiveConfirmChecked = false
	s.LiveConfirmPlan = nil

	switch scope {
	case "target":
		dryRun := false
		s.runMonitorTargetMutation(c, client.MonitorTargetToggleInput{
			RequestID:   s.nextRequestID("live"),
			ContainerID: tid,
			Action:      "set_dry_run",
			DryRun:      &dryRun,
		})
	case "connector":
		if plan == nil {
			return
		}
		connCtx, cli, epoch := s.ensureConn()
		s.Busy = true
		s.runOp(func() {
			_, err := cli.ApplyConnectorDryRun(connCtx, plan.Platform, client.ConnectorDryRunApplyInput{
				RequestID: s.nextRequestID("conn-live"),
				PlanID:    plan.ID,
				Token:     plan.Token,
				Confirm:   true,
			})
			b := s.fetchBundle(connCtx, cli, s.TimeRangeKey(), s.currentFeedFilter())
			s.dispatchEpoch(epoch, func() {
				s.applyBundle(b)
				if err != nil {
					s.showToast(c, "开启正式发信失败："+err.Error())
					return
				}
				s.showToast(c, components.HumanPlatformLabel(plan.Platform)+"已开启正式对外发信")
			})
		})
	case "global":
		s.applyGlobalDryRun(c, false)
	}
}

func (s *Store) applyGlobalDryRun(c *ui.Context, dryRun bool) {
	if s.GlobalRules == nil {
		return
	}
	base := s.GlobalRules.Data.Versions
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		plan, err := cli.PlanChange(connCtx, client.PlanInput{
			RequestID:     s.nextRequestID("global-dry-plan"),
			Base:          base,
			SchemaVersion: client.SchemaVersion,
			Edits: []client.Edit{
				{
					Kind:  "field",
					Scope: client.Scope{Kind: "global"},
					Field: "dry_run",
					Value: mustRaw(dryRun),
				},
			},
		})
		if err != nil {
			s.dispatchEpoch(epoch, func() {
				s.Busy = false
				s.showToast(c, "更新全局模式失败："+err.Error())
			})
			return
		}
		_, pubErr := cli.PublishChange(connCtx, client.PublishInput{
			RequestID: s.nextRequestID("global-dry-pub"),
			PlanID:    plan.ID,
			Token:     plan.Token,
		})
		b := s.fetchBundle(connCtx, cli, s.TimeRangeKey(), s.currentFeedFilter())
		s.dispatchEpoch(epoch, func() {
			s.applyBundle(b)
			if pubErr != nil {
				s.showToast(c, "更新全局模式失败："+pubErr.Error())
				return
			}
			if dryRun {
				s.showToast(c, "全局默认模式已切换为试运行")
			} else {
				s.showToast(c, "全局默认模式已开启正式对外发信")
			}
		})
	})
}

// AddMonitorTarget adds a Bilibili video, V2EX topic, or WeChat group target.
func (s *Store) AddMonitorTarget(c *ui.Context, platform, rawInput, title string) {
	trimmed := strings.TrimSpace(rawInput)
	if trimmed == "" {
		s.showToast(c, "请先输入链接或编号")
		return
	}
	input := client.MonitorTargetToggleInput{
		RequestID: s.nextRequestID("add-target"),
		Platform:  platform,
		Action:    "add_target",
		Label:     strings.TrimSpace(title),
	}
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		input.URL = trimmed
	} else {
		switch platform {
		case "bilibili":
			bv := strings.TrimPrefix(trimmed, "bilibili:")
			input.ContainerID = "bilibili:" + bv
			input.URL = "https://www.bilibili.com/video/" + bv
		case "v2ex":
			tid := strings.TrimPrefix(strings.TrimPrefix(trimmed, "v2ex:"), "t-")
			input.ContainerID = "v2ex:t-" + tid
			input.URL = "https://www.v2ex.com/t/" + tid
		default:
			input.ContainerID = trimmed
		}
	}
	s.runMonitorTargetMutation(c, input)
}

// RemoveMonitorTarget removes a monitored target and closes its drawer if open.
func (s *Store) RemoveMonitorTarget(c *ui.Context, cid, platform string) {
	if s.EditingTargetID == cid {
		s.TargetDrawerOpen = false
		s.EditingTargetID = ""
	}
	s.runMonitorTargetMutation(c, client.MonitorTargetToggleInput{
		RequestID:   s.nextRequestID("rm-target"),
		ContainerID: cid,
		Platform:    platform,
		Action:      "remove_target",
	})
}

// SaveTargetRuleDraft saves the human-language target settings drawer with a single click.
func (s *Store) SaveTargetRuleDraft(c *ui.Context) {
	d := s.TargetDraft
	if strings.TrimSpace(d.ContainerID) == "" {
		return
	}
	patch := map[string]any{
		"target_label":      strings.TrimSpace(d.TargetLabel),
		"mention_only":      d.MentionOnly,
		"tone":              strings.TrimSpace(d.Tone),
		"response_goal":     strings.TrimSpace(d.ResponseGoal),
		"promo_keywords":    splitKeywordList(d.PromoKeywordsText),
		"keyword_blocklist": splitKeywordList(d.KeywordBlocklistText),
	}
	scen := strings.TrimSpace(d.Scenario)
	if scen == unsetScenarioLabel {
		scen = ""
	}
	patch["scenario"] = scen
	if v, err := strconv.Atoi(strings.TrimSpace(d.MaxReplyRunes)); err == nil && v >= 0 {
		patch["max_reply_runes"] = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(d.ReplyWindowSec)); err == nil && v >= 0 {
		patch["reply_window_sec"] = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(d.MaxRepliesInWindow)); err == nil && v >= 0 {
		patch["max_replies_in_window"] = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(d.PromoDailyCap)); err == nil && v >= 0 {
		patch["promo_daily_cap"] = v
	}

	s.runMonitorTargetMutation(c, client.MonitorTargetToggleInput{
		RequestID:   s.nextRequestID("rule"),
		ContainerID: d.ContainerID,
		Action:      "update_rule",
		RulePatch:   patch,
	})
	s.TargetDraft.Dirty = false
}

func (s *Store) runMonitorTargetMutation(c *ui.Context, input client.MonitorTargetToggleInput) {
	connCtx, cli, epoch := s.ensureConn()
	rk := s.TimeRangeKey()
	ff := s.currentFeedFilter()
	s.Busy = true
	s.runOp(func() {
		res, err := cli.ToggleMonitorTarget(connCtx, input)
		var mt *client.MonitorTargetsView
		var mo *client.MonitorOverview
		var mf *client.MonitorFeedPage
		if err == nil {
			if v, e2 := cli.GetMonitorTargets(connCtx); e2 == nil {
				mt = &v
			}
			if v, e3 := cli.GetMonitorOverview(connCtx, rk); e3 == nil {
				mo = &v
			}
			if v, e4 := cli.GetMonitorFeed(connCtx, ff); e4 == nil {
				mf = &v
			}
		}
		s.dispatchEpoch(epoch, func() {
			s.Busy = false
			if err != nil {
				s.showToast(c, "操作失败："+err.Error())
				return
			}
			if mt != nil {
				s.MonitorTargets = mt
			}
			if mo != nil {
				s.MonitorOverview = mo
			}
			if mf != nil {
				s.MonitorFeed = mf
			}
			msg := nonEmptyOr(res.Summary, "设置已保存")
			s.showToast(c, msg)
		})
	})
}

// ToggleSearchKeyword enables/disables a Bilibili keyword auto-discovery rule.
func (s *Store) ToggleSearchKeyword(c *ui.Context, keyword string, enabled bool) {
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		_, err := cli.ControlConnectorTarget(connCtx, "bilibili", client.TargetControlRequest{
			RequestID: s.nextRequestID("search-kw"),
			Action:    "set_search_enabled",
			Keyword:   keyword,
			Enabled:   &enabled,
		})
		var mt *client.MonitorTargetsView
		if err == nil {
			if v, e2 := cli.GetMonitorTargets(connCtx); e2 == nil {
				mt = &v
			}
		}
		s.dispatchEpoch(epoch, func() {
			s.Busy = false
			if err != nil {
				s.showToast(c, "更新关键词开关失败："+err.Error())
				return
			}
			if mt != nil {
				s.MonitorTargets = mt
			}
			if enabled {
				s.showToast(c, "已开启关键词自动发现："+keyword)
			} else {
				s.showToast(c, "已关闭关键词自动发现："+keyword)
			}
		})
	})
}

// AddForwardRule appends a cross-platform forwarding rule and publishes it immediately.
func (s *Store) AddForwardRule(c *ui.Context) {
	src := strings.TrimSpace(s.NewFwdSource)
	if src == "" {
		s.showToast(c, "请填写来源视频或帖子编号")
		return
	}
	targetID := s.resolveTargetIDFromLabel(s.NewFwdTargetLabel)
	if targetID == "" {
		s.showToast(c, "请选择接收转告的目标群")
		return
	}
	var current []client.ForwardRule
	if s.MonitorTargets != nil {
		current = append(current, s.MonitorTargets.ForwardRules...)
	}
	current = append(current, client.ForwardRule{
		ID:                fmt.Sprintf("fwd-%d", time.Now().Unix()%100000),
		Enabled:           true,
		SourceContainerID: src,
		TargetContainerID: targetID,
		DryRun:            s.NewFwdDryRun,
		Template:          strings.TrimSpace(s.NewFwdTemplate),
	})
	s.publishForwardRules(c, current, "已添加跨平台转告规则")
	s.NewFwdSource = ""
	s.NewFwdTemplate = ""
}

// DeleteForwardRule removes a forwarding rule by index and publishes immediately.
func (s *Store) DeleteForwardRule(c *ui.Context, idx int) {
	if s.MonitorTargets == nil || idx < 0 || idx >= len(s.MonitorTargets.ForwardRules) {
		return
	}
	next := make([]client.ForwardRule, 0, len(s.MonitorTargets.ForwardRules)-1)
	next = append(next, s.MonitorTargets.ForwardRules[:idx]...)
	next = append(next, s.MonitorTargets.ForwardRules[idx+1:]...)
	s.publishForwardRules(c, next, "已删除转告规则")
}

func (s *Store) publishForwardRules(c *ui.Context, rules []client.ForwardRule, okMsg string) {
	if s.GlobalRules == nil {
		s.showToast(c, "全局配置尚未就绪，请稍后重试")
		return
	}
	base := s.GlobalRules.Data.Versions
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		plan, err := cli.PlanChange(connCtx, client.PlanInput{
			RequestID:     s.nextRequestID("fwd-plan"),
			Base:          base,
			SchemaVersion: client.SchemaVersion,
			Edits: []client.Edit{
				{
					Kind:  "field",
					Scope: client.Scope{Kind: "global"},
					Field: "forward_rules",
					Value: mustRaw(rules),
				},
			},
		})
		if err != nil {
			s.dispatchEpoch(epoch, func() {
				s.Busy = false
				s.showToast(c, "保存转告规则失败："+err.Error())
			})
			return
		}
		_, pubErr := cli.PublishChange(connCtx, client.PublishInput{
			RequestID: s.nextRequestID("fwd-pub"),
			PlanID:    plan.ID,
			Token:     plan.Token,
		})
		b := s.fetchBundle(connCtx, cli, s.TimeRangeKey(), s.currentFeedFilter())
		s.dispatchEpoch(epoch, func() {
			s.applyBundle(b)
			if pubErr != nil {
				s.showToast(c, "保存转告规则失败："+pubErr.Error())
				return
			}
			s.showToast(c, okMsg)
		})
	})
}

// SendDirectMessage sends a manual one-off message to a target.
func (s *Store) SendDirectMessage(c *ui.Context) {
	targetID := s.resolveTargetIDFromLabel(s.DirectTargetLabel)
	text := strings.TrimSpace(s.DirectText)
	if targetID == "" {
		s.showToast(c, "请先选择发送目标")
		return
	}
	if text == "" {
		s.showToast(c, "请输入要发送的消息内容")
		return
	}
	dryRun := s.DirectDryRun
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		res, err := cli.DirectDeliver(connCtx, client.DirectDeliverInput{
			TargetContainerID: targetID,
			Text:              text,
			IdempotencyKey:    s.nextRequestID("direct"),
			Source:            "console",
			DryRun:            dryRun,
		})
		s.dispatchEpoch(epoch, func() {
			s.Busy = false
			if err != nil {
				s.showToast(c, "发送失败："+err.Error())
				return
			}
			s.LastDirectResult = &res
			s.DirectText = ""
			if res.DryRun {
				s.showToast(c, "试运行发送已完成（未向真实用户发出）")
			} else {
				s.showToast(c, "消息已提交发送")
			}
		})
	})
}

// ToggleGlobalPause pauses or resumes all AI work globally (emergency master switch).
func (s *Store) ToggleGlobalPause(c *ui.Context, pause bool) {
	expectedRev := ""
	if s.Controls != nil {
		expectedRev = s.Controls.Revision
	}
	kind := "resume"
	if pause {
		kind = "pause"
	}
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		_, err := cli.RunControlAction(connCtx, client.ControlRequest{
			RequestID:        s.nextRequestID("global-ctl"),
			ExpectedRevision: expectedRev,
			Action: client.ControlAction{
				Kind:  kind,
				Scope: client.ControlScope{Kind: "global"},
			},
		})
		b := s.fetchBundle(connCtx, cli, s.TimeRangeKey(), s.currentFeedFilter())
		s.dispatchEpoch(epoch, func() {
			s.applyBundle(b)
			if err != nil {
				s.showToast(c, "切换总闸状态失败："+err.Error())
				return
			}
			if pause {
				s.showToast(c, "已全部暂停工作")
			} else {
				s.showToast(c, "已恢复正常工作")
			}
		})
	})
}

// CancelRun blocks delivery or stops execution for an in-flight run.
// BUG FIX #1: Passes run.Revision (NOT s.Controls.Revision) as ExpectedRevision.
func (s *Store) CancelRun(c *ui.Context, run client.RunView, mode string) {
	expectedRev := strings.TrimSpace(run.Revision)
	reqID := s.nextRequestID("cancel-run")
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		_, err := cli.RunControlAction(connCtx, client.ControlRequest{
			RequestID:        reqID,
			ExpectedRevision: expectedRev,
			Action: client.ControlAction{
				Kind:       "cancel_run",
				Scope:      client.ControlScope{Kind: "group", GroupID: run.Source.ID},
				RunID:      run.ID,
				CancelMode: mode,
			},
		})
		detail, detErr := cli.GetRun(connCtx, run.ID)
		ctl, ctlErr := cli.GetControls(connCtx)
		s.dispatchEpoch(epoch, func() {
			s.Busy = false
			if err != nil {
				s.showToast(c, "操作未能执行："+err.Error())
				return
			}
			if detErr == nil {
				s.SelectedRun = &detail
			}
			if ctlErr == nil {
				s.Controls = &ctl
			}
			if mode == "block_delivery" {
				s.showToast(c, "已拦截本次发送")
			} else {
				s.showToast(c, "已请求停止本次处理")
			}
		})
	})
}

// OpenConfigSnapshot loads the read-only historical config snapshot for a run.
func (s *Store) OpenConfigSnapshot(c *ui.Context, snapID string) {
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		env, err := cli.GetConfigSnapshot(connCtx, snapID)
		s.dispatchEpoch(epoch, func() {
			s.Busy = false
			if err != nil {
				s.showToast(c, "加载配置快照失败："+err.Error())
				return
			}
			s.ActiveSnapshot = env.Data
			if env.MissingReason != nil {
				s.SnapshotMissingReason = *env.MissingReason
			} else if env.Data == nil {
				s.SnapshotMissingReason = "本次运行未留存历史配置快照"
			} else {
				s.SnapshotMissingReason = ""
			}
			s.SnapshotModalOpen = true
		})
	})
}

// PlanServiceAction plans a start/stop/restart lifecycle operation (Advanced Ops).
func (s *Store) PlanServiceAction(c *ui.Context, serviceID, kind string) {
	expectedRev := ""
	if s.RuntimeSvcs != nil {
		expectedRev = s.RuntimeSvcs.Revision
	}
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		plan, err := cli.PlanServiceAction(connCtx, client.ServicePlanInput{
			ExpectedRevision: expectedRev,
			Kind:             kind,
			ServiceID:        serviceID,
		})
		s.dispatchEpoch(epoch, func() {
			s.Busy = false
			if err != nil {
				s.showToast(c, "生成服务操作计划失败："+err.Error())
				return
			}
			s.ActiveServicePlan = &plan
			s.ServicePlanModalOpen = true
		})
	})
}

// ExecuteServicePlan runs the confirmed service lifecycle plan.
func (s *Store) ExecuteServicePlan(c *ui.Context) {
	if s.ActiveServicePlan == nil || !s.ActiveServicePlan.Eligible {
		return
	}
	plan := *s.ActiveServicePlan
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		op, err := cli.ExecuteServiceAction(connCtx, client.ServiceExecuteInput{
			PlanID:    plan.ID,
			Token:     plan.Token,
			RequestID: s.nextRequestID("svc-exec"),
		})
		b := s.fetchBundle(connCtx, cli, s.TimeRangeKey(), s.currentFeedFilter())
		s.dispatchEpoch(epoch, func() {
			s.applyBundle(b)
			if err != nil {
				s.showToast(c, "执行服务操作失败："+err.Error())
				return
			}
			s.LastServiceOp = &op
			s.ServicePlanModalOpen = false
			s.ActiveServicePlan = nil
			s.showToast(c, fmt.Sprintf("%s%s完成", components.ServiceDisplayName(op.ServiceID), components.ServiceActionLabel(op.Kind)))
		})
	})
}

// MaintainAction continues or cancels an active maintenance drain.
func (s *Store) MaintainAction(c *ui.Context, id string, cont bool) {
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		var op client.ServiceOperation
		var err error
		if cont {
			op, err = cli.ContinueMaintenance(connCtx, id)
		} else {
			op, err = cli.CancelMaintenance(connCtx, id)
		}
		b := s.fetchBundle(connCtx, cli, s.TimeRangeKey(), s.currentFeedFilter())
		s.dispatchEpoch(epoch, func() {
			s.applyBundle(b)
			if err != nil {
				s.showToast(c, "维护操作失败："+err.Error())
				return
			}
			s.LastServiceOp = &op
			if cont {
				s.showToast(c, "已继续维护任务")
			} else {
				s.showToast(c, "已取消维护排空")
			}
		})
	})
}

// PlanRollback plans a rollback to a historical configuration change (Advanced Ops).
func (s *Store) PlanRollback(c *ui.Context, change client.ChangeRecord) {
	var base client.Versions
	if s.GlobalRules != nil {
		base = s.GlobalRules.Data.Versions
	} else {
		base = change.Base
	}
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		plan, err := cli.PlanRollback(connCtx, client.RollbackInput{
			RequestID: s.nextRequestID("rb"),
			ChangeID:  change.ID,
			Base:      base,
		})
		s.dispatchEpoch(epoch, func() {
			s.Busy = false
			if err != nil {
				s.showToast(c, "生成恢复计划失败："+err.Error())
				return
			}
			s.ActivePlan = &plan
			s.PublishConflict = ""
			s.ChangePlanModalOpen = true
		})
	})
}

// PublishActivePlan publishes the active rollback/change plan.
func (s *Store) PublishActivePlan(c *ui.Context) {
	if s.ActivePlan == nil {
		return
	}
	plan := *s.ActivePlan
	connCtx, cli, epoch := s.ensureConn()
	s.Busy = true
	s.runOp(func() {
		op, err := cli.PublishChange(connCtx, client.PublishInput{
			RequestID: s.nextRequestID("pub"),
			PlanID:    plan.ID,
			Token:     plan.Token,
		})
		if err != nil {
			var apiErr *client.APIError
			if errors.As(err, &apiErr) && apiErr.Status == 409 {
				s.dispatchEpoch(epoch, func() {
					s.Busy = false
					s.PublishConflict = "服务端配置已更新，请先刷新后再重试。"
				})
				return
			}
			s.dispatchEpoch(epoch, func() {
				s.Busy = false
				s.showToast(c, "恢复配置失败："+err.Error())
			})
			return
		}
		b := s.fetchBundle(connCtx, cli, s.TimeRangeKey(), s.currentFeedFilter())
		s.dispatchEpoch(epoch, func() {
			s.applyBundle(b)
			s.LastOperation = &op
			s.ChangePlanModalOpen = false
			s.ActivePlan = nil
			s.PublishConflict = ""
			s.showToast(c, "历史配置版本已恢复")
		})
	})
}

// OpenConnectionModal opens the data-source connection modal.
func (s *Store) OpenConnectionModal() {
	s.ConnModalErr = ""
	if s.client != nil && s.client.IsMock() {
		s.ConnMode = 1
		s.ConnScenario = scenarioCN(strings.TrimPrefix(s.client.Label(), "mock:"))
	} else {
		s.ConnMode = 0
		if s.client != nil && s.client.Label() != "" {
			s.ConnAPIURL = s.client.Label()
		}
	}
	s.ConnModalOpen = true
}

// ApplyConnectionSettings switches between local service and offline sandbox.
func (s *Store) ApplyConnectionSettings(c *ui.Context) {
	var next client.ConsoleClient
	toastMsg := ""
	if s.ConnMode == 1 {
		scKey := scenarioKeyFromCN(s.ConnScenario)
		next = client.NewMockClient(scKey)
		toastMsg = "已切换至沙盒演示（" + scenarioCN(scKey) + "）"
	} else {
		urlStr := strings.TrimSpace(s.ConnAPIURL)
		if urlStr == "" {
			urlStr = "http://127.0.0.1:8090"
		}
		hc, err := client.NewHTTPClient(urlStr)
		if err != nil {
			s.ConnModalErr = err.Error()
			return
		}
		next = hc
		s.ConnAPIURL = hc.Label()
		toastMsg = "已连接至本地服务"
	}

	s.StopStreams()
	s.client = next
	s.ConnModalErr = ""
	s.ConnModalOpen = false
	s.LastError = ""
	s.FeedDrawerOpen = false
	s.TargetDrawerOpen = false
	s.SelectedFeedItem = nil
	s.SelectedRun = nil
	s.MonitorOverview = nil
	s.MonitorFeed = nil
	s.MonitorTargets = nil

	if s.syncOps {
		s.LoadAll(context.Background())
		s.showToast(c, toastMsg)
		return
	}
	ctx := s.runCtx
	if ctx == nil {
		ctx = context.Background()
	}
	s.Start(ctx)
	s.showToast(c, toastMsg)
}

func (s *Store) runOp(fn func()) {
	if s.syncOps {
		fn()
		return
	}
	go fn()
}

func (s *Store) showToast(c *ui.Context, msg string) {
	s.LastToast = msg
	if c != nil && c.Valid() {
		c.Toast(msg)
		return
	}
	s.pendingToast = msg
}

func mustRaw(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

// ContainerPlatform identifies the platform tag ("微信", "B站", "V2EX", "网页", etc.).
// BUG FIX #2: Recognizes v2ex: prefix -> "V2EX".
func (s *Store) ContainerPlatform(id string) string {
	trimmed := strings.TrimSpace(id)
	switch {
	case strings.HasPrefix(trimmed, "bilibili:"):
		return "B站"
	case strings.HasPrefix(trimmed, "v2ex:"):
		return "V2EX"
	case strings.HasPrefix(trimmed, "web:"):
		return "网页"
	case strings.HasSuffix(trimmed, "@chatroom"):
		return "微信"
	}
	if s.MonitorTargets != nil {
		for _, t := range s.MonitorTargets.Targets {
			if t.ContainerID == trimmed {
				return components.PlatformLabel(t.Platform)
			}
		}
	}
	for _, conn := range s.Connectors {
		for _, t := range conn.Targets {
			if t.ContainerID == trimmed {
				return components.PlatformLabel(conn.Platform)
			}
		}
	}
	if strings.Contains(trimmed, "@") {
		return "微信"
	}
	return "渠道"
}

func (s *Store) platformKeyForContainer(id string) string {
	trimmed := strings.TrimSpace(id)
	switch {
	case strings.HasPrefix(trimmed, "bilibili:"):
		return "bilibili"
	case strings.HasPrefix(trimmed, "v2ex:"):
		return "v2ex"
	case strings.HasSuffix(trimmed, "@chatroom"):
		return "wechat"
	default:
		return "wechat"
	}
}

// ContainerDisplayName resolves the best human-readable target name.
func (s *Store) ContainerDisplayName(id, fallbackLabel string) string {
	id = strings.TrimSpace(id)
	fb := strings.TrimSpace(fallbackLabel)
	if fb != "" && fb != id {
		return fb
	}
	if s.MonitorTargets != nil {
		for _, t := range s.MonitorTargets.Targets {
			if t.ContainerID == id && strings.TrimSpace(t.Name) != "" {
				return t.Name
			}
		}
	}
	for _, g := range s.Groups {
		if g.ID == id {
			if lbl := strings.TrimSpace(g.Group.Label); lbl != "" && lbl != id {
				return lbl
			}
			if uiLbl := strings.TrimSpace(g.UITargetLabel); uiLbl != "" && uiLbl != id {
				return uiLbl
			}
		}
	}
	return components.ShortContainerID(id)
}

// FeedTargetOptions builds human-readable target filter options for Feed.
func (s *Store) FeedTargetOptions() ([]string, map[string]string) {
	options := []string{"全部目标"}
	labelToID := map[string]string{"全部目标": ""}
	seen := map[string]bool{}
	if s.MonitorTargets != nil {
		for _, t := range s.MonitorTargets.Targets {
			if seen[t.ContainerID] {
				continue
			}
			seen[t.ContainerID] = true
			lbl := fmt.Sprintf("%s（%s）", t.Name, components.PlatformLabel(t.Platform))
			options = append(options, lbl)
			labelToID[lbl] = t.ContainerID
		}
	}
	return options, labelToID
}

// TargetSelectOptions returns human-readable options for forwarding / direct send dropdowns.
func (s *Store) TargetSelectOptions() ([]string, map[string]string) {
	options := []string{}
	labelToID := map[string]string{}
	if s.MonitorTargets != nil {
		for _, t := range s.MonitorTargets.Targets {
			lbl := fmt.Sprintf("%s（%s）", t.Name, components.PlatformLabel(t.Platform))
			options = append(options, lbl)
			labelToID[lbl] = t.ContainerID
		}
	}
	if len(options) == 0 {
		options = append(options, "暂无可选目标")
	}
	return options, labelToID
}

func (s *Store) resolveTargetIDFromLabel(label string) string {
	_, m := s.TargetSelectOptions()
	if id, ok := m[label]; ok {
		return id
	}
	return ""
}

const unsetScenarioLabel = "默认场景"

// ScenarioOptions returns selectable scenario template labels.
func (s *Store) ScenarioOptions(current string) []string {
	seen := map[string]bool{"": true, unsetScenarioLabel: true}
	out := []string{unsetScenarioLabel}
	if cur := strings.TrimSpace(current); cur != "" && !seen[cur] {
		out = append(out, cur)
		seen[cur] = true
	}
	if s.Catalog != nil {
		for _, item := range s.Catalog.Data.Scenarios {
			if !seen[item.ID] {
				out = append(out, item.ID)
				seen[item.ID] = true
			}
		}
	}
	sort.Strings(out[1:])
	return out
}

func (s *Store) IsGlobalPaused() bool {
	if s.Controls != nil {
		return s.Controls.Global.Paused
	}
	if s.MonitorOverview != nil {
		return s.MonitorOverview.GlobalPaused
	}
	if s.MonitorTargets != nil {
		return s.MonitorTargets.GlobalPaused
	}
	return false
}

func (s *Store) IsGlobalDryRun() bool {
	if s.GlobalRules == nil {
		return false
	}
	if fv, ok := s.GlobalRules.Data.Fields["dry_run"]; ok {
		if b, ok := fv.Effective.(bool); ok {
			return b
		}
		if b, ok := fv.Configured.(bool); ok {
			return b
		}
	}
	return false
}

func (s *Store) LiveSyncLabel() (string, components.Tone) {
	if s.Freshness == "disconnected" || s.LastError != "" {
		return "连接断开", components.ToneDanger
	}
	if s.SSEState == "fresh" || s.Freshness == "fresh" {
		return "实时同步中", components.ToneOK
	}
	return "连接中", components.ToneWarn
}

func runContainerRef(run client.RunView) client.GroupRef {
	if strings.TrimSpace(run.Target.ID) != "" {
		return run.Target
	}
	return run.Source
}

func nonEmptyOr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func scenarioCN(sc string) string {
	switch sc {
	case "degraded":
		return "维护与降级演示"
	case "conflict":
		return "配置冲突演示"
	case "unknown-delivery":
		return "待核对异常演示"
	default:
		return "标准演示"
	}
}

func scenarioKeyFromCN(label string) string {
	switch label {
	case "维护与降级演示":
		return "degraded"
	case "配置冲突演示":
		return "conflict"
	case "待核对异常演示":
		return "unknown-delivery"
	default:
		return "full"
	}
}
