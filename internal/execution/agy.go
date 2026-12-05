package execution

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	maxAgyLineBytes   = 4 << 20
	maxAgyStderrBytes = 128 << 10
	defaultProbeWait  = 15 * time.Second
)

type agyPromptEnvelope struct {
	Event   string `json:"event"`
	Message struct {
		Content string `json:"content"`
	} `json:"message"`
}

// AgyUsage captures token telemetry reported by agy stream-json events.
type AgyUsage struct {
	InputTokens     int `json:"input_tokens"`
	OutputTokens    int `json:"output_tokens"`
	ThinkingTokens  int `json:"thinking_tokens"`
	CacheReadTokens int `json:"cache_read_tokens"`
	TotalTokens     int `json:"total_tokens"`
}

// AgyProbeResult describes live readiness and models discovered via `agy models`.
type AgyProbeResult struct {
	Ready     bool    `json:"ready"`
	Command   string  `json:"command"`
	Models    []Model `json:"models"`
	Reason    string  `json:"reason,omitempty"`
	LatencyMs int64   `json:"latencyMs"`
}

type agyRawEvent struct {
	Event          string `json:"event"`
	ConversationID string `json:"conversation_id"`
	Init           *struct {
		Model          string   `json:"model"`
		CWD            string   `json:"cwd"`
		Tools          []string `json:"tools"`
		PermissionMode string   `json:"permission_mode"`
	} `json:"init"`
	StepUpdate *agyStepUpdate `json:"step_update"`
	Result     *agyResultBody `json:"result"`
}

type agyStepUpdate struct {
	ConversationID  string       `json:"conversation_id"`
	StepIndex       int          `json:"step_index"`
	State           string       `json:"state"`
	StepType        string       `json:"step_type"`
	TextDelta       string       `json:"text_delta"`
	ToolName        string       `json:"tool_name"`
	Error           string       `json:"error"`
	DurationSeconds float64      `json:"duration_seconds"`
	ToolInfo        *agyToolInfo `json:"tool_info"`
	Usage           *AgyUsage    `json:"usage"`
}

type agyToolInfo struct {
	Name       string         `json:"name"`
	Parameters map[string]any `json:"parameters"`
	Output     any            `json:"output"`
	Result     any            `json:"result"`
	Error      string         `json:"error"`
}

type agyResultBody struct {
	ConversationID  string    `json:"conversation_id"`
	Status          string    `json:"status"`
	Response        string    `json:"response"`
	Error           string    `json:"error"`
	FinishedReason  string    `json:"finished_reason"`
	DurationSeconds float64   `json:"duration_seconds"`
	NumTurns        int       `json:"num_turns"`
	Usage           *AgyUsage `json:"usage"`
}

func buildAgyArgs(options AgyOptions, model string, timeoutSec int) []string {
	args := []string{
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--model", model,
	}
	if timeoutSec > 0 {
		args = append(args, "--print-timeout", strconv.Itoa(timeoutSec)+"s")
	}
	if options.Effort != "" {
		args = append(args, "--effort", options.Effort)
	}
	if options.Agent != "" {
		args = append(args, "--agent", options.Agent)
	}
	if options.Sandbox {
		args = append(args, "--sandbox")
	}
	if options.DisableSlashCommands {
		args = append(args, "--disable-slash-commands")
	}
	if options.SettingsFile != "" {
		args = append(args, "--settings", options.SettingsFile)
	}
	for _, dir := range options.AddDirs {
		args = append(args, "--add-dir", dir)
	}
	return args
}

