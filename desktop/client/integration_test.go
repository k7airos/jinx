package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPClientEndpointsAndResumableSSE(t *testing.T) {
	var seenLastEventID atomic.Value
	var sseCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/console/v1/bootstrap":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"ok": true,
				"value": {
					"streamId": "stream-1",
					"cursor": "cur-1",
					"lastSeq": 1,
					"overview": {
						"data": {
							"stats": {"total_received": 12},
							"statsSource": "persistent_cumulative",
							"statsAvailable": true,
							"pendingMeaning": "pending_and_in_flight_messages",
							"services": [],
							"controls": {"supported": false, "enabled": false, "reason": "read only"},
							"recentRuns": [],
							"trace": {"supported": true, "enabled": true, "domain": "run", "streamId": "stream-1", "cursor": "cur-1", "lastSeq": 1},
							"currentWork": {"executing": 1},
							"workSource": "retained_trace_snapshot",
							"attention": []
						},
						"observedAt": "2026-11-24T08:00:00Z",
						"source": "dispatcher",
						"freshness": "fresh",
						"completeness": "partial",
						"revision": "rev-1"
					},
					"activeOperations": [],
					"capabilities": {"catalog": {"supported": true, "enabled": true}},
					"schemas": {"schemaVersion": "console-rules-v1", "group": {}, "global": {}},
					"eventStream": {"supported": true, "enabled": true, "domain": "run"}
				}
			}`))
		case "/console/v1/connectors/bilibili/dry-run/apply":
			if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"ok":false,"problem":{"code":"unknown","message":"Connector write outcome ambiguous","requestId":"req-1","retry":"read"}}`))
		case "/console/v1/events":
			if id := r.Header.Get("Last-Event-ID"); id != "" {
				seenLastEventID.Store(id)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			attempt := sseCount.Add(1)
			if attempt == 1 {
				_, _ = fmt.Fprint(w, ": keepalive\n\n")
				_, _ = fmt.Fprint(w, "id: cur-2\nevent: run\ndata: {\"streamId\":\"stream-1\",\"seq\":2,\"cursor\":\"cur-2\",\"occurredAt\":\"2026-11-24T08:01:00Z\",\"entity\":\"run\",\"entityId\":\"run-1\",\"revision\":\"rev-2\",\"kind\":\"run_changed\",\"reasonCode\":\"\",\"phase\":\"terminal\",\"outcome\":\"replied\",\"delivery\":\"confirmed\"}\n\n")
				flusher.Flush()
				return
			}
			_, _ = fmt.Fprint(w, "event: reset_required\ndata: {\"code\":\"reset_required\",\"message\":\"Cursor expired\",\"retry\":\"read\"}\n\n")
			flusher.Flush()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	if !strings.HasPrefix(srv.URL, "http://127.0.0.1:") {
		t.Fatalf("unexpected httptest URL: %s", srv.URL)
	}
	hc, err := NewHTTPClient(srv.URL)
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	boot, err := hc.Bootstrap(ctx)
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if boot.Overview.Data.Stats.TotalReceived == nil || *boot.Overview.Data.Stats.TotalReceived != 12 {
		t.Fatalf("unexpected bootstrap overview: %+v", boot.Overview)
	}

	_, err = hc.ApplyConnectorDryRun(ctx, "bilibili", ConnectorDryRunApplyInput{
		RequestID: "req-1", PlanID: "p-1", Token: "t-1", Confirm: true,
	})
	var apiErr *APIError
	if !okAPI(err, &apiErr) || apiErr.Status != 202 || apiErr.Problem.Code != "unknown" {
		t.Fatalf("expected 202 unknown APIError, got %v", err)
	}

	events := make(chan RunEvent, 4)
	resets := make(chan Problem, 2)
	stop := hc.SubscribeRuns(ctx, "cur-1", RunCallbacks{
		OnEvent:         func(ev RunEvent) { events <- ev },
		OnResetRequired: func(p Problem) { resets <- p },
	})
	defer stop()

	select {
	case ev := <-events:
		if ev.EntityID != "run-1" || ev.Cursor != "cur-2" {
			t.Fatalf("unexpected SSE event: %+v", ev)
		}
	case <-ctx.Done():
		t.Fatalf("timed out waiting for SSE run event")
	}

	select {
	case p := <-resets:
		if p.Code != "reset_required" {
			t.Fatalf("unexpected reset problem: %+v", p)
		}
	case <-ctx.Done():
		t.Fatalf("timed out waiting for SSE reset_required after reconnect")
	}

	gotLast, _ := seenLastEventID.Load().(string)
	if gotLast != "cur-2" {
		t.Fatalf("expected reconnect to send Last-Event-ID=cur-2, got %q", gotLast)
	}

	// Ensure TriState encoding works inside Edit.Value too.
	raw, _ := json.Marshal(TriStringsEmpty())
	if string(raw) != "[]" {
		t.Fatalf("expected [] for empty tri-state")
	}
}

