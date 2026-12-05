package execution

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func jinxAgentOption(id, baseURL string, allowSearch, allowFetch bool) BackendOptions {
	return BackendOptions{
		ID:     id,
		Kind:   JinxAgent,
		Models: []Model{{ID: "demo-provider:demo-model", Label: "Jinx Agent Model"}},
		JinxAgent: JinxAgentOptions{
			BaseURL:        baseURL,
			AllowWebSearch: allowSearch,
			AllowWebFetch:  allowFetch,
			MemoryMode:     "none",
			MaxToolSteps:   3,
		},
	}
}

func TestJinxAgentExecuteSystemUserSplitWebEvidenceAndPolicyGating(t *testing.T) {
	t.Setenv("JINX_AGENT_AUTH_TEST", "agent-token-1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/execute" {
			t.Errorf("unexpected endpoint %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer agent-token-1" {
			t.Errorf("missing bearer auth: %q", r.Header.Get("Authorization"))
		}
		var body struct {
			TraceID      string   `json:"traceId"`
			ContainerID  string   `json:"containerId"`
			Model        string   `json:"model"`
			SystemPrompt string   `json:"systemPrompt"`
			UserPrompt   string   `json:"userPrompt"`
			Skills       []string `json:"skills"`
			Tools        []string `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if body.SystemPrompt != "trusted-system" || body.UserPrompt != "untrusted-user" || len(body.Tools) != 1 || body.Tools[0] != "web_search" {
			t.Errorf("unexpected execute payload: %+v", body)
		}
		checkedAt := time.Now().UTC().Format(time.RFC3339Nano)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"traceId":   body.TraceID,
			"text":      "verified agent reply",
			"modelUsed": "routed-backend-model",
			"webEvidence": []WebEvidence{{
				Tool:      "WebSearch",
				URLs:      []string{"https://openai.com/news"},
				CheckedAt: checkedAt,
				OK:        true,
				Text:      "Official release",
			}},
		})
	}))
	defer server.Close()

	opt := jinxAgentOption("agent", server.URL, true, false)
	opt.JinxAgent.AuthTokenEnv = "JINX_AGENT_AUTH_TEST"
	engine := openTest(t, opt)

	cfg := testConfig("agent", false)
	policy := cfg.Policies["demo-policy"]
	policy.NoTools = false
	policy.AllowSoft = false
	policy.Capabilities[WebSearch] = true
	cfg.Policies["demo-policy"] = policy
	publish(t, engine, cfg, "initial")

	result, err := engine.Execute(context.Background(), Request{
		TraceID:      "trace-agent-1",
		GroupID:      "demo-group",
		Prompt:       "trusted-system\nuntrusted-user",
		SystemPrompt: "trusted-system",
		UserPrompt:   "untrusted-user",
		Skills:       []string{"faq"},
		Tools:        []string{"web_search", "web_fetch"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "verified agent reply" || result.Kind != JinxAgent || len(result.WebEvidence) != 1 || result.WebEvidence[0].Tool != "WebSearch" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestJinxAgentFallbackAndHardIsolation(t *testing.T) {
	release := make(chan struct{})
	slowAgent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer slowAgent.Close()
	defer close(release)

	errAgent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "PRIVATE UPSTREAM AGENT ERROR")
	}))
	defer errAgent.Close()

	var fallbackCalls atomic.Int32
	engine := openTest(t,
		jinxAgentOption("agent-slow", slowAgent.URL, false, false),
		jinxAgentOption("agent-err", errAgent.URL, false, false),
		textOption("text-fb", providerFunc(func(context.Context, ModelRequest) (string, error) {
			fallbackCalls.Add(1)
			return "fallback reply", nil
		})),
		personalOption("personal-soft", "http://127.0.0.1:1"),
	)

	// Hard jinx_agent cannot fall back to soft personal backend.
	badCfg := testConfig("agent-slow", true)
	group := badCfg.Groups["demo-group"]
	group.Fallbacks = []RouteAttempt{testAttempt("personal-soft")}
	badCfg.Groups["demo-group"] = group
	if err := engine.Validate(context.Background(), badCfg); Code(err) != "fallback_policy_mismatch" {
		t.Fatalf("expected fallback_policy_mismatch, got %v", err)
	}

	// Read-only jinx_agent timeout can safely fall back to text_only.
	goodCfg := testConfig("agent-slow", false)
	group = goodCfg.Groups["demo-group"]
	group.Fallbacks = []RouteAttempt{testAttempt("text-fb")}
	goodCfg.Groups["demo-group"] = group
	publish(t, engine, goodCfg, "fallback-ok")

	res, err := executeTest(engine, "trace-fb")
	if err != nil || !res.Fallback || res.Text != "fallback reply" || fallbackCalls.Load() != 1 {
		t.Fatalf("expected safe timeout fallback, got %+v %v", res, err)
	}

	// Error response body must never leak.
	errCfg := testConfig("agent-err", false)
	publish(t, engine, errCfg, "err-check")
	_, err = executeTest(engine, "trace-err")
	if err == nil || Code(err) != "backend_http_error" || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("unexpected error or leakage: %v", err)
	}
}