// buildAgyPrompt builds the user-message content sent to agy.
// When SystemPrompt and UserPrompt are both empty, it preserves requestText(request)
// verbatim for backward compatibility. When SystemPrompt is provided, it keeps
// SystemPrompt and UserPrompt cleanly separated.
func buildAgyPrompt(request Request) string {
	sys := strings.TrimSpace(request.SystemPrompt)
	usr := strings.TrimSpace(request.UserPrompt)
	if sys == "" && usr == "" {
		return requestText(request)
	}
	if sys == "" && len(request.Messages) == 0 {
		return usr
	}
	var b strings.Builder
	if sys != "" {
		b.WriteString("<system_instructions>\n")
		b.WriteString(sys)
		b.WriteString("\n</system_instructions>\n\n")
	}
	if len(request.Messages) > 0 {
		b.WriteString("<conversation_history>\n")
		for _, message := range request.Messages {
			b.WriteString(message.Role)
			b.WriteString(": ")
			b.WriteString(message.Content)
			b.WriteString("\n")
		}
		b.WriteString("</conversation_history>\n\n")
	}
	userBody := usr
	if userBody == "" {
		userBody = strings.TrimSpace(request.Prompt)
	}
	if userBody != "" {
		b.WriteString("<user_message>\n")
		b.WriteString(userBody)
		b.WriteString("\n</user_message>")
	}
	return strings.TrimSpace(b.String())
}

func marshalAgyEnvelope(request Request) ([]byte, error) {
	var envelope agyPromptEnvelope
	envelope.Event = "user"
	envelope.Message.Content = buildAgyPrompt(request)
	line, err := json.Marshal(envelope)
	if err != nil {
		return nil, failure("validation", "agy_prompt")
	}
	return append(line, '\n'), nil
}

var (
	agyURLPattern  = regexp.MustCompile(`https?://[^\s"'<>)\]]+`)
	agyANSIPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
)

type agyTurnParser struct {
	conversationID string
	textDelta      strings.Builder
	usage          AgyUsage
	hasUsage       bool
	evidenceOrder  []int
	evidenceByStep map[int]WebEvidence
	resultCount    int
}

func newAgyTurnParser(initialConvID string) *agyTurnParser {
	return &agyTurnParser{
		conversationID: initialConvID,
		evidenceByStep: map[int]WebEvidence{},
	}
}

func (p *agyTurnParser) feed(line []byte, stderrText string) (done bool, output executionOutput, err error) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return false, executionOutput{}, nil
	}
	var ev agyRawEvent
	if json.Unmarshal(trimmed, &ev) != nil {
		return false, executionOutput{}, nil
	}
	if ev.ConversationID != "" && tokenPattern.MatchString(ev.ConversationID) {
		p.conversationID = ev.ConversationID
	}
	switch ev.Event {
	case "init":
		return false, executionOutput{}, nil
	case "step_update":
		if ev.StepUpdate != nil {
			p.handleStepUpdate(ev.StepUpdate)
		}
		return false, executionOutput{}, nil
	case "result":
		if ev.Result == nil {
			return false, executionOutput{}, nil
		}
		p.resultCount++
		res := ev.Result
		if res.ConversationID != "" && tokenPattern.MatchString(res.ConversationID) {
			p.conversationID = res.ConversationID
		}
		if res.Usage != nil {
			p.usage = *res.Usage
			p.hasUsage = true
		}
		if res.Status != "SUCCESS" || res.Error != "" {
			return true, executionOutput{external: p.conversationID}, classifyAgyError(res.Status, res.Error, res.FinishedReason, stderrText, true)
		}
		convID := res.ConversationID
		if convID == "" {
			convID = p.conversationID
		}
		if !tokenPattern.MatchString(convID) || strings.TrimSpace(res.Response) == "" {
			return true, executionOutput{}, failure("invalid_output", "agy_result")
		}
		return true, executionOutput{
			text:        res.Response,
			external:    convID,
			webEvidence: p.collectEvidence(),
		}, nil
	default:
		return false, executionOutput{}, nil
	}
}

