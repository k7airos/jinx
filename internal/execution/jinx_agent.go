package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
)

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func (engine *Engine) runJinxAgent(ctx context.Context, option BackendOptions, attempt RouteAttempt, policy Policy, request Request, boundary func(func() error) error) (executionOutput, error) {
	if err := boundary(func() error { return nil }); err != nil {
		return executionOutput{remote: "not_applicable"}, err
	}
	var allowedTools []string
	if !policy.NoTools {
		if policy.Capabilities[WebSearch] && option.JinxAgent.AllowWebSearch && (len(request.Tools) == 0 || containsString(request.Tools, "web_search")) {
			allowedTools = append(allowedTools, "web_search")
		}
		if policy.Capabilities[WebFetch] && option.JinxAgent.AllowWebFetch && (len(request.Tools) == 0 || containsString(request.Tools, "web_fetch")) {
			allowedTools = append(allowedTools, "web_fetch")
		}
	}
	systemPrompt := request.SystemPrompt
	userPrompt := request.UserPrompt
	if strings.TrimSpace(userPrompt) == "" {
		systemPrompt = ""
		userPrompt = requestText(request)
	}
	body := struct {
		TraceID      string   `json:"traceId"`
		ContainerID  string   `json:"containerId"`
		Model        string   `json:"model"`
		SystemPrompt string   `json:"systemPrompt,omitempty"`
		UserPrompt   string   `json:"userPrompt"`
		Scenario     string   `json:"scenario,omitempty"`
		Skills       []string `json:"skills,omitempty"`
		Tools        []string `json:"tools,omitempty"`
		MemoryMode   string   `json:"memoryMode,omitempty"`
		MaxToolSteps int      `json:"maxToolSteps,omitempty"`
	}{
		TraceID:      request.TraceID,
		ContainerID:  request.GroupID,
		Model:        attempt.ModelID,
		SystemPrompt: systemPrompt,
		UserPrompt:   userPrompt,
		Scenario:     request.Scenario,
		Skills:       request.Skills,
		Tools:        allowedTools,
		MemoryMode:   option.JinxAgent.MemoryMode,
		MaxToolSteps: option.JinxAgent.MaxToolSteps,
	}
	data, err := json.Marshal(body)
	if err != nil {
		return executionOutput{remote: "not_applicable"}, failure("validation", "http_body")
	}
	endpoint := strings.TrimSuffix(option.JinxAgent.BaseURL, "/") + "/v1/execute"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return executionOutput{remote: "not_applicable"}, failure("validation", "http_request")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if option.JinxAgent.AuthTokenEnv != "" {
		if token := strings.TrimSpace(os.Getenv(option.JinxAgent.AuthTokenEnv)); token != "" {
			httpReq.Header.Set("Authorization", "Bearer "+token)
		}
	}
	resp, err := engine.client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return executionOutput{remote: "not_applicable"}, ctx.Err()
		}
		return executionOutput{remote: "not_applicable"}, failure("transport_error", "jinx_agent_http")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return executionOutput{remote: "not_applicable"}, failure("backend_http_error", "jinx_agent_status")
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if err != nil || len(payload) > 4<<20 {
		return executionOutput{remote: "not_applicable"}, failure("invalid_output", "jinx_agent_response")
	}
	var decoded struct {
		Text        string        `json:"text"`
		WebEvidence []WebEvidence `json:"webEvidence"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil || strings.TrimSpace(decoded.Text) == "" {
		return executionOutput{remote: "not_applicable"}, failure("invalid_output", "jinx_agent_json")
	}
	return executionOutput{
		text:        decoded.Text,
		remote:      "not_applicable",
		webEvidence: decoded.WebEvidence,
	}, nil
}
