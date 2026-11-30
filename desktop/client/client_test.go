package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTriStateRoundTripsAndLosslessDistinction(t *testing.T) {
	t.Run("string_list_null_vs_empty_vs_values", func(t *testing.T) {
		type holder struct {
			Inherit TriStateStringList `json:"inherit"`
			Empty   TriStateStringList `json:"empty"`
			Custom  TriStateStringList `json:"custom"`
		}
		in := holder{
			Inherit: TriStringsNull(),
			Empty:   TriStringsEmpty(),
			Custom:  TriStringsValues("alpha", "beta"),
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if string(raw) != `{"inherit":null,"empty":[],"custom":["alpha","beta"]}` {
			t.Fatalf("unexpected JSON: %s", raw)
		}
		var out holder
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out.Inherit.Mode != TriNull || out.Empty.Mode != TriEmpty || out.Custom.Mode != TriValues {
			t.Fatalf("tri-state modes lost on roundtrip: %+v", out)
		}
		if len(out.Custom.Values) != 2 || out.Custom.Values[0] != "alpha" || out.Custom.Values[1] != "beta" {
			t.Fatalf("custom values mismatch: %+v", out.Custom.Values)
		}
	})

	t.Run("int_list_null_vs_empty_vs_values", func(t *testing.T) {
		type holder struct {
			Inherit TriStateIntList `json:"inherit"`
			Empty   TriStateIntList `json:"empty"`
			Custom  TriStateIntList `json:"custom"`
		}
		in := holder{
			Inherit: TriIntsNull(),
			Empty:   TriIntsEmpty(),
			Custom:  TriIntsValues(1, 49, 81),
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if string(raw) != `{"inherit":null,"empty":[],"custom":[1,49,81]}` {
			t.Fatalf("unexpected JSON: %s", raw)
		}
		var out holder
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out.Inherit.Mode != TriNull || out.Empty.Mode != TriEmpty || out.Custom.Mode != TriValues {
			t.Fatalf("tri-state int modes lost: %+v", out)
		}
	})
}

func TestLoopbackURLValidation(t *testing.T) {
	valid := []string{
		"http://127.0.0.1:8090",
		"http://127.0.0.1:8090/",
		"http://localhost:8099",
		"http://[::1]:8090",
	}
	for _, u := range valid {
		if _, err := NewHTTPClient(u); err != nil {
			t.Fatalf("expected valid loopback URL %q, got error: %v", u, err)
		}
	}

	invalid := []string{
		"",
		"https://127.0.0.1:8090",
		"http://127.0.0.1",
		"http://192.168.1.10:8090",
		"http://example.com:8090",
		"http://user:pass@127.0.0.1:8090",
		"http://127.0.0.1:8090/console",
		"http://127.0.0.1:8090?foo=bar",
		"http://127.0.0.1:8090?",
		"http://127.0.0.1:8090#frag",
		"http://127.0.0.1:8090#",
	}
	for _, u := range invalid {
		if _, err := NewHTTPClient(u); err == nil {
			t.Fatalf("expected loopback validator to reject %q", u)
		}
	}
}

func TestMockClientScenariosAndInvariants(t *testing.T) {
	ctx := context.Background()

	t.Run("full_connector_dry_run_confirmed_flow", func(t *testing.T) {
		m := NewMockClient("full")
		conns, err := m.ListConnectors(ctx)
		if err != nil || len(conns.Data) != 2 {
			t.Fatalf("ListConnectors failed: %v", err)
		}
		bili := conns.Data[0]
		if bili.Platform != "bilibili" || bili.DryRun == nil || !*bili.DryRun {
			t.Fatalf("unexpected initial bilibili state: %+v", bili)
		}

		plan, err := m.PlanConnectorDryRun(ctx, "bilibili", ConnectorDryRunPlanInput{
			RequestID: "req-bili-1", ExpectedDryRun: true, TargetDryRun: false,
		})
		if err != nil {
			t.Fatalf("PlanConnectorDryRun: %v", err)
		}
		if plan.Persisted {
			t.Fatalf("expected persisted=false warning in plan")
		}

		if _, err := m.ApplyConnectorDryRun(ctx, "bilibili", ConnectorDryRunApplyInput{
			RequestID: "req-bili-apply-bad", PlanID: plan.ID, Token: plan.Token, Confirm: false,
		}); err == nil {
			t.Fatalf("expected ApplyConnectorDryRun to reject confirm=false")
		}

		res, err := m.ApplyConnectorDryRun(ctx, "bilibili", ConnectorDryRunApplyInput{
			RequestID: "req-bili-apply-ok", PlanID: plan.ID, Token: plan.Token, Confirm: true,
		})
		if err != nil {
			t.Fatalf("ApplyConnectorDryRun: %v", err)
		}
		if !res.ReadbackVerified || res.DryRun != false || res.PreviousDryRun != true {
			t.Fatalf("unexpected apply readback: %+v", res)
		}
		arch, err := m.GetArchitecture(ctx)
		if err != nil {
			t.Fatalf("GetArchitecture: %v", err)
		}
		for _, a := range arch.Actions {
			if a.Platform == "bilibili" && a.Kind == "reply_text" && a.State != "ready" {
				t.Fatalf("expected bilibili reply_text ready after disabling dry_run, got %q", a.State)
			}
		}
	})

	t.Run("conflict_scenario_returns_409", func(t *testing.T) {
		m := NewMockClient("conflict")
		groups, err := m.ListGroups(ctx)
		if err != nil || len(groups.Data.Items) == 0 {
			t.Fatalf("ListGroups: %v", err)
		}
		g := groups.Data.Items[0]
		val, _ := json.Marshal(420)
		plan, err := m.PlanChange(ctx, PlanInput{
			RequestID:     "req-conflict-plan",
			Base:          g.Versions,
			SchemaVersion: SchemaVersion,
			Edits:         []Edit{{Kind: "field", Scope: Scope{Kind: "group", GroupID: g.ID}, Field: "max_reply_runes", Value: val}},
		})
		if err != nil {
			t.Fatalf("PlanChange: %v", err)
		}
		_, err = m.PublishChange(ctx, PublishInput{
			RequestID: "req-conflict-pub", PlanID: plan.ID, Token: plan.Token,
		})
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != 409 || apiErr.Problem.Code != "conflict" {
			t.Fatalf("expected 409 conflict on PublishChange, got %v", err)
		}
	})

	t.Run("unknown_delivery_and_degraded_invariants", func(t *testing.T) {
		m := NewMockClient("degraded")
		ov, err := m.GetOverview(ctx)
		if err != nil {
			t.Fatalf("GetOverview: %v", err)
		}
		if ov.Freshness != "stale" {
			t.Fatalf("expected stale overview freshness in degraded mode, got %q", ov.Freshness)
		}
		ctl, err := m.GetControls(ctx)
		if err != nil || ctl.Maintenance == nil || !ctl.Maintenance.Active {
			t.Fatalf("expected active maintenance in degraded scenario")
		}
		drift, err := m.GetConfigurationDrift(ctx, "dispatcher")
		if err != nil || drift.Data.Drift == nil || !*drift.Data.Drift {
			t.Fatalf("expected dispatcher drift=true in degraded scenario")
		}

		// echo_inferred with submittedAt=nil and attempt succeeded with delivery=unknown
		r1, err := m.GetRun(ctx, "run-demo-001")
		if err != nil {
			t.Fatalf("GetRun 001: %v", err)
		}
		ev := r1.Data.Run.DeliveryEvidence
		if ev.SubmittedAt != nil || ev.SubmittedAtSource == nil || *ev.SubmittedAtSource != "echo_inferred" || ev.ConfirmedAt == nil {
			t.Fatalf("echo_inferred evidence violated: %+v", ev)
		}
		r3, err := m.GetRun(ctx, "run-demo-003")
		if err != nil {
			t.Fatalf("GetRun 003: %v", err)
		}
		if r3.Data.Run.Attempts[0].Status != "succeeded" || r3.Data.Run.Delivery != "unknown" {
			t.Fatalf("expected attempt=succeeded + delivery=unknown, got %+v", r3.Data.Run)
		}
	})
}

func TestHTTPClientSecurityAndSSEBounds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.com/", http.StatusFound)
	}))
	defer srv.Close()

	hc, err := NewHTTPClient(srv.URL)
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}
	if _, err := hc.Bootstrap(context.Background()); err == nil {
		t.Fatal("expected HTTPClient to refuse HTTP redirect")
	}

	// Oversized multi-line SSE frame must be dropped cleanly without emitting a corrupted payload.
	chunk := strings.Repeat("x", 64*1024)
	var sse strings.Builder
	sse.WriteString("id: c-1\nevent: run\n")
	for i := 0; i < 40; i++ {
		sse.WriteString("data: ")
		sse.WriteString(chunk)
		sse.WriteByte('\n')
	}
	sse.WriteString("\n")
	sse.WriteString("id: c-2\nevent: run\ndata: {\"ok\":true}\n\n")

	var frames []string
	var unavailable int
	cursor, lastID := "", ""
	readSSEStream(strings.NewReader(sse.String()), &cursor, &lastID, sseCallbacks{
		onFrame: func(name, id string, payload []byte) {
			frames = append(frames, id+":"+string(payload))
		},
		onUnavailable: func(Problem) {
			unavailable++
		},
	})
	if unavailable == 0 {
		t.Fatal("expected oversized SSE frame to signal unavailable")
	}
	if len(frames) != 1 || frames[0] != `c-2:{"ok":true}` {
		t.Fatalf("expected only second valid SSE frame to pass, got %v", frames)
	}
}