func (p *agyTurnParser) handleStepUpdate(step *agyStepUpdate) {
	if step.ConversationID != "" && tokenPattern.MatchString(step.ConversationID) {
		p.conversationID = step.ConversationID
	}
	if step.StepType == "agent_response" && step.TextDelta != "" {
		p.textDelta.WriteString(step.TextDelta)
	}
	if step.Usage != nil {
		p.usage = *step.Usage
		p.hasUsage = true
	}
	toolName := strings.TrimSpace(step.ToolName)
	if toolName == "" && step.ToolInfo != nil {
		toolName = strings.TrimSpace(step.ToolInfo.Name)
	}
	if toolName == "" {
		return
	}
	canonical := canonicalAgyWebTool(toolName)
	if canonical == "" {
		return
	}
	urls, summary := extractAgyWebToolDetails(step.ToolInfo)
	state := strings.ToUpper(strings.TrimSpace(step.State))
	hasErr := strings.TrimSpace(step.Error) != "" || (step.ToolInfo != nil && strings.TrimSpace(step.ToolInfo.Error) != "")
	ok := (state == "DONE" || state == "COMPLETED" || state == "SUCCESS") && !hasErr

	existing, exists := p.evidenceByStep[step.StepIndex]
	if !exists {
		p.evidenceOrder = append(p.evidenceOrder, step.StepIndex)
		existing = WebEvidence{
			Tool:      canonical,
			CheckedAt: time.Now().UTC().Format(time.RFC3339),
		}
	}
	if len(urls) > 0 {
		existing.URLs = mergeUniqueStrings(existing.URLs, urls)
	}
	if summary != "" {
		existing.Text = summary
	}
	if state != "" {
		existing.OK = ok
		existing.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	}
	p.evidenceByStep[step.StepIndex] = existing
}

func (p *agyTurnParser) collectEvidence() []WebEvidence {
	if len(p.evidenceOrder) == 0 {
		return nil
	}
	out := make([]WebEvidence, 0, len(p.evidenceOrder))
	for _, idx := range p.evidenceOrder {
		out = append(out, p.evidenceByStep[idx])
	}
	return out
}

func canonicalAgyWebTool(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "search_web", "web_search":
		return "web_search"
	case "read_url_content", "web_fetch", "open_browser_url", "read_browser_page":
		return "web_fetch"
	default:
		return ""
	}
}

func extractAgyWebToolDetails(info *agyToolInfo) ([]string, string) {
	if info == nil {
		return nil, ""
	}
	var urls []string
	var parts []string
	if info.Parameters != nil {
		for _, key := range []string{"url", "Url", "URL", "href"} {
			if raw, ok := info.Parameters[key].(string); ok && strings.TrimSpace(raw) != "" {
				urls = mergeUniqueStrings(urls, extractURLs(raw))
				if len(urls) == 0 {
					urls = mergeUniqueStrings(urls, []string{strings.TrimSpace(raw)})
				}
			}
		}
		if rawList, ok := info.Parameters["urls"].([]any); ok {
			for _, item := range rawList {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					urls = mergeUniqueStrings(urls, []string{strings.TrimSpace(s)})
				}
			}
		}
		if query, ok := info.Parameters["query"].(string); ok && strings.TrimSpace(query) != "" {
			parts = append(parts, "query="+strings.TrimSpace(query))
		}
		if domain, ok := info.Parameters["domain"].(string); ok && strings.TrimSpace(domain) != "" {
			parts = append(parts, "domain="+strings.TrimSpace(domain))
		}
	}
	for _, extra := range []any{info.Output, info.Result} {
		if s, ok := extra.(string); ok && s != "" {
			urls = mergeUniqueStrings(urls, extractURLs(s))
		}
	}
	summary := strings.Join(parts, "; ")
	if summary == "" && len(urls) > 0 {
		summary = urls[0]
	}
	if len(summary) > 512 {
		summary = summary[:512]
	}
	return urls, summary
}

func extractURLs(text string) []string {
	matches := agyURLPattern.FindAllString(text, 8)
	if len(matches) == 0 {
		return nil
	}
	var out []string
	for _, m := range matches {
		m = strings.TrimRight(m, ".,;:")
		if m != "" {
			out = mergeUniqueStrings(out, []string{m})
		}
	}
	return out
}