func TestHTTPClientMonitorExecutionAndFilters(t *testing.T) {
	var seenFeedQuery string
	var seenRunsQuery string
	var seenChangesQuery string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/console/v1/monitor/overview":
			_, _ = w.Write([]byte(`{"ok":true,"value":{"range":"7d","observed_at":"2026-11-24T08:00:00Z","kpi":{"sent_count":14,"dry_run_count":5,"fetched_count":120,"useful_count":42,"forwarded_count":6,"alert_count":1,"active_targets":4,"global_paused":false},"platforms":[],"recent_items":[],"highlights":[],"alerts":[],"global_paused":false}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/console/v1/monitor/feed":
			seenFeedQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"ok":true,"value":{"items":[{"id":"m1","run_id":"r1","occurred_at":"2026-11-24T08:00:00Z","platform":"bilibili","source_container_id":"bilibili:BV1example0001","target_container_id":"bilibili:BV1example0001","container_name":"测试视频","source_url":"https://www.bilibili.com/video/BV1example0001","trigger":"keyword","category":"dry_run","outcome":"replied","delivery":"blocked","useful":true,"highlight":true}],"total":1,"range":"today","observed_at":"2026-11-24T08:00:00Z"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/console/v1/monitor/targets":
			_, _ = w.Write([]byte(`{"ok":true,"value":{"targets":[{"container_id":"bilibili:BV1example0001","platform":"bilibili","name":"测试视频","scraping_enabled":true,"auto_reply_enabled":true,"dry_run":true}],"search_targets":[{"keyword":"效率工具","enabled":true}],"forward_rules":[],"global_paused":false,"observed_at":"2026-11-24T08:00:00Z"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/console/v1/monitor/targets/toggle":
			_, _ = w.Write([]byte(`{"ok":true,"value":{"ok":true,"container_id":"bilibili:BV1example0001","platform":"bilibili","action":"set_scrape","persisted":true,"summary":"已更新"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/console/v1/connectors/bilibili/targets":
			_, _ = w.Write([]byte(`{"ok":true,"value":{"ok":true,"platform":"bilibili","action":"set_search_enabled","enabled":false,"persisted":true,"request_id":"req-t1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/console/v1/execution/snapshot":
			_, _ = w.Write([]byte(`{"ok":true,"value":{"revision":"exec-1","config":{"schemaVersion":"console-rules-v1","groups":{},"profiles":{},"policies":{}}}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/console/v1/execution/plan":
			_, _ = w.Write([]byte(`{"ok":true,"value":{"expectedRevision":"exec-1","configDigest":"abc123","affectedGroups":["100001@chatroom"],"effects":["update"],"warnings":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/console/v1/execution/apply":
			_, _ = w.Write([]byte(`{"ok":true,"value":{"snapshot":{"revision":"exec-2","config":{"schemaVersion":"console-rules-v1","groups":{},"profiles":{},"policies":{}}},"appliedRevision":"exec-2","replayed":false}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/console/v1/attention":
			_, _ = w.Write([]byte(`{"ok":true,"value":{"data":{"items":[],"runsAvailable":true},"observedAt":"2026-11-24T08:00:00Z","source":"trace","freshness":"fresh","completeness":"partial","revision":"att-1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/console/v1/runs":
			seenRunsQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"ok":true,"value":{"data":{"items":[],"coverageSince":"2026-11-24T00:00:00Z","watermark":"w1"},"observedAt":"2026-11-24T08:00:00Z","source":"trace","freshness":"fresh","completeness":"complete","revision":"r1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/console/v1/changes":
			seenChangesQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"ok":true,"value":{"data":{"items":[]},"observedAt":"2026-11-24T08:00:00Z","source":"journal","freshness":"fresh","completeness":"complete","revision":"c1"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	hc, err := NewHTTPClient(srv.URL)
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}
	ctx := context.Background()

	ov, err := hc.GetMonitorOverview(ctx, "7d")
	if err != nil || ov.Range != "7d" || ov.KPI.SentCount != 14 {
		t.Fatalf("GetMonitorOverview: %+v err=%v", ov, err)
	}

	feed, err := hc.GetMonitorFeed(ctx, MonitorFeedFilter{
		Range: "today", Platform: "bilibili", ContainerID: "bilibili:BV1example0001", Category: "dry_run", Query: "效率", Limit: 20,
	})
	if err != nil || feed.Total != 1 || len(feed.Items) != 1 {
		t.Fatalf("GetMonitorFeed: %+v err=%v", feed, err)
	}
	for _, want := range []string{"range=today", "platform=bilibili", "containerId=bilibili%3ABV1example0001", "category=dry_run", "limit=20"} {
		if !strings.Contains(seenFeedQuery, want) {
			t.Fatalf("feed query %q missing %q", seenFeedQuery, want)
		}
	}

	targets, err := hc.GetMonitorTargets(ctx)
	if err != nil || len(targets.Targets) != 1 || len(targets.SearchTargets) != 1 {
		t.Fatalf("GetMonitorTargets: %+v err=%v", targets, err)
	}
	toggleRes, err := hc.ToggleMonitorTarget(ctx, MonitorTargetToggleInput{
		RequestID: "req-1", ContainerID: "bilibili:BV1example0001", Action: "set_scrape", Enabled: ptrBool(false),
	})
	if err != nil || !toggleRes.OK {
		t.Fatalf("ToggleMonitorTarget: %+v err=%v", toggleRes, err)
	}
	ctrlRes, err := hc.ControlConnectorTarget(ctx, "bilibili", TargetControlRequest{
		RequestID: "req-t1", Action: "set_search_enabled", Keyword: "效率工具", Enabled: ptrBool(false),
	})
	if err != nil || !ctrlRes.OK {
		t.Fatalf("ControlConnectorTarget: %+v err=%v", ctrlRes, err)
	}

	snap, err := hc.GetExecutionSnapshot(ctx)
	if err != nil || snap.Revision != "exec-1" {
		t.Fatalf("GetExecutionSnapshot: %+v err=%v", snap, err)
	}
	plan, err := hc.PlanExecution(ctx, ExecutionPlanInput{ExpectedRevision: "exec-1", Config: snap.Config})
	if err != nil || plan.ConfigDigest != "abc123" {
		t.Fatalf("PlanExecution: %+v err=%v", plan, err)
	}
	applyRes, err := hc.ApplyExecution(ctx, ExecutionApplyInput{ExpectedRevision: "exec-1", RequestID: "r1", Config: snap.Config})
	if err != nil || applyRes.AppliedRevision != "exec-2" {
		t.Fatalf("ApplyExecution: %+v err=%v", applyRes, err)
	}
	att, err := hc.ListAttention(ctx)
	if err != nil || !att.Data.RunsAvailable {
		t.Fatalf("ListAttention: %+v err=%v", att, err)
	}

	from := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	fb := true
	if _, err := hc.ListRuns(ctx, RunFilter{From: &from, To: &to, Fallback: &fb, Version: "disp-v10"}); err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	for _, want := range []string{"from=2026-11-23T00%3A00%3A00Z", "to=2026-11-24T00%3A00%3A00Z", "fallback=true", "version=disp-v10"} {
		if !strings.Contains(seenRunsQuery, want) {
			t.Fatalf("runs query %q missing %q", seenRunsQuery, want)
		}
	}
	if _, err := hc.ListChanges(ctx, ChangeFilter{From: &from, To: &to}); err != nil {
		t.Fatalf("ListChanges: %v", err)
	}
	for _, want := range []string{"from=2026-11-23T00%3A00%3A00Z", "to=2026-11-24T00%3A00%3A00Z"} {
		if !strings.Contains(seenChangesQuery, want) {
			t.Fatalf("changes query %q missing %q", seenChangesQuery, want)
		}
	}
}

func okAPI(err error, target **APIError) bool {
	if err == nil {
		return false
	}
	typed, ok := err.(*APIError)
	if ok {
		*target = typed
	}
	return ok
}
