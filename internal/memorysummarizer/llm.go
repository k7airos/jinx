package memorysummarizer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const maxLLMResponseBytes = 4 << 20

// LLMRequest represents a single stateless completion call (no tools, no server-side memory).
type LLMRequest struct {
	TraceID      string
	ContainerID  string
	SystemPrompt string
	UserPrompt   string
	Temperature  float64
	MaxTokens    int
}

// LLMClient abstracts LLM calls for both production HTTP providers and unit tests.
type LLMClient interface {
	Complete(ctx context.Context, req LLMRequest) (string, error)
}

// HTTPClient calls either jinx-agent (/v1/execute) or an OpenAI-compatible (/v1/chat/completions) endpoint.
type HTTPClient struct {
	cfg        LLMConfig
	httpClient *http.Client
	sleepFn    func(ctx context.Context, d time.Duration) error
}

// NewHTTPClient creates an HTTP-backed LLMClient from LLMConfig.
func NewHTTPClient(cfg LLMConfig) *HTTPClient {
	timeout := time.Duration(cfg.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = DefaultTimeoutSec * time.Second
	}
	return &HTTPClient{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: timeout,
		},
		sleepFn: sleepWithContext,
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type retryableError struct {
	err error
}

func (e retryableError) Error() string { return e.err.Error() }
func (e retryableError) Unwrap() error { return e.err }

// Complete invokes the configured provider with exponential backoff retries on transient failures.
func (c *HTTPClient) Complete(ctx context.Context, req LLMRequest) (string, error) {
	maxRetries := DefaultMaxRetries
	if c.cfg.MaxRetries != nil {
		maxRetries = *c.cfg.MaxRetries
	}
	baseDelay := time.Duration(c.cfg.RetryBaseDelayMs) * time.Millisecond
	if baseDelay <= 0 {
		baseDelay = DefaultRetryBaseDelayMs * time.Millisecond
	}

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var (
			text string
			err  error
		)
		switch c.cfg.Provider {
		case "jinx_agent":
			text, err = c.callJinxAgent(ctx, req)
		case "openai":
			text, err = c.callOpenAI(ctx, req)
		default:
			return "", fmt.Errorf("unsupported llm provider %q", c.cfg.Provider)
		}
		if err == nil {
			return text, nil
		}
		lastErr = err

		var re retryableError
		if !errors.As(err, &re) || attempt == maxRetries {
			return "", err
		}
		delay := baseDelay << attempt
		if err := c.sleepFn(ctx, delay); err != nil {
			return "", err
		}
	}
	return "", lastErr
}

func (c *HTTPClient) authHeader() string {
	envName := strings.TrimSpace(c.cfg.AuthTokenEnv)
	if envName == "" {
		return ""
	}
	token := strings.TrimSpace(os.Getenv(envName))
	if token == "" {
		return ""
	}
	return "Bearer " + token
}

func (c *HTTPClient) callJinxAgent(ctx context.Context, req LLMRequest) (string, error) {
	traceID := strings.TrimSpace(req.TraceID)
	if traceID == "" {
		traceID = fmt.Sprintf("memsum-%d", time.Now().UnixNano())
	}
	// Strictly matches jinx-agent/internal/runtime.ExecuteRequest (DisallowUnknownFields).
	payload := struct {
		TraceID      string   `json:"traceId"`
		ContainerID  string   `json:"containerId"`
		Model        string   `json:"model"`
		SystemPrompt string   `json:"systemPrompt,omitempty"`
		UserPrompt   string   `json:"userPrompt"`
		Tools        []string `json:"tools"`
		MemoryMode   string   `json:"memoryMode"`
	}{
		TraceID:      traceID,
		ContainerID:  req.ContainerID,
		Model:        c.cfg.Model,
		SystemPrompt: req.SystemPrompt,
		UserPrompt:   req.UserPrompt,
		Tools:        []string{},
		MemoryMode:   "none",
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal jinx_agent request: %w", err)
	}
	endpoint := strings.TrimRight(c.cfg.BaseURL, "/") + "/v1/execute"
	raw, err := c.doJSONPost(ctx, endpoint, body)
	if err != nil {
		return "", err
	}
	var resp struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", fmt.Errorf("decode jinx_agent response: %w", err)
	}
	text := strings.TrimSpace(resp.Text)
	if text == "" {
		return "", errors.New("jinx_agent returned empty text")
	}
	return text, nil
}

func (c *HTTPClient) callOpenAI(ctx context.Context, req LLMRequest) (string, error) {
	temp := req.Temperature
	if temp == 0 && c.cfg.Temperature != nil {
		temp = *c.cfg.Temperature
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = c.cfg.MaxTokens
	}
	type msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	msgs := make([]msg, 0, 2)
	if strings.TrimSpace(req.SystemPrompt) != "" {
		msgs = append(msgs, msg{Role: "system", Content: req.SystemPrompt})
	}
	msgs = append(msgs, msg{Role: "user", Content: req.UserPrompt})

	payload := struct {
		Model       string  `json:"model"`
		Temperature float64 `json:"temperature"`
		MaxTokens   int     `json:"max_tokens"`
		Messages    []msg   `json:"messages"`
	}{
		Model:       c.cfg.Model,
		Temperature: temp,
		MaxTokens:   maxTokens,
		Messages:    msgs,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal openai request: %w", err)
	}
	endpoint := openAIChatEndpoint(c.cfg.BaseURL)
	raw, err := c.doJSONPost(ctx, endpoint, body)
	if err != nil {
		return "", err
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", fmt.Errorf("decode openai response: %w", err)
	}
	if len(resp.Choices) == 0 || strings.TrimSpace(resp.Choices[0].Message.Content) == "" {
		return "", errors.New("openai returned empty choices")
	}
	return strings.TrimSpace(resp.Choices[0].Message.Content), nil
}

func openAIChatEndpoint(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	switch {
	case strings.HasSuffix(trimmed, "/chat/completions"):
		return trimmed
	case strings.HasSuffix(trimmed, "/v1"):
		return trimmed + "/chat/completions"
	default:
		return trimmed + "/v1/chat/completions"
	}
}

func (c *HTTPClient) doJSONPost(ctx context.Context, endpoint string, body []byte) ([]byte, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build http request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if auth := c.authHeader(); auth != "" {
		httpReq.Header.Set("Authorization", auth)
	}
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, retryableError{err: fmt.Errorf("http transport error: %w", err)}
	}
	defer resp.Body.Close()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxLLMResponseBytes+1))
	if readErr != nil {
		return nil, retryableError{err: fmt.Errorf("read http response: %w", readErr)}
	}
	if len(raw) > maxLLMResponseBytes {
		return nil, errors.New("llm response exceeds size limit")
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, retryableError{err: fmt.Errorf("llm http %d", resp.StatusCode)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("llm http %d", resp.StatusCode)
	}
	return raw, nil
}

// ExtractJSONObject strips optional markdown code fences and extracts the top-level JSON object.
func ExtractJSONObject(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			s = s[nl+1:]
		}
		if idx := strings.LastIndex(s, "```"); idx >= 0 {
			s = s[:idx]
		}
		s = strings.TrimSpace(s)
	}
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end <= start {
		return nil, errors.New("no JSON object found in LLM response")
	}
	candidate := []byte(s[start : end+1])
	if !json.Valid(candidate) {
		return nil, errors.New("invalid JSON object in LLM response")
	}
	return candidate, nil
}