func mergeUniqueStrings(existing, additions []string) []string {
	seen := make(map[string]bool, len(existing))
	for _, item := range existing {
		seen[item] = true
	}
	for _, item := range additions {
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		existing = append(existing, item)
	}
	return existing
}

func classifyAgyError(status, errText, finishedReason, stderrText string, fromResult bool) error {
	combined := strings.ToLower(strings.Join([]string{status, errText, finishedReason, stderrText}, "\n"))
	switch {
	case containsAny(combined, "quota", "rate limit", "rate_limit", "resource_exhausted", "too many requests", "usage limit", "status 429", "http 429"):
		return failure("quota_exceeded", "agy_quota")
	case containsAny(combined, "unauthenticated", "unauthorized", "not logged in", "login required", "auth expired", "token expired", "invalid credentials", "authentication failed", "re-authenticate", "status 401", "status 403", "agy login"):
		return failure("auth_expired", "agy_auth")
	case containsAny(combined, "timeout", "timed out", "deadline exceeded", "print_timeout", "print-timeout"):
		return failure("timeout", "agy_timeout")
	case containsAny(combined, "canceled", "cancelled", "aborted", "interrupted"):
		return failure("canceled", "agy_canceled")
	case fromResult:
		return failure("invalid_output", "agy_result")
	default:
		return failure("backend_failed", "agy_command")
	}
}

func containsAny(haystack string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(haystack, needle) {
			return true
		}
	}
	return false
}

func (engine *Engine) runAgy(ctx context.Context, backendID string, options AgyOptions, model string, timeoutSec int, request Request, boundary func(func() error) error) (executionOutput, error) {
	if !options.DisableWarmPool && strings.TrimSpace(request.GroupID) != "" && engine != nil && engine.agyPool != nil {
		return engine.agyPool.execute(ctx, backendID, options, model, timeoutSec, request, boundary)
	}
	return runAgyOneShot(ctx, options, model, timeoutSec, request, boundary)
}