func TestMockMonitorAndExecutionWorkflows(t *testing.T) {
	ctx := context.Background()

	t.Run("monitor_overview_ranges_and_feed_filters", func(t *testing.T) {
		m := NewMockClient("full")

		ovToday, err := m.GetMonitorOverview(ctx, "today")
		if err != nil {
			t.Fatalf("GetMonitorOverview(today): %v", err)
		}
		ov7d, err := m.GetMonitorOverview(ctx, "7d")
		if err != nil {
			t.Fatalf("GetMonitorOverview(7d): %v", err)
		}
		ovAll, err := m.GetMonitorOverview(ctx, "all")
		if err != nil {
			t.Fatalf("GetMonitorOverview(all): %v", err)
		}
		if !(ovToday.KPI.FetchedCount < ov7d.KPI.FetchedCount && ov7d.KPI.FetchedCount < ovAll.KPI.FetchedCount) {
			t.Fatalf("expected distinct increasing counts across today(%d) < 7d(%d) < all(%d)",
				ovToday.KPI.FetchedCount, ov7d.KPI.FetchedCount, ovAll.KPI.FetchedCount)
		}
		if len(ovToday.Platforms) != 3 {
			t.Fatalf("expected 3 platform summaries, got %d", len(ovToday.Platforms))
		}
		if len(ovToday.Highlights) == 0 {
			t.Fatalf("expected highlighted leads in today overview")
		}

		feedToday, err := m.GetMonitorFeed(ctx, MonitorFeedFilter{Range: "today"})
		if err != nil {
			t.Fatalf("GetMonitorFeed(today): %v", err)
		}
		feed7d, err := m.GetMonitorFeed(ctx, MonitorFeedFilter{Range: "7d"})
		if err != nil {
			t.Fatalf("GetMonitorFeed(7d): %v", err)
		}
		feedAll, err := m.GetMonitorFeed(ctx, MonitorFeedFilter{Range: "all"})
		if err != nil {
			t.Fatalf("GetMonitorFeed(all): %v", err)
		}
		if !(feedToday.Total < feed7d.Total && feed7d.Total < feedAll.Total) {
			t.Fatalf("expected feed totals today(%d) < 7d(%d) < all(%d)", feedToday.Total, feed7d.Total, feedAll.Total)
		}

		biliOnly, err := m.GetMonitorFeed(ctx, MonitorFeedFilter{Range: "all", Platform: "bilibili", Category: "dry_run"})
		if err != nil || len(biliOnly.Items) == 0 {
			t.Fatalf("expected bilibili dry_run items, got %d err=%v", len(biliOnly.Items), err)
		}
		for _, it := range biliOnly.Items {
			if it.Platform != "bilibili" || it.Category != "dry_run" {
				t.Fatalf("unexpected filtered item: %+v", it)
			}
		}
	})

	t.Run("degraded_and_unknown_delivery_monitor_alerts", func(t *testing.T) {
		for _, sc := range []string{"degraded", "unknown-delivery"} {
			m := NewMockClient(sc)
			ov, err := m.GetMonitorOverview(ctx, "today")
			if err != nil {
				t.Fatalf("GetMonitorOverview(%s): %v", sc, err)
			}
			foundUnknown := false
			for _, al := range ov.Alerts {
				if al.Code == "delivery_unknown" {
					foundUnknown = true
					break
				}
			}
			if !foundUnknown {
				t.Fatalf("scenario %s expected delivery_unknown alert, got %+v", sc, ov.Alerts)
			}
		}
	})

	t.Run("monitor_target_mutations_and_connector_controls", func(t *testing.T) {
		m := NewMockClient("full")

		tv, err := m.GetMonitorTargets(ctx)
		if err != nil || len(tv.Targets) != 5 || len(tv.SearchTargets) != 2 {
			t.Fatalf("unexpected initial monitor targets: targets=%d search=%d err=%v", len(tv.Targets), len(tv.SearchTargets), err)
		}

		// set_scrape, set_reply, set_pause, set_dry_run, update_rule
		res, err := m.ToggleMonitorTarget(ctx, MonitorTargetToggleInput{
			RequestID: "req-m-1", ContainerID: "bilibili:BV1example0001", Action: "set_scrape", Enabled: ptrBool(false),
		})
		if err != nil || !res.OK || res.Target == nil || res.Target.ScrapingEnabled {
			t.Fatalf("set_scrape failed: %+v err=%v", res, err)
		}
		res, err = m.ToggleMonitorTarget(ctx, MonitorTargetToggleInput{
			RequestID: "req-m-2", ContainerID: "bilibili:BV1example0001", Action: "set_reply", Enabled: ptrBool(false),
		})
		if err != nil || res.Target == nil || res.Target.AutoReplyEnabled {
			t.Fatalf("set_reply failed: %+v err=%v", res, err)
		}
		res, err = m.ToggleMonitorTarget(ctx, MonitorTargetToggleInput{
			RequestID: "req-m-3", ContainerID: "bilibili:BV1example0001", Action: "set_pause", Enabled: ptrBool(true),
		})
		if err != nil || res.Target == nil || !res.Target.Paused {
			t.Fatalf("set_pause failed: %+v err=%v", res, err)
		}
		res, err = m.ToggleMonitorTarget(ctx, MonitorTargetToggleInput{
			RequestID: "req-m-4", ContainerID: "bilibili:BV1example0001", Action: "set_dry_run", DryRun: ptrBool(false),
		})
		if err != nil || res.Target == nil || res.Target.DryRun {
			t.Fatalf("set_dry_run failed: %+v err=%v", res, err)
		}
		res, err = m.ToggleMonitorTarget(ctx, MonitorTargetToggleInput{
			RequestID: "req-m-5", ContainerID: "bilibili:BV1example0001", Action: "update_rule",
			RulePatch: map[string]any{
				"target_label":    "效率工具评测（已更新）",
				"mention_only":    true,
				"max_reply_runes": 180,
				"promo_keywords":  []string{"mac", "效率"},
			},
		})
		if err != nil || res.Target == nil || res.Target.Name != "效率工具评测（已更新）" || !res.Target.Rule.MentionOnly || res.Target.Rule.MaxReplyRunes != 180 {
			t.Fatalf("update_rule failed: %+v err=%v", res, err)
		}

		// add_target + remove_target
		added, err := m.ToggleMonitorTarget(ctx, MonitorTargetToggleInput{
			RequestID: "req-m-6", Platform: "bilibili", Action: "add_target",
			URL: "https://www.bilibili.com/video/BV1example9999", Label: "新增评测视频",
		})
		if err != nil || !added.OK || added.ContainerID != "bilibili:BV1example9999" {
			t.Fatalf("add_target failed: %+v err=%v", added, err)
		}
		removed, err := m.ToggleMonitorTarget(ctx, MonitorTargetToggleInput{
			RequestID: "req-m-7", ContainerID: "bilibili:BV1example9999", Action: "remove_target",
		})
		if err != nil || !removed.OK {
			t.Fatalf("remove_target failed: %+v err=%v", removed, err)
		}

		// ControlConnectorTarget set_search_enabled
		ctrlRes, err := m.ControlConnectorTarget(ctx, "bilibili", TargetControlRequest{
			RequestID: "req-c-1", Action: "set_search_enabled", Keyword: "效率工具", Enabled: ptrBool(false),
		})
		if err != nil || !ctrlRes.OK || ctrlRes.Enabled {
			t.Fatalf("ControlConnectorTarget(set_search_enabled) failed: %+v err=%v", ctrlRes, err)
		}
		tv2, err := m.GetMonitorTargets(ctx)
		if err != nil {
			t.Fatalf("GetMonitorTargets after search toggle: %v", err)
		}
		for _, st := range tv2.SearchTargets {
			if st.Keyword == "效率工具" && st.Enabled {
				t.Fatalf("expected search keyword 效率工具 to be disabled")
			}
		}
	})

	t.Run("execution_snapshot_plan_apply_and_attention", func(t *testing.T) {
		m := NewMockClient("full")

		att, err := m.ListAttention(ctx)
		if err != nil || !att.Data.RunsAvailable {
			t.Fatalf("ListAttention failed: %+v err=%v", att, err)
		}

		snap, err := m.GetExecutionSnapshot(ctx)
		if err != nil || snap.Revision == "" {
			t.Fatalf("GetExecutionSnapshot failed: %+v err=%v", snap, err)
		}

		nextCfg := snap.Config
		nextCfg.Groups["100001@chatroom"] = Routing{
			RouteID:  "route-updated",
			PolicyID: "default",
			Primary:  RouteAttempt{BackendID: "alma-demo", ModelID: "demo-reasoning", TimeoutSec: 45},
		}
		plan, err := m.PlanExecution(ctx, ExecutionPlanInput{
			ExpectedRevision: snap.Revision,
			Config:           nextCfg,
		})
		if err != nil || len(plan.AffectedGroups) == 0 {
			t.Fatalf("PlanExecution failed: %+v err=%v", plan, err)
		}

		applied, err := m.ApplyExecution(ctx, ExecutionApplyInput{
			ExpectedRevision: snap.Revision,
			RequestID:        "req-exec-1",
			Config:           nextCfg,
		})
		if err != nil || applied.Replayed || applied.AppliedRevision == snap.Revision {
			t.Fatalf("ApplyExecution failed: %+v err=%v", applied, err)
		}
		// Idempotent replay with same RequestID
		replayed, err := m.ApplyExecution(ctx, ExecutionApplyInput{
			ExpectedRevision: snap.Revision,
			RequestID:        "req-exec-1",
			Config:           nextCfg,
		})
		if err != nil || !replayed.Replayed || replayed.AppliedRevision != applied.AppliedRevision {
			t.Fatalf("expected idempotent replay, got %+v err=%v", replayed, err)
		}
		// Stale revision conflict
		_, err = m.ApplyExecution(ctx, ExecutionApplyInput{
			ExpectedRevision: snap.Revision,
			RequestID:        "req-exec-2",
			Config:           nextCfg,
		})
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != 409 {
			t.Fatalf("expected 409 conflict for stale execution revision, got %v", err)
		}
	})
}
