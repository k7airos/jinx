package console

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"jinx/internal/connector"
	"jinx/internal/contracts"
)

type monitorTestEnv struct {
	mu             sync.Mutex
	config         map[string]any
	etag           string
	relayConfig    map[string]any
	relayGroups    []relayGroupInfo
	summaryToday   dispatcherMonitorSummary
	summaryAll     dispatcherMonitorSummary
	feedItems      []MonitorItem
	lastFeedQuery  string
	controlSnap    monitorControlSnapshot
	controlActions []map[string]any

	biliTargets       []connector.HealthTarget
	biliSearchTargets []connector.SearchTargetStatus
	biliDryRun        bool
	biliStatusErr     int

	v2exTargets []connector.HealthTarget
	v2exDryRun  bool

	dispServer  *httptest.Server
	relayServer *httptest.Server
	biliServer  *httptest.Server
	v2exServer  *httptest.Server
	facade      *Facade
}

func newMonitorTestEnv(t *testing.T) *monitorTestEnv {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	env := &monitorTestEnv{
		etag: `"v1"`,
		config: map[string]any{
			"bridge": map[string]any{"dry_run": false},
			"hermes": map[string]any{"profile": "jinx"},
			"rules": map[string]any{
				"laya_filter":                false,
				"bypass_decision_on_mention": true,
				"ignore_xml":                 true,
				"bot_names":                  []any{"Jinx"},
				"self_sender_ids":            []any{"bot-1"},
				"keyword_blocklist":          []any{},
				"batch_size":                 float64(5),
				"idle_timeout_sec":           float64(10),
				"max_batch_wait_sec":         float64(30),
				"max_message_age_sec":        float64(300),
				"session_max_turns":          float64(20),
				"session_max_age_sec":        float64(3600),
				"group_whitelist":            []any{"1@chatroom"},
				"forward_rules": []any{
					map[string]any{
						"id":                  "fwd-1",
						"enabled":             true,
						"source_container_id": "bilibili:BV1demo12345",
						"target_container_id": "1@chatroom",
						"dry_run":             false,
						"include_echo":        false,
						"template":            "{{content}}",
					},
				},
				"group_rules": map[string]any{
					"1@chatroom": map[string]any{
						"enabled":         true,
						"dry_run":         false,
						"target":          "Dispatcher群1",
						"target_group_id": "1@chatroom",
						"mention_only":    true,
						"tone":            "友好简洁",
						"response_goal":   "解答用户疑问",
						"max_reply_runes": float64(300),
						"self_sender_ids": nil,
						"allowed_types":   nil,
					},
				},
			},
		},
		relayConfig: map[string]any{
			"group_control": map[string]any{
				"monitor_all":               false,
				"monitored_groups":          []any{"1@chatroom"},
				"exposed_groups":            []any{"1@chatroom"},
				"group_aliases":             map[string]any{},
				"drop_unexposed_completely": true,
			},
			"filters": map[string]any{
				"keyword_blocklist": []any{},
				"regex_blocklist":   []any{},
				"sender_blocklist":  []any{},
				"allowed_types":     []any{float64(1), float64(49)},
				"clean_content":     true,
				"ignore_echo":       true,
			},
		},
		relayGroups: []relayGroupInfo{
			{
				GroupID:      "1@chatroom",
				GroupName:    "产品核心交流群",
				IsMonitored:  true,
				IsExposed:    true,
				MessageCount: 42,
				ForwardCount: 10,
				LastActiveAt: now,
			},
			{
				GroupID:      "2@chatroom",
				GroupName:    "新发现测试群",
				IsMonitored:  false,
				IsExposed:    false,
				MessageCount: 3,
				LastActiveAt: now.Add(-10 * time.Minute),
			},
		},
		controlSnap: monitorControlSnapshot{
			Revision: "ctrl-1",
			Global:   monitorScopeControl{Paused: false, Revision: "ctrl-1"},
			Groups: map[string]monitorScopeControl{
				"1@chatroom": {Paused: false, Revision: "ctrl-1"},
			},
		},
		biliDryRun: true,
		biliTargets: []connector.HealthTarget{
			{
				ContainerID: "bilibili:BV1demo12345",
				Label:       "B站演示视频",
				URL:         "https://www.bilibili.com/video/BV1demo12345",
				Source:      "static",
				Enabled:     true,
				Stats: &connector.TargetStats{
					TodayFetched:   18,
					TotalFetched:   120,
					TodayForwarded: 5,
					TotalForwarded: 30,
					TodayDate:      time.Now().Format("2006-01-02"),
					LastFetchedAt:  &now,
				},
			},
		},
		biliSearchTargets: []connector.SearchTargetStatus{
			{Keyword: "AI助手", Order: "pubdate", MaxVideos: 10, Enabled: true},
		},
		v2exDryRun: false,
		v2exTargets: []connector.HealthTarget{
			{
				ContainerID: "v2ex:t:990001",
				Label:       "V2EX演示帖子",
				URL:         "https://www.v2ex.com/t/990001",
				Source:      "static",
				Enabled:     true,
				Stats: &connector.TargetStats{
					TodayFetched:  7,
					TotalFetched:  40,
					LastFetchedAt: &now,
				},
			},
		},
		summaryToday: dispatcherMonitorSummary{
			Range:          "today",
			TotalReceived:  12,
			TotalUseful:    6,
			TotalReplied:   3,
			TotalDryRun:    2,
			TotalForwarded: 1,
			TotalFailed:    0,
			ByPlatform: map[string]*dispatcherDailyContainerStats{
				"wechat":   {Platform: "wechat", Received: 8, Useful: 4, Replied: 3, LastActiveAt: &now},
				"bilibili": {Platform: "bilibili", Received: 3, Useful: 2, DryRun: 2, Forwarded: 1, LastActiveAt: &now},
				"v2ex":     {Platform: "v2ex", Received: 1, Useful: 0, LastActiveAt: &now},
			},
			ByContainer: map[string]*dispatcherDailyContainerStats{
				"1@chatroom": {Platform: "wechat", ContainerID: "1@chatroom", Received: 8, Useful: 4, Replied: 3, LastActiveAt: &now},
				"bilibili:BV1demo12345": {Platform: "bilibili", ContainerID: "bilibili:BV1demo12345", Received: 3, Useful: 2, DryRun: 2, Forwarded: 1, LastActiveAt: &now},
				"v2ex:t:990001":         {Platform: "v2ex", ContainerID: "v2ex:t:990001", Received: 1, LastActiveAt: &now},
			},
		},
		summaryAll: dispatcherMonitorSummary{
			Range:          "all",
			TotalReceived:  100,
			TotalUseful:    40,
			TotalReplied:   25,
			TotalDryRun:    10,
			TotalForwarded: 5,
			ByPlatform: map[string]*dispatcherDailyContainerStats{
				"wechat":   {Platform: "wechat", Received: 60, Useful: 25, Replied: 20, LastActiveAt: &now},
				"bilibili": {Platform: "bilibili", Received: 30, Useful: 12, DryRun: 10, Forwarded: 5, LastActiveAt: &now},
				"v2ex":     {Platform: "v2ex", Received: 10, Useful: 3, Replied: 5, LastActiveAt: &now},
			},
			ByContainer: map[string]*dispatcherDailyContainerStats{
				"1@chatroom": {Platform: "wechat", ContainerID: "1@chatroom", Received: 60, Useful: 25, Replied: 20, LastActiveAt: &now},
				"bilibili:BV1demo12345": {Platform: "bilibili", ContainerID: "bilibili:BV1demo12345", Received: 30, Useful: 12, DryRun: 10, Forwarded: 5, LastActiveAt: &now},
				"v2ex:t:990001":         {Platform: "v2ex", ContainerID: "v2ex:t:990001", Received: 10, Useful: 3, Replied: 5, LastActiveAt: &now},
			},
		},
		feedItems: []MonitorItem{
			{
				ID:                "item-1",
				RunID:             "run-1",
				OccurredAt:        now,
				Platform:          "wechat",
				SourceContainerID: "1@chatroom",
				TargetContainerID: "1@chatroom",
				ContainerName:     "1@chatroom",
				Trigger:           "mention",
				Category:          "replied",
				Outcome:           "replied",
				Delivery:          "confirmed",
				Useful:            true,
				Highlight:         true,
				Messages:          []MonitorSourceMessage{{ID: "m1", SenderName: "Alice", Content: "请问怎么使用？", Timestamp: now.Unix()}},
				ReplyText:         "可以参考快速开始文档。",
			},
			{
				ID:                "item-2",
				RunID:             "run-2",
				OccurredAt:        now.Add(-2 * time.Minute),
				Platform:          "bilibili",
				SourceContainerID: "bilibili:BV1demo12345",
				TargetContainerID: "bilibili:BV1demo12345",
				ContainerName:     "",
				Trigger:           "comment",
				Category:          "dry_run",
				Outcome:           "dry_run",
				Delivery:          "dry_run",
				Useful:            true,
				Highlight:         false,
				Messages:          []MonitorSourceMessage{{ID: "m2", SenderName: "UP粉", Content: "求链接", Timestamp: now.Add(-2 * time.Minute).Unix()}},
				ReplyText:         "演练回复内容",
			},
			{
				ID:                "item-3",
				OccurredAt:        now.Add(-5 * time.Minute),
				Platform:          "v2ex",
				SourceContainerID: "v2ex:t:880002",
				TargetContainerID: "v2ex:t:880002",
				ContainerName:     "",
				Trigger:           "reply",
				Category:          "useful",
				Outcome:           "silent",
				Delivery:          "none",
				Useful:            true,
				Highlight:         true,
				Messages:          []MonitorSourceMessage{{ID: "m3", SenderName: "V友", Content: "好用的工具", Timestamp: now.Add(-5 * time.Minute).Unix()}},
			},
		},
	}

	env.dispServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.mu.Lock()
		defer env.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "protocol_version": 1})
		case r.Method == http.MethodGet && r.URL.Path == "/api/config":
			w.Header().Set("ETag", env.etag)
			_ = json.NewEncoder(w).Encode(env.config)
		case r.Method == http.MethodPost && r.URL.Path == "/api/config":
			var patch map[string]any
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			rules := env.config["rules"].(map[string]any)
			for k, v := range patch {
				if k == "dry_run" {
					env.config["bridge"].(map[string]any)["dry_run"] = v
				} else {
					rules[k] = v
				}
			}
			env.etag = fmt.Sprintf(`"v-%d"`, time.Now().UnixNano())
			w.Header().Set("ETag", env.etag)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/monitor/summary":
			rng := r.URL.Query().Get("range")
			if rng == "all" || rng == "7d" {
				s := env.summaryAll
				s.Range = rng
				_ = json.NewEncoder(w).Encode(s)
			} else {
				_ = json.NewEncoder(w).Encode(env.summaryToday)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/monitor/feed":
			env.lastFeedQuery = r.URL.RawQuery
			_ = json.NewEncoder(w).Encode(dispatcherMonitorFeed{
				Items: env.feedItems,
				Total: len(env.feedItems),
				Range: r.URL.Query().Get("range"),
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/control/snapshot":
			_ = json.NewEncoder(w).Encode(env.controlSnap)
		case r.Method == http.MethodPost && r.URL.Path == "/api/control/action":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			env.controlActions = append(env.controlActions, req)
			act := req["action"].(map[string]any)
			scope := act["scope"].(map[string]any)
			paused := act["kind"] == "pause"
			env.controlSnap.Revision = fmt.Sprintf("ctrl-%d", len(env.controlActions)+1)
			if scope["kind"] == "global" {
				env.controlSnap.Global.Paused = paused
				env.controlSnap.Global.Revision = env.controlSnap.Revision
			} else if gid, _ := scope["groupId"].(string); gid != "" {
				env.controlSnap.Groups[gid] = monitorScopeControl{Paused: paused, Revision: env.controlSnap.Revision}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "succeeded", "revision": env.controlSnap.Revision})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/connectors":
			_ = json.NewEncoder(w).Encode(map[string]any{"connectors": []any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/trace/snapshot":
			_ = json.NewEncoder(w).Encode(map[string]any{"cursor": "1", "runs": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(env.dispServer.Close)

	env.relayServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.mu.Lock()
		defer env.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "protocol_version": 1})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/groups":
			_ = json.NewEncoder(w).Encode(env.relayGroups)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/config":
			_ = json.NewEncoder(w).Encode(env.relayConfig)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/config":
			var next map[string]any
			if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			env.relayConfig = next
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(env.relayServer.Close)

	env.biliServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.mu.Lock()
		defer env.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			_ = json.NewEncoder(w).Encode(connector.HealthResponse{
				Status:          "ready",
				ProtocolVersion: connector.ProtocolVersion,
				Platform:        "bilibili",
				Ready:           true,
				DryRun:          env.biliDryRun,
				Capabilities:    []string{"reply_text"},
				Controls:        []string{"dry_run", "targets"},
				Targets:         env.biliTargets,
				SearchTargets:   env.biliSearchTargets,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/control/targets":
			if env.biliStatusErr != 0 {
				w.WriteHeader(env.biliStatusErr)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "simulated error"})
				return
			}
			var req connector.TargetControlRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			switch req.Action {
			case "set_enabled":
				found := false
				for i := range env.biliTargets {
					if env.biliTargets[i].ContainerID == req.ContainerID {
						env.biliTargets[i].Enabled = req.Enabled != nil && *req.Enabled
						found = true
					}
				}
				if !found {
					w.WriteHeader(http.StatusNotFound)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "target not found"})
					return
				}
				_ = json.NewEncoder(w).Encode(connector.TargetControlResponse{
					OK:          true,
					Platform:    "bilibili",
					Action:      req.Action,
					ContainerID: req.ContainerID,
					Enabled:     req.Enabled != nil && *req.Enabled,
					Persisted:   true,
					Targets:     env.biliTargets,
					RequestID:   req.RequestID,
				})
			case "add":
				cid := req.ContainerID
				if cid == "" {
					cid = "bilibili:BV1added9999"
				}
				enabled := true
				if req.Enabled != nil {
					enabled = *req.Enabled
				}
				env.biliTargets = append(env.biliTargets, connector.HealthTarget{
					ContainerID: cid,
					Label:       req.Label,
					URL:         req.URL,
					Source:      "static",
					Enabled:     enabled,
				})
				_ = json.NewEncoder(w).Encode(connector.TargetControlResponse{
					OK:          true,
					Platform:    "bilibili",
					Action:      req.Action,
					ContainerID: cid,
					Enabled:     enabled,
					Persisted:   true,
					Targets:     env.biliTargets,
					RequestID:   req.RequestID,
				})
			case "remove":
				kept := make([]connector.HealthTarget, 0, len(env.biliTargets))
				found := false
				for _, target := range env.biliTargets {
					if target.ContainerID == req.ContainerID {
						found = true
						continue
					}
					kept = append(kept, target)
				}
				if !found {
					w.WriteHeader(http.StatusNotFound)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "target not found"})
					return
				}
				env.biliTargets = kept
				_ = json.NewEncoder(w).Encode(connector.TargetControlResponse{
					OK:          true,
					Platform:    "bilibili",
					Action:      req.Action,
					ContainerID: req.ContainerID,
					Persisted:   true,
					Targets:     env.biliTargets,
					RequestID:   req.RequestID,
				})
			default:
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "unknown action"})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(env.biliServer.Close)

	env.v2exServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.mu.Lock()
		defer env.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			_ = json.NewEncoder(w).Encode(connector.HealthResponse{
				Status:          "ready",
				ProtocolVersion: connector.ProtocolVersion,
				Platform:        "v2ex",
				Ready:           true,
				DryRun:          env.v2exDryRun,
				Capabilities:    []string{"reply_text"},
				Controls:        []string{"dry_run", "targets"},
				Targets:         env.v2exTargets,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(env.v2exServer.Close)

	facade, err := New(Options{
		DispatcherURL:        env.dispServer.URL,
		RelayURL:             env.relayServer.URL,
		BilibiliConnectorURL: env.biliServer.URL,
		Connectors: map[string]string{
			"v2ex": env.v2exServer.URL,
		},
		StateDir: filepath.Join(t.TempDir(), "console-state"),
		Timeout:  3 * time.Second,
	})
	if err != nil {
		t.Fatalf("New facade: %v", err)
	}
	t.Cleanup(func() { _ = facade.Close() })
	env.facade = facade
	return env
}

func monitorGet(facade *Facade, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8090/console/v1/"+path, nil)
	rec := httptest.NewRecorder()
	facade.Handler().ServeHTTP(rec, req)
	return rec
}

func monitorPost(facade *Facade, path string, payload any) *httptest.ResponseRecorder {
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8090/console/v1/"+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	facade.Handler().ServeHTTP(rec, req)
	return rec
}

func TestConnectorTargetViewAndControlEndpoint(t *testing.T) {
	env := newMonitorTestEnv(t)

	// Add a target with bad URL (http://) and bad source to verify strict sanitization.
	env.mu.Lock()
	env.biliTargets = append(env.biliTargets, connector.HealthTarget{
		ContainerID: "bilibili:BV1badurl999",
		Label:       "Bad URL Video",
		URL:         "http://insecure.example.com/video",
		Source:      "unknown_src",
		Enabled:     false,
	})
	env.mu.Unlock()

	rec := monitorGet(env.facade, "connectors")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /connectors status=%d body=%s", rec.Code, rec.Body.String())
	}
	var envResp struct {
		OK    bool `json:"ok"`
		Value struct {
			Data []ConnectorView `json:"data"`
		} `json:"value"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envResp); err != nil || !envResp.OK {
		t.Fatalf("decode connectors: %v body=%s", err, rec.Body.String())
	}

	var bili *ConnectorView
	for i := range envResp.Value.Data {
		if envResp.Value.Data[i].Platform == contracts.PlatformBilibili {
			bili = &envResp.Value.Data[i]
			break
		}
	}
	if bili == nil {
		t.Fatalf("bilibili connector missing")
	}
	if !hasControl(bili.Controls, "targets") || !hasControl(bili.Controls, "dry_run") {
		t.Fatalf("expected dry_run and targets controls, got %v", bili.Controls)
	}
	if len(bili.SearchTargets) != 1 || bili.SearchTargets[0].Keyword != "AI助手" {
		t.Fatalf("expected searchTargets populated, got %+v", bili.SearchTargets)
	}
	for _, target := range bili.Targets {
		switch target.ContainerID {
		case "bilibili:BV1demo12345":
			if target.URL == nil || *target.URL != "https://www.bilibili.com/video/BV1demo12345" {
				t.Fatalf("expected valid https URL, got %v", target.URL)
			}
			if target.Source == nil || *target.Source != "static" {
				t.Fatalf("expected static source, got %v", target.Source)
			}
			if target.Stats == nil || target.Stats.TodayFetched != 18 {
				t.Fatalf("expected stats populated, got %+v", target.Stats)
			}
		case "bilibili:BV1badurl999":
			if target.URL != nil {
				t.Fatalf("expected insecure http URL sanitized to nil, got %q", *target.URL)
			}
			if target.Source != nil {
				t.Fatalf("expected invalid source sanitized to nil, got %q", *target.Source)
			}
		}
	}

	// Test POST /console/v1/connectors/bilibili/targets
	enabled := false
	ctrlRec := monitorPost(env.facade, "connectors/bilibili/targets", connector.TargetControlRequest{
		RequestID:   "ctrl-req-1",
		Action:      "set_enabled",
		ContainerID: "bilibili:BV1demo12345",
		Enabled:     &enabled,
	})
	if ctrlRec.Code != http.StatusOK {
		t.Fatalf("POST /connectors/bilibili/targets status=%d body=%s", ctrlRec.Code, ctrlRec.Body.String())
	}

	// Test HTTP error status mapping
	for status, wantCode := range map[int]string{
		http.StatusBadRequest:          "validation",
		http.StatusConflict:            "conflict",
		http.StatusNotFound:            "not_found",
		http.StatusNotImplemented:      "unsupported",
		http.StatusInternalServerError: "unavailable",
	} {
		env.mu.Lock()
		env.biliStatusErr = status
		env.mu.Unlock()
		errRec := monitorPost(env.facade, "connectors/bilibili/targets", connector.TargetControlRequest{
			RequestID:   fmt.Sprintf("ctrl-err-%d", status),
			Action:      "set_enabled",
			ContainerID: "bilibili:BV1demo12345",
			Enabled:     &enabled,
		})
		var errBody struct {
			OK      bool     `json:"ok"`
			Problem *Problem `json:"problem"`
		}
		if err := json.Unmarshal(errRec.Body.Bytes(), &errBody); err != nil || errBody.OK || errBody.Problem == nil {
			t.Fatalf("expected problem for status %d, got %s", status, errRec.Body.String())
		}
		if errBody.Problem.Code != wantCode {
			t.Fatalf("status %d mapped to %q, want %q", status, errBody.Problem.Code, wantCode)
		}
	}
	env.mu.Lock()
	env.biliStatusErr = 0
	env.mu.Unlock()
}

func TestMonitorOverviewAggregationAndEnrichment(t *testing.T) {
	env := newMonitorTestEnv(t)

	rec := monitorGet(env.facade, "monitor/overview?range=today")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /monitor/overview status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK    bool            `json:"ok"`
		Value MonitorOverview `json:"value"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK {
		t.Fatalf("decode overview: %v body=%s", err, rec.Body.String())
	}
	ov := resp.Value
	if ov.Range != "today" {
		t.Fatalf("range=%q, want today", ov.Range)
	}
	// Fetched: wechat(8) + bilibili(max(3,18)=18) + v2ex(max(1,7)=7) = 33
	if ov.KPI.FetchedCount != 33 {
		t.Fatalf("KPI.FetchedCount=%d, want 33", ov.KPI.FetchedCount)
	}
	if ov.KPI.SentCount != 3 || ov.KPI.DryRunCount != 2 || ov.KPI.UsefulCount != 6 || ov.KPI.ForwardedCount != 1 {
		t.Fatalf("unexpected KPI counts: %+v", ov.KPI)
	}
	if len(ov.Highlights) != 2 {
		t.Fatalf("expected 2 highlights, got %d", len(ov.Highlights))
	}
	// Check enrichment priority on recent items
	if len(ov.RecentItems) != 3 {
		t.Fatalf("expected 3 recent items, got %d", len(ov.RecentItems))
	}
	// item-1: Relay group name overrides Dispatcher target & raw ID
	if ov.RecentItems[0].ContainerName != "产品核心交流群" {
		t.Fatalf("item-1 name=%q, want 产品核心交流群", ov.RecentItems[0].ContainerName)
	}
	// item-2: Connector label + Connector URL
	if ov.RecentItems[1].ContainerName != "B站演示视频" || ov.RecentItems[1].SourceURL != "https://www.bilibili.com/video/BV1demo12345" {
		t.Fatalf("item-2 enriched wrongly: name=%q url=%q", ov.RecentItems[1].ContainerName, ov.RecentItems[1].SourceURL)
	}
	// item-3: Derived V2EX URL and short ID fallback
	if ov.RecentItems[2].SourceURL != "https://www.v2ex.com/t/880002" {
		t.Fatalf("item-3 derived url=%q, want https://www.v2ex.com/t/880002", ov.RecentItems[2].SourceURL)
	}
	// Check Chinese platform labels
	byPlat := map[string]PlatformSummary{}
	for _, p := range ov.Platforms {
		byPlat[p.Platform] = p
	}
	if byPlat["wechat"].Label != "微信群" || byPlat["bilibili"].Label != "B站" || byPlat["v2ex"].Label != "V2EX" {
		t.Fatalf("unexpected platform labels: %+v", ov.Platforms)
	}
	if byPlat["bilibili"].Fetched != 18 || byPlat["bilibili"].StatusText != "演练中" {
		t.Fatalf("unexpected bilibili platform summary: %+v", byPlat["bilibili"])
	}
	if byPlat["v2ex"].Fetched != 7 || byPlat["v2ex"].StatusText != "运行中" {
		t.Fatalf("unexpected v2ex platform summary: %+v", byPlat["v2ex"])
	}

	// Invalid range returns 400
	badRec := monitorGet(env.facade, "monitor/overview?range=999d")
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid range, got %d", badRec.Code)
	}
}