func runAgyOneShot(ctx context.Context, options AgyOptions, model string, timeoutSec int, request Request, boundary func(func() error) error) (executionOutput, error) {
	stdinLine, err := marshalAgyEnvelope(request)
	if err != nil {
		return executionOutput{}, err
	}
	args := buildAgyArgs(options, model, timeoutSec)
	command := exec.CommandContext(ctx, options.Command, args...)
	command.Dir = options.Dir
	command.Env = append(os.Environ(), options.Env...)
	command.Stdin = bytes.NewReader(stdinLine)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		if command.Process != nil {
			return syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	command.WaitDelay = 2 * time.Second

	stdoutPipe, err := command.StdoutPipe()
	if err != nil {
		return executionOutput{remote: "not_applicable"}, failure("backend_failed", "agy_pipe")
	}
	stderr := &limitedOutput{limit: maxAgyStderrBytes}
	command.Stderr = stderr

	output := executionOutput{remote: "not_applicable"}
	if err := boundary(func() error {
		if err := command.Start(); err != nil {
			return failure("backend_failed", "agy_start")
		}
		output.remote = "unknown"
		return nil
	}); err != nil {
		return output, err
	}

	parser := newAgyTurnParser("")
	reader := bufio.NewReaderSize(stdoutPipe, 8192)
	var finalOutput executionOutput
	var resultErr error
	gotResult := false

	for {
		line, readErr := readLimitedLine(reader, maxAgyLineBytes)
		if len(line) > 0 {
			done, parsed, parseErr := parser.feed(line, "")
			if done {
				gotResult = true
				finalOutput = parsed
				resultErr = parseErr
				if parseErr != nil {
					break
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			_ = command.Wait()
			if ctx.Err() != nil {
				return output, ctx.Err()
			}
			return output, readErr
		}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(reader, maxAgyLineBytes))
	waitErr := command.Wait()
	if ctx.Err() != nil {
		return output, ctx.Err()
	}
	stderrText := stderr.String()
	if gotResult {
		if resultErr != nil {
			// Re-classify using full stderr if the result error was generic.
			if Code(resultErr) == "invalid_output" && stderrText != "" {
				if reclassified := classifyAgyError("", "", "", stderrText, true); Code(reclassified) != "invalid_output" {
					return output, reclassified
				}
			}
			return output, resultErr
		}
		if parser.resultCount != 1 {
			return output, failure("invalid_output", "agy_result_count")
		}
		if waitErr != nil {
			return output, classifyAgyError("", "", "", stderrText, false)
		}
		finalOutput.remote = output.remote
		return finalOutput, nil
	}
	if waitErr != nil {
		return output, classifyAgyError("", "", "", stderrText, false)
	}
	return output, failure("invalid_output", "agy_result_count")
}

func readLimitedLine(reader *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		if len(line)+len(chunk) > limit {
			return nil, failure("too_large", "command_output")
		}
		line = append(line, chunk...)
		if err == nil {
			return line, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return line, err
	}
}

// ProbeAgy checks local agy binary availability, login readiness, and live model catalog via `agy models`.
func ProbeAgy(ctx context.Context, options AgyOptions) (AgyProbeResult, error) {
	started := time.Now()
	result := AgyProbeResult{Command: options.Command}
	if !filepath.IsAbs(options.Command) {
		result.Reason = "invalid_command"
		return result, failure("validation", "agy_command")
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultProbeWait)
		defer cancel()
	}

	command := exec.CommandContext(ctx, options.Command, "models")
	command.Dir = options.Dir
	command.Env = append(os.Environ(), options.Env...)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		if command.Process != nil {
			return syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	command.WaitDelay = 2 * time.Second
	stdout := &limitedOutput{limit: 512 << 10}
	stderr := &limitedOutput{limit: 64 << 10}
	command.Stdout, command.Stderr = stdout, stderr

	if err := command.Start(); err != nil {
		result.LatencyMs = time.Since(started).Milliseconds()
		result.Reason = "binary_unavailable"
		return result, failure("unavailable", "agy_binary")
	}
	waitErr := command.Wait()
	result.LatencyMs = time.Since(started).Milliseconds()
	if ctx.Err() != nil {
		result.Reason = Code(ctx.Err())
		return result, ctx.Err()
	}
	if waitErr != nil {
		err := classifyAgyError("", "", "", stderr.String(), false)
		result.Reason = Code(err)
		return result, err
	}
	models := parseAgyModelsOutput(stdout.String())
	if len(models) == 0 {
		result.Reason = "no_models"
		return result, failure("unavailable", "agy_models_empty")
	}
	result.Ready = true
	result.Models = models
	return result, nil
}

func parseAgyModelsOutput(raw string) []Model {
	clean := agyANSIPattern.ReplaceAllString(raw, "")
	seen := map[string]bool{}
	var models []Model
	for _, rawLine := range strings.Split(clean, "\n") {
		// Handle carriage-return spinner fragments by taking the last segment after '\r'.
		if idx := strings.LastIndexByte(rawLine, '\r'); idx >= 0 {
			rawLine = rawLine[idx+1:]
		}
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(strings.ToLower(line), "fetching ") {
			continue
		}
		var id, label string
		if tabIdx := strings.IndexByte(line, '\t'); tabIdx > 0 {
			id = strings.TrimSpace(line[:tabIdx])
			label = strings.TrimSpace(line[tabIdx+1:])
		} else {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			id = fields[0]
			label = strings.TrimSpace(strings.TrimPrefix(line, id))
		}
		if !modelPattern.MatchString(id) || label == "" || seen[id] {
			continue
		}
		seen[id] = true
		models = append(models, Model{ID: id, Label: label})
	}
	return models
}