func TestMonitorFeedEnrichmentAndQueryForwarding(t *testing.T) {
	env := newMonitorTestEnv(t)

	rec := monitorGet(env.facade, "monitor/feed?range=7d&platform=bilibili&category=dry_run&limit=20")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /monitor/feed status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK    bool            `json:"ok"`
		Value MonitorFeedPage `json:"value"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK {
		t.Fatalf("decode feed: %v body=%s", err, rec.Body.String())
	}
	if resp.Value.Range != "7d" || resp.Value.Total != 3 {
		t.Fatalf("unexpected feed page: %+v", resp.Value)
	}
	env.mu.Lock()
	q := env.lastFeedQuery
	env.mu.Unlock()
	if !strings.Contains(q, "platform=bilibili") || !strings.Contains(q, "category=dry_run") || !strings.Contains(q, "limit=20") {
		t.Fatalf("query params not forwarded: %q", q)
	}
}

func TestMonitorTargetsMergeAndToggles(t *testing.T) {
	env := newMonitorTestEnv(t)

	// 1. Verify merged targets view
	rec := monitorGet(env.facade, "monitor/targets")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /monitor/targets status=%d body=%s", rec.Code, rec.Body.String())
	}
	var targetsResp struct {
		OK    bool               `json:"ok"`
		Value MonitorTargetsView `json:"value"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &targetsResp); err != nil || !targetsResp.OK {
		t.Fatalf("decode targets: %v body=%s", err, rec.Body.String())
	}
	view := targetsResp.Value
	if len(view.Targets) != 4 {
		t.Fatalf("expected 4 merged targets (2 wechat + 1 bili + 1 v2ex), got %d: %+v", len(view.Targets), view.Targets)
	}
	if len(view.SearchTargets) != 1 || len(view.ForwardRules) != 1 {
		t.Fatalf("expected 1 search target and 1 forward rule, got %d and %d", len(view.SearchTargets), len(view.ForwardRules))
	}

	// 2. set_scrape on bilibili
	f := false
	tr := true
	r1 := monitorPost(env.facade, "monitor/targets/toggle", MonitorTargetToggleInput{
		RequestID:   "tog-scrape-bili",
		ContainerID: "bilibili:BV1demo12345",
		Platform:    "bilibili",
		Action:      "set_scrape",
		Enabled:     &f,
	})
	if r1.Code != http.StatusOK {
		t.Fatalf("set_scrape bilibili failed: %d %s", r1.Code, r1.Body.String())
	}
	var res1 struct {
		OK    bool                      `json:"ok"`
		Value MonitorTargetToggleResult `json:"value"`
	}
	_ = json.Unmarshal(r1.Body.Bytes(), &res1)
	if !res1.OK || res1.Value.Target == nil || res1.Value.Target.ScrapingEnabled {
		t.Fatalf("expected bilibili scraping disabled, got %+v", res1)
	}

	// 3. set_scrape on wechat (existing group -> Relay group_collection)
	r1w := monitorPost(env.facade, "monitor/targets/toggle", MonitorTargetToggleInput{
		RequestID:   "tog-scrape-wx",
		ContainerID: "1@chatroom",
		Platform:    "wechat",
		Action:      "set_scrape",
		Enabled:     &f,
	})
	if r1w.Code != http.StatusOK {
		t.Fatalf("set_scrape wechat failed: %d %s", r1w.Code, r1w.Body.String())
	}

	// 4. set_reply on new target without route yet (auto-creates route with dry_run=true!)
	r2 := monitorPost(env.facade, "monitor/targets/toggle", MonitorTargetToggleInput{
		RequestID:   "tog-reply-new",
		ContainerID: "bilibili:BV1demo12345",
		Platform:    "bilibili",
		Action:      "set_reply",
		Enabled:     &tr,
	})
	if r2.Code != http.StatusOK {
		t.Fatalf("set_reply new route failed: %d %s", r2.Code, r2.Body.String())
	}
	var res2 struct {
		OK    bool                      `json:"ok"`
		Value MonitorTargetToggleResult `json:"value"`
	}
	_ = json.Unmarshal(r2.Body.Bytes(), &res2)
	if !res2.OK || res2.Value.Target == nil || !res2.Value.Target.AutoReplyEnabled || !res2.Value.Target.DryRun {
		t.Fatalf("expected auto-created route with auto_reply=true and dry_run=true, got %+v", res2.Value.Target)
	}

	// 5. set_dry_run on that route
	r3 := monitorPost(env.facade, "monitor/targets/toggle", MonitorTargetToggleInput{
		RequestID:   "tog-dryrun",
		ContainerID: "bilibili:BV1demo12345",
		Platform:    "bilibili",
		Action:      "set_dry_run",
		DryRun:      &f,
	})
	if r3.Code != http.StatusOK {
		t.Fatalf("set_dry_run failed: %d %s", r3.Code, r3.Body.String())
	}
	var res3 struct {
		OK    bool                      `json:"ok"`
		Value MonitorTargetToggleResult `json:"value"`
	}
	_ = json.Unmarshal(r3.Body.Bytes(), &res3)
	if !res3.OK || res3.Value.Target == nil || res3.Value.Target.DryRun {
		t.Fatalf("expected dry_run=false, got %+v", res3.Value.Target)
	}

	// 6. set_pause (global)
	r4 := monitorPost(env.facade, "monitor/targets/toggle", MonitorTargetToggleInput{
		RequestID: "tog-pause-global",
		Action:    "set_pause",
		Enabled:   &tr,
	})
	if r4.Code != http.StatusOK {
		t.Fatalf("set_pause global failed: %d %s", r4.Code, r4.Body.String())
	}
	env.mu.Lock()
	globalPaused := env.controlSnap.Global.Paused
	env.mu.Unlock()
	if !globalPaused {
		t.Fatalf("expected global paused=true")
	}

	// 7. update_rule (allowed fields + reject disallowed)
	r5 := monitorPost(env.facade, "monitor/targets/toggle", MonitorTargetToggleInput{
		RequestID:   "tog-rule-ok",
		ContainerID: "bilibili:BV1demo12345",
		Action:      "update_rule",
		RulePatch: map[string]any{
			"tone":            "专业客观",
			"max_reply_runes": 180,
			"target_label":    "B站主推视频",
		},
	})
	if r5.Code != http.StatusOK {
		t.Fatalf("update_rule failed: %d %s", r5.Code, r5.Body.String())
	}
	var res5 struct {
		OK    bool                      `json:"ok"`
		Value MonitorTargetToggleResult `json:"value"`
	}
	_ = json.Unmarshal(r5.Body.Bytes(), &res5)
	if res5.Value.Target == nil || res5.Value.Target.Rule == nil || res5.Value.Target.Rule.Tone != "专业客观" || res5.Value.Target.Rule.MaxReplyRunes != 180 {
		t.Fatalf("expected updated rule summary, got %+v", res5.Value.Target)
	}

	r5bad := monitorPost(env.facade, "monitor/targets/toggle", MonitorTargetToggleInput{
		RequestID:   "tog-rule-bad",
		ContainerID: "bilibili:BV1demo12345",
		Action:      "update_rule",
		RulePatch:   map[string]any{"support_mode": true},
	})
	if r5bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for disallowed rule_patch field, got %d %s", r5bad.Code, r5bad.Body.String())
	}

	// 8. add_target (bilibili + wechat)
	r6 := monitorPost(env.facade, "monitor/targets/toggle", MonitorTargetToggleInput{
		RequestID: "tog-add-bili",
		Platform:  "bilibili",
		Action:    "add_target",
		URL:       "https://www.bilibili.com/video/BV1added9999",
		Label:     "新监控视频",
		Enabled:   &tr,
	})
	if r6.Code != http.StatusOK {
		t.Fatalf("add_target bilibili failed: %d %s", r6.Code, r6.Body.String())
	}

	r6w := monitorPost(env.facade, "monitor/targets/toggle", MonitorTargetToggleInput{
		RequestID:   "tog-add-wx",
		Platform:    "wechat",
		ContainerID: "3@chatroom",
		Label:       "新增微信群",
		Action:      "add_target",
	})
	if r6w.Code != http.StatusOK {
		t.Fatalf("add_target wechat failed: %d %s", r6w.Code, r6w.Body.String())
	}

	// 9. remove_target (bilibili: removes from both connector and dispatcher)
	r7 := monitorPost(env.facade, "monitor/targets/toggle", MonitorTargetToggleInput{
		RequestID:   "tog-rm-bili",
		ContainerID: "bilibili:BV1demo12345",
		Platform:    "bilibili",
		Action:      "remove_target",
	})
	if r7.Code != http.StatusOK {
		t.Fatalf("remove_target bilibili failed: %d %s", r7.Code, r7.Body.String())
	}
	env.mu.Lock()
	_, stillInDisp := env.config["rules"].(map[string]any)["group_rules"].(map[string]any)["bilibili:BV1demo12345"]
	stillInConn := false
	for _, target := range env.biliTargets {
		if target.ContainerID == "bilibili:BV1demo12345" {
			stillInConn = true
		}
	}
	env.mu.Unlock()
	if stillInDisp || stillInConn {
		t.Fatalf("expected target removed from both dispatcher (%v) and connector (%v)", stillInDisp, stillInConn)
	}
}
