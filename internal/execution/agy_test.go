package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// writeWarmAgyStub writes a persistent stream-json mock agy script that stays alive across turns,
// echoes PID & turn number in its response and conversation_id, and supports optional test directives
// inside the prompt (e.g. "CRASH_NOW", "SLEEP_LONG", "EMIT_WEB_TOOLS", "QUOTA_ERR", "AUTH_ERR").
func writeWarmAgyStub(t *testing.T, dir string) string {
	t.Helper()
	scriptPath := filepath.Join(dir, "warm-agy-stub")
	script := `#!/bin/sh
PID=$$
TURN=0
CONV="conv-pid-${PID}"
if [ "$1" = "models" ]; then
  printf 'Fetching available models...\n' >&2
  printf '\r⠋ Fetching available models...\rgemini-4-hydrogen-low\tGemini 4 Hydrogen (Low)\n'
  printf 'gemini-4-neon-low\tGemini 4 Neon (Low)\n'
  exit 0
fi
while IFS= read -r line; do
  TURN=$((TURN + 1))
  if [ "$TURN" -eq 1 ]; then
    printf '{"event":"init","conversation_id":"%s","init":{"model":"gemini-4-hydrogen-low","cwd":"%s","tools":["search_web","read_url_content"]}}\n' "$CONV" "$PWD"
  fi
  case "$line" in
    *CRASH_NOW*)
      printf 'PRIVATE_SECRET_CRASH_DETAIL\n' >&2
      exit 1
      ;;
    *SLEEP_LONG*)
      sleep 30
      exit 0
      ;;
    *QUOTA_ERR*)
      printf '{"event":"result","result":{"conversation_id":"%s","status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: PRIVATE_QUOTA_SECRET quota exceeded"}}\n' "$CONV"
      continue
      ;;
    *AUTH_ERR*)
      printf '{"event":"result","result":{"conversation_id":"%s","status":"ERROR","response":"","error":"UNAUTHENTICATED: PRIVATE_TOKEN_SECRET login required"}}\n' "$CONV"
      continue
      ;;
    *EMIT_WEB_TOOLS*)
      printf '{"event":"step_update","step_update":{"conversation_id":"%s","step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"search_web","tool_info":{"name":"search_web","parameters":{"query":"golang 1.27 release"}}}}\n' "$CONV"
      printf '{"event":"step_update","step_update":{"conversation_id":"%s","step_index":1,"state":"DONE","step_type":"tool","tool_name":"search_web","duration_seconds":0.4,"tool_info":{"name":"search_web","parameters":{"query":"golang 1.27 release"},"output":"see https://go.dev/doc/devel/release"}}}\n' "$CONV"
      printf '{"event":"step_update","step_update":{"conversation_id":"%s","step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"read_url_content","tool_info":{"name":"read_url_content","parameters":{"url":"https://go.dev/doc/devel/release"}}}}\n' "$CONV"
      printf '{"event":"step_update","step_update":{"conversation_id":"%s","step_index":2,"state":"DONE","step_type":"tool","tool_name":"read_url_content","duration_seconds":0.2,"tool_info":{"name":"read_url_content","parameters":{"url":"https://go.dev/doc/devel/release"}}}}\n' "$CONV"
      printf '{"event":"step_update","step_update":{"conversation_id":"%s","step_index":3,"state":"DONE","step_type":"agent_response","text_delta":"web answer","usage":{"input_tokens":100,"output_tokens":12,"cache_read_tokens":50,"total_tokens":112}}}\n' "$CONV"
      printf '{"event":"result","result":{"conversation_id":"%s","status":"SUCCESS","response":"web answer pid=%s turn=%s","num_turns":%s,"usage":{"input_tokens":100,"output_tokens":12,"cache_read_tokens":50,"total_tokens":112}}}\n' "$CONV" "$PID" "$TURN" "$TURN"
      continue
      ;;
    *ECHO_STDIN*)
      printf '%s\n' "$line" > "${STUB_CAPTURE_FILE:-/dev/null}"
      ;;
  esac
  printf '{"event":"step_update","step_update":{"conversation_id":"%s","step_index":%s,"state":"DONE","step_type":"agent_response","text_delta":"pid=%s turn=%s","usage":{"input_tokens":10,"output_tokens":5,"cache_read_tokens":0,"total_tokens":15}}}\n' "$CONV" "$TURN" "$PID" "$TURN"
  printf '{"event":"result","result":{"conversation_id":"%s","status":"SUCCESS","response":"pid=%s turn=%s","num_turns":%s}}\n' "$CONV" "$PID" "$TURN" "$TURN"
done
`
	if err := os.WriteFile(scriptPath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return scriptPath
}

func agyMultiGroupConfig(backendID, modelID string, timeoutSec int, groupIDs ...string) Config {
	capabilities := map[Capability]bool{}
	for _, capability := range Capabilities() {
		capabilities[capability] = capability == TextGeneration || capability == AutoTextDelivery
	}
	groups := map[string]Group{}
	for _, gid := range groupIDs {
		groups[gid] = Group{
			RouteID:  "route-" + gid,
			PolicyID: "policy",
			Primary: RouteAttempt{
				BackendID:  backendID,
				ModelID:    modelID,
				TimeoutSec: timeoutSec,
				Session:    SessionPolicy{Mode: "independent_run"},
			},
			Fallbacks: []RouteAttempt{},
		}
	}
	return Config{
		SchemaVersion: SchemaVersion,
		Groups:        groups,
		Profiles:      map[string]string{},
		Policies: map[string]Policy{
			"policy": {Capabilities: capabilities, NoTools: false, AllowSoft: true},
		},
	}
}

func parseStubPID(t *testing.T, reply string) int {
	t.Helper()
	for _, field := range strings.Fields(reply) {
		if strings.HasPrefix(field, "pid=") {
			pid, err := strconv.Atoi(strings.TrimPrefix(field, "pid="))
			if err != nil {
				t.Fatalf("bad pid in %q: %v", reply, err)
			}
			return pid
		}
	}
	t.Fatalf("pid not found in reply %q", reply)
	return 0
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func waitProcessDead(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("process %d still alive after %v", pid, timeout)
}

func TestAgyWarmPoolMultiTurnReuseAndCrossGroupIsolation(t *testing.T) {
	dir := t.TempDir()
	stub := writeWarmAgyStub(t, dir)
	engine := openTest(t, BackendOptions{
		ID:     "agy",
		Kind:   AgyCLI,
		Models: []Model{{ID: "gemini-4-hydrogen-low", Label: "Hydrogen Low"}},
		Agy:    AgyOptions{Command: stub, Dir: dir, Sandbox: true},
	})
	defer func() { _ = engine.Close() }()
	publish(t, engine, agyMultiGroupConfig("agy", "gemini-4-hydrogen-low", 10, "group-a", "group-b"), "init")

	r1, err := engine.Execute(context.Background(), Request{TraceID: "t1", GroupID: "group-a", Prompt: "hello 1"})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := engine.Execute(context.Background(), Request{TraceID: "t2", GroupID: "group-a", Prompt: "hello 2"})
	if err != nil {
		t.Fatal(err)
	}
	pidA1 := parseStubPID(t, r1.Text)
	pidA2 := parseStubPID(t, r2.Text)
	if pidA1 != pidA2 {
		t.Fatalf("expected warm reuse for same group, got pid1=%d pid2=%d (%q vs %q)", pidA1, pidA2, r1.Text, r2.Text)
	}
	if !strings.Contains(r1.Text, "turn=1") || !strings.Contains(r2.Text, "turn=2") {
		t.Fatalf("expected turn counters 1 and 2, got %q and %q", r1.Text, r2.Text)
	}
	if r1.Attempts[0].ExternalID != r2.Attempts[0].ExternalID {
		t.Fatalf("expected same conversation_id across warm turns, got %q vs %q", r1.Attempts[0].ExternalID, r2.Attempts[0].ExternalID)
	}

	// Group B MUST get a completely isolated worker PID.
	rB, err := engine.Execute(context.Background(), Request{TraceID: "tb1", GroupID: "group-b", Prompt: "hello b"})
	if err != nil {
		t.Fatal(err)
	}
	pidB := parseStubPID(t, rB.Text)
	if pidB == pidA1 {
		t.Fatalf("cross-group isolation violated: group-a and group-b shared PID %d", pidB)
	}

	// Engine.Close() MUST terminate all warm workers with zero leaks.
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	waitProcessDead(t, pidA1, 2*time.Second)
	waitProcessDead(t, pidB, 2*time.Second)
}

func TestAgyDisableWarmPoolUsesFreshOneShotProcesses(t *testing.T) {
	dir := t.TempDir()
	stub := writeWarmAgyStub(t, dir)
	engine := openTest(t, BackendOptions{
		ID:     "agy",
		Kind:   AgyCLI,
		Models: []Model{{ID: "gemini-4-hydrogen-low", Label: "Hydrogen Low"}},
		Agy:    AgyOptions{Command: stub, Dir: dir, Sandbox: true, DisableWarmPool: true},
	})
	defer func() { _ = engine.Close() }()
	publish(t, engine, agyMultiGroupConfig("agy", "gemini-4-hydrogen-low", 10, "group-a"), "init")

	r1, err := engine.Execute(context.Background(), Request{TraceID: "os1", GroupID: "group-a", Prompt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := engine.Execute(context.Background(), Request{TraceID: "os2", GroupID: "group-a", Prompt: "two"})
	if err != nil {
		t.Fatal(err)
	}
	pid1, pid2 := parseStubPID(t, r1.Text), parseStubPID(t, r2.Text)
	if pid1 == pid2 || !strings.Contains(r2.Text, "turn=1") {
		t.Fatalf("expected fresh one-shot process per turn, got %q and %q", r1.Text, r2.Text)
	}
	waitProcessDead(t, pid1, 2*time.Second)
	waitProcessDead(t, pid2, 2*time.Second)
}

func TestAgyWarmPoolMaxTurnsRotation(t *testing.T) {
	dir := t.TempDir()
	stub := writeWarmAgyStub(t, dir)
	engine := openTest(t, BackendOptions{
		ID:     "agy",
		Kind:   AgyCLI,
		Models: []Model{{ID: "gemini-4-hydrogen-low", Label: "Hydrogen Low"}},
		Agy:    AgyOptions{Command: stub, Dir: dir, Sandbox: true, MaxTurns: 2},
	})
	defer func() { _ = engine.Close() }()
	publish(t, engine, agyMultiGroupConfig("agy", "gemini-4-hydrogen-low", 10, "group-a"), "init")

	r1, err := engine.Execute(context.Background(), Request{TraceID: "rot1", GroupID: "group-a", Prompt: "1"})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := engine.Execute(context.Background(), Request{TraceID: "rot2", GroupID: "group-a", Prompt: "2"})
	if err != nil {
		t.Fatal(err)
	}
	pid1 := parseStubPID(t, r1.Text)
	pid2 := parseStubPID(t, r2.Text)
	if pid1 != pid2 {
		t.Fatalf("expected turns 1-2 on same worker, got %d vs %d", pid1, pid2)
	}
	// After hitting maxTurns=2, pid1 should be retired cleanly.
	waitProcessDead(t, pid1, 2*time.Second)

	r3, err := engine.Execute(context.Background(), Request{TraceID: "rot3", GroupID: "group-a", Prompt: "3"})
	if err != nil {
		t.Fatal(err)
	}
	pid3 := parseStubPID(t, r3.Text)
	if pid3 == pid1 || !strings.Contains(r3.Text, "turn=1") {
		t.Fatalf("expected fresh rotated worker on turn 3, got pid=%d text=%q", pid3, r3.Text)
	}
}

func TestAgyWarmPoolIdleEviction(t *testing.T) {
	dir := t.TempDir()
	stub := writeWarmAgyStub(t, dir)
	engine := openTest(t, BackendOptions{
		ID:     "agy",
		Kind:   AgyCLI,
		Models: []Model{{ID: "gemini-4-hydrogen-low", Label: "Hydrogen Low"}},
		Agy:    AgyOptions{Command: stub, Dir: dir, Sandbox: true, IdleTTLSec: 1},
	})
	defer func() { _ = engine.Close() }()
	publish(t, engine, agyMultiGroupConfig("agy", "gemini-4-hydrogen-low", 10, "group-a"), "init")

	var mu sync.Mutex
	fakeNow := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	engine.agyPool.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return fakeNow
	}

	r1, err := engine.Execute(context.Background(), Request{TraceID: "idle1", GroupID: "group-a", Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	pid1 := parseStubPID(t, r1.Text)

	// Advance clock past idleTTL (1s) and trigger sweep.
	mu.Lock()
	fakeNow = fakeNow.Add(2 * time.Second)
	mu.Unlock()
	engine.agyPool.evictExpired()
	waitProcessDead(t, pid1, 2*time.Second)

	r2, err := engine.Execute(context.Background(), Request{TraceID: "idle2", GroupID: "group-a", Prompt: "hi again"})
	if err != nil {
		t.Fatal(err)
	}
	pid2 := parseStubPID(t, r2.Text)
	if pid2 == pid1 {
		t.Fatalf("expected new worker after idle eviction, got same pid %d", pid2)
	}
}

func TestAgyWarmPoolLRUEvictionAtMaxWorkers(t *testing.T) {
	dir := t.TempDir()
	stub := writeWarmAgyStub(t, dir)
	engine := openTest(t, BackendOptions{
		ID:     "agy",
		Kind:   AgyCLI,
		Models: []Model{{ID: "gemini-4-hydrogen-low", Label: "Hydrogen Low"}},
		Agy:    AgyOptions{Command: stub, Dir: dir, Sandbox: true, MaxWorkers: 2},
	})
	defer func() { _ = engine.Close() }()
	publish(t, engine, agyMultiGroupConfig("agy", "gemini-4-hydrogen-low", 10, "g1", "g2", "g3"), "init")

	r1, err := engine.Execute(context.Background(), Request{TraceID: "lru1", GroupID: "g1", Prompt: "a"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	r2, err := engine.Execute(context.Background(), Request{TraceID: "lru2", GroupID: "g2", Prompt: "b"})
	if err != nil {
		t.Fatal(err)
	}
	pid1, pid2 := parseStubPID(t, r1.Text), parseStubPID(t, r2.Text)

	// Adding g3 should evict g1 (oldest LRU) while keeping g2 alive.
	time.Sleep(5 * time.Millisecond)
	r3, err := engine.Execute(context.Background(), Request{TraceID: "lru3", GroupID: "g3", Prompt: "c"})
	if err != nil {
		t.Fatal(err)
	}
	pid3 := parseStubPID(t, r3.Text)
	waitProcessDead(t, pid1, 2*time.Second)

	if len(engine.agyPool.snapshotWorkers()) != 2 {
		t.Fatalf("expected 2 live warm workers, got %d", len(engine.agyPool.snapshotWorkers()))
	}
	if !processAlive(pid2) || !processAlive(pid3) {
		t.Fatalf("expected g2 (%d) and g3 (%d) to remain warm", pid2, pid3)
	}
}

func TestAgyWarmPoolCrashRecoveryAndUncertainSemantics(t *testing.T) {
	dir := t.TempDir()
	stub := writeWarmAgyStub(t, dir)
	engine := openTest(t, BackendOptions{
		ID:     "agy",
		Kind:   AgyCLI,
		Models: []Model{{ID: "gemini-4-hydrogen-low", Label: "Hydrogen Low"}},
		Agy:    AgyOptions{Command: stub, Dir: dir, Sandbox: true},
	})
	defer func() { _ = engine.Close() }()
	publish(t, engine, agyMultiGroupConfig("agy", "gemini-4-hydrogen-low", 10, "group-a"), "init")

	// Turn 1: healthy warm worker.
	r1, err := engine.Execute(context.Background(), Request{TraceID: "cr1", GroupID: "group-a", Prompt: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	pid1 := parseStubPID(t, r1.Text)

	// Case A: worker dies externally while idle -> next turn transparently recovers with fresh worker!
	_ = syscall.Kill(-pid1, syscall.SIGKILL)
	waitProcessDead(t, pid1, 2*time.Second)

	r2, err := engine.Execute(context.Background(), Request{TraceID: "cr2", GroupID: "group-a", Prompt: "recover"})
	if err != nil {
		t.Fatalf("expected transparent recovery after idle crash, got %v", err)
	}
	pid2 := parseStubPID(t, r2.Text)
	if pid2 == pid1 {
		t.Fatalf("expected fresh worker after idle crash, got %d", pid2)
	}

	// Case B: mid-turn crash after stdin written -> returns execution_uncertain without leaking stderr,
	// evicts broken worker, and subsequent turn succeeds cleanly.
	r3, err := engine.Execute(context.Background(), Request{TraceID: "cr3", GroupID: "group-a", Prompt: "CRASH_NOW"})
	if Code(err) != "execution_uncertain" {
		t.Fatalf("expected execution_uncertain on mid-turn crash, got %v (%+v)", err, r3)
	}
	if strings.Contains(fmt.Sprint(r3, err), "PRIVATE_SECRET") {
		t.Fatalf("leaked private stderr: %v %+v", err, r3)
	}
	waitProcessDead(t, pid2, 2*time.Second)

	r4, err := engine.Execute(context.Background(), Request{TraceID: "cr4", GroupID: "group-a", Prompt: "after crash"})
	if err != nil {
		t.Fatalf("expected clean recovery after mid-turn crash, got %v", err)
	}
	pid4 := parseStubPID(t, r4.Text)
	if pid4 == pid2 {
		t.Fatalf("expected fresh worker after mid-turn crash eviction, got %d", pid4)
	}
}

func TestAgyNDJSONParsingWebEvidenceAndStructuredErrors(t *testing.T) {
	dir := t.TempDir()
	stub := writeWarmAgyStub(t, dir)
	engine := openTest(t, BackendOptions{
		ID:     "agy",
		Kind:   AgyCLI,
		Models: []Model{{ID: "gemini-4-hydrogen-low", Label: "Hydrogen Low"}},
		Agy:    AgyOptions{Command: stub, Dir: dir, Sandbox: true},
	})
	defer func() { _ = engine.Close() }()
	publish(t, engine, agyMultiGroupConfig("agy", "gemini-4-hydrogen-low", 10, "group-a"), "init")

	// Web search + fetch tool_info extraction & step_index deduplication.
	res, err := engine.Execute(context.Background(), Request{TraceID: "web1", GroupID: "group-a", Prompt: "EMIT_WEB_TOOLS"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.WebEvidence) != 2 {
		t.Fatalf("expected 2 deduplicated web evidence entries, got %+v", res.WebEvidence)
	}
	if res.WebEvidence[0].Tool != "web_search" || !res.WebEvidence[0].OK || !strings.Contains(res.WebEvidence[0].Text, "golang 1.27 release") ||
		len(res.WebEvidence[0].URLs) != 1 || res.WebEvidence[0].URLs[0] != "https://go.dev/doc/devel/release" {
		t.Fatalf("unexpected web_search evidence: %+v", res.WebEvidence[0])
	}
	if res.WebEvidence[1].Tool != "web_fetch" || !res.WebEvidence[1].OK ||
		len(res.WebEvidence[1].URLs) != 1 || res.WebEvidence[1].URLs[0] != "https://go.dev/doc/devel/release" {
		t.Fatalf("unexpected web_fetch evidence: %+v", res.WebEvidence[1])
	}

	// Structured error classification without leaking secret error messages.
	for _, tc := range []struct {
		prompt         string
		expectedReason string
	}{
		{"QUOTA_ERR", "quota_exceeded"},
		{"AUTH_ERR", "auth_expired"},
	} {
		out, err := engine.Execute(context.Background(), Request{TraceID: "err-" + tc.expectedReason, GroupID: "group-a", Prompt: tc.prompt})
		if Code(err) != "execution_uncertain" {
			t.Fatalf("%s: expected execution_uncertain, got %v", tc.prompt, err)
		}
		if len(out.Attempts) != 1 || out.Attempts[0].Reason != tc.expectedReason {
			t.Fatalf("%s: expected attempt reason %q, got %+v", tc.prompt, tc.expectedReason, out.Attempts)
		}
		if strings.Contains(fmt.Sprint(out, err), "PRIVATE_") {
			t.Fatalf("%s: leaked private error text: %v %+v", tc.prompt, err, out)
		}
	}
}

func TestAgyCancelAndTimeoutKillProcessGroup(t *testing.T) {
	dir := t.TempDir()
	stub := writeWarmAgyStub(t, dir)
	engine := openTest(t, BackendOptions{
		ID:     "agy",
		Kind:   AgyCLI,
		Models: []Model{{ID: "gemini-4-hydrogen-low", Label: "Hydrogen Low"}},
		Agy:    AgyOptions{Command: stub, Dir: dir, Sandbox: true},
	})
	defer func() { _ = engine.Close() }()
	publish(t, engine, agyMultiGroupConfig("agy", "gemini-4-hydrogen-low", 10, "group-a"), "init")

	// Start a turn that sleeps, then cancel via context.
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	out, err := engine.Execute(ctx, Request{TraceID: "cancel1", GroupID: "group-a", Prompt: "SLEEP_LONG"})
	if Code(err) != "execution_uncertain" {
		t.Fatalf("expected execution_uncertain on timeout, got %v", err)
	}
	if len(out.Attempts) != 1 || out.Attempts[0].Status != "timed_out" || out.Attempts[0].Reason != "timeout" {
		t.Fatalf("expected timed_out attempt, got %+v", out.Attempts)
	}
	if len(engine.agyPool.snapshotWorkers()) != 0 {
		t.Fatalf("expected timed-out worker evicted, got %v", engine.agyPool.snapshotWorkers())
	}

	// Verify next turn starts cleanly after timeout eviction.
	okRes, err := engine.Execute(context.Background(), Request{TraceID: "cancel2", GroupID: "group-a", Prompt: "ok"})
	if err != nil || !strings.Contains(okRes.Text, "turn=1") {
		t.Fatalf("expected clean turn after timeout, got %+v err=%v", okRes, err)
	}
}

func TestAgyPromptSeparationAndBackwardCompatibility(t *testing.T) {
	// Legacy prompt-only stays verbatim.
	legacy := buildAgyPrompt(Request{Prompt: "fictional prompt"})
	if legacy != "fictional prompt" {
		t.Fatalf("legacy prompt changed: %q", legacy)
	}
	// Separated SystemPrompt + UserPrompt preserves explicit boundary.
	separated := buildAgyPrompt(Request{
		SystemPrompt: "You are a careful assistant.",
		UserPrompt:   "Summarize this issue.",
		Messages:     []Message{{Role: "user", Content: "prior msg"}},
	})
	if !strings.Contains(separated, "<system_instructions>\nYou are a careful assistant.\n</system_instructions>") ||
		!strings.Contains(separated, "<conversation_history>\nuser: prior msg\n</conversation_history>") ||
		!strings.Contains(separated, "<user_message>\nSummarize this issue.\n</user_message>") {
		t.Fatalf("unexpected separated prompt: %q", separated)
	}

	// End-to-end check through stub capturing stdin payload.
	dir := t.TempDir()
	stub := writeWarmAgyStub(t, dir)
	captureFile := filepath.Join(dir, "captured.json")
	engine := openTest(t, BackendOptions{
		ID:     "agy",
		Kind:   AgyCLI,
		Models: []Model{{ID: "gemini-4-hydrogen-low", Label: "Hydrogen Low"}},
		Agy:    AgyOptions{Command: stub, Dir: dir, Env: []string{"STUB_CAPTURE_FILE=" + captureFile}, Sandbox: true},
	})
	defer func() { _ = engine.Close() }()
	publish(t, engine, agyMultiGroupConfig("agy", "gemini-4-hydrogen-low", 10, "group-a"), "init")

	_, err := engine.Execute(context.Background(), Request{
		TraceID:      "sep1",
		GroupID:      "group-a",
		SystemPrompt: "System rule X",
		UserPrompt:   "ECHO_STDIN user question Y",
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	var env agyPromptEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if env.Event != "user" || !strings.Contains(env.Message.Content, "System rule X") || !strings.Contains(env.Message.Content, "user question Y") {
		t.Fatalf("unexpected captured envelope: %+v", env)
	}
}

func TestProbeAgy(t *testing.T) {
	dir := t.TempDir()
	stub := writeWarmAgyStub(t, dir)

	// 1. Healthy probe parses TSV + spinner output cleanly.
	probe, err := ProbeAgy(context.Background(), AgyOptions{Command: stub, Dir: dir})
	if err != nil || !probe.Ready || len(probe.Models) != 2 {
		t.Fatalf("expected ready probe with 2 models, got %+v err=%v", probe, err)
	}
	if probe.Models[0].ID != "gemini-4-hydrogen-low" || probe.Models[0].Label != "Gemini 4 Hydrogen (Low)" {
		t.Fatalf("unexpected parsed model: %+v", probe.Models[0])
	}

	// 2. Missing binary.
	missing, err := ProbeAgy(context.Background(), AgyOptions{Command: filepath.Join(dir, "does-not-exist")})
	if missing.Ready || Code(err) != "unavailable" {
		t.Fatalf("expected unavailable for missing binary, got %+v err=%v", missing, err)
	}

	// 3. Relative command rejected.
	if _, err := ProbeAgy(context.Background(), AgyOptions{Command: "agy"}); Code(err) != "validation" {
		t.Fatalf("expected validation error for relative path, got %v", err)
	}

	// 4. Auth failure stderr classified without secret leak.
	authStub := filepath.Join(dir, "auth-fail-agy")
	if err := os.WriteFile(authStub, []byte("#!/bin/sh\nprintf 'ERROR: PRIVATE_COOKIE not logged in; run agy login\\n' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	authProbe, err := ProbeAgy(context.Background(), AgyOptions{Command: authStub})
	if authProbe.Ready || Code(err) != "auth_expired" || strings.Contains(fmt.Sprint(authProbe, err), "PRIVATE_COOKIE") {
		t.Fatalf("expected auth_expired without leak, got %+v err=%v", authProbe, err)
	}

	// 5. Empty model list.
	emptyStub := filepath.Join(dir, "empty-models-agy")
	if err := os.WriteFile(emptyStub, []byte("#!/bin/sh\nprintf 'Fetching available models...\\n'\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	emptyProbe, err := ProbeAgy(context.Background(), AgyOptions{Command: emptyStub})
	if emptyProbe.Ready || Code(err) != "unavailable" {
		t.Fatalf("expected unavailable for empty models, got %+v err=%v", emptyProbe, err)
	}
}

func TestLiveAgy(t *testing.T) {
	if os.Getenv("JINX_LIVE_AGY_TEST") != "1" {
		t.Skip("set JINX_LIVE_AGY_TEST=1 to run live local agy smoke test")
	}
	agyBin := strings.TrimSpace(os.Getenv("JINX_LIVE_AGY_BIN"))
	if agyBin == "" {
		found, err := exec.LookPath("agy")
		if err != nil {
			t.Skipf("agy binary not found in PATH (set JINX_LIVE_AGY_BIN): %v", err)
		}
		agyBin = found
	}
	workDir := strings.TrimSpace(os.Getenv("JINX_LIVE_AGY_WORKDIR"))
	if workDir == "" {
		workDir = t.TempDir()
	}
	modelID := strings.TrimSpace(os.Getenv("JINX_LIVE_AGY_MODEL"))
	if modelID == "" {
		modelID = "gemini-4-hydrogen-low"
	}

	opts := AgyOptions{
		Command: agyBin,
		Dir:     workDir,
		Sandbox: true,
	}

	// (a) ProbeAgy succeeds and finds gemini-4-hydrogen-low.
	probe, err := ProbeAgy(context.Background(), opts)
	if err != nil || !probe.Ready {
		t.Fatalf("ProbeAgy failed: %+v err=%v", probe, err)
	}
	foundModel := false
	for _, m := range probe.Models {
		if m.ID == modelID {
			foundModel = true
			break
		}
	}
	if !foundModel {
		t.Fatalf("ProbeAgy did not report %s; models=%+v", modelID, probe.Models)
	}
	t.Logf("ProbeAgy ready=%v models=%d latency=%dms", probe.Ready, len(probe.Models), probe.LatencyMs)

	engine := openTest(t, BackendOptions{
		ID:     "local-agy",
		Kind:   AgyCLI,
		Models: []Model{{ID: modelID, Label: "Gemini 4 Hydrogen (Low)"}},
		Agy:    opts,
	})
	defer func() { _ = engine.Close() }()
	publish(t, engine, agyMultiGroupConfig("local-agy", modelID, 60, "live-group-a", "live-group-b"), "init")

	// (b) Turn 1 & Turn 2 on same group reuse same warm worker PID & conversation_id.
	t1Start := time.Now()
	r1, err := engine.Execute(context.Background(), Request{
		TraceID:      "live-a-1",
		GroupID:      "live-group-a",
		SystemPrompt: "Follow instructions strictly and keep replies ultra short.",
		UserPrompt:   "Reply with the exact token LIVE_A_1 and nothing else.",
	})
	t1Dur := time.Since(t1Start)
	if err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	if !strings.Contains(r1.Text, "LIVE_A_1") {
		t.Fatalf("unexpected Turn 1 reply: %q", r1.Text)
	}
	workersAfterT1 := engine.agyPool.snapshotWorkers()
	if len(workersAfterT1) != 1 {
		t.Fatalf("expected 1 warm worker after Turn 1, got %v", workersAfterT1)
	}
	var pidA int
	for k, pid := range workersAfterT1 {
		if k.groupID == "live-group-a" {
			pidA = pid
		}
	}
	if pidA <= 0 {
		t.Fatalf("missing PID for live-group-a: %v", workersAfterT1)
	}

	t2Start := time.Now()
	r2, err := engine.Execute(context.Background(), Request{
		TraceID:      "live-a-2",
		GroupID:      "live-group-a",
		SystemPrompt: "Follow instructions strictly and keep replies ultra short.",
		UserPrompt:   "Reply with the exact token LIVE_A_2 and nothing else.",
	})
	t2Dur := time.Since(t2Start)
	if err != nil {
		t.Fatalf("Turn 2 failed: %v", err)
	}
	if !strings.Contains(r2.Text, "LIVE_A_2") {
		t.Fatalf("unexpected Turn 2 reply: %q", r2.Text)
	}
	workersAfterT2 := engine.agyPool.snapshotWorkers()
	var pidA2 int
	for k, pid := range workersAfterT2 {
		if k.groupID == "live-group-a" {
			pidA2 = pid
		}
	}
	if pidA2 != pidA {
		t.Fatalf("expected Turn 2 to reuse PID %d, got %d", pidA, pidA2)
	}
	if r1.Attempts[0].ExternalID != r2.Attempts[0].ExternalID {
		t.Fatalf("expected same conversation_id on warm reuse, got %q vs %q", r1.Attempts[0].ExternalID, r2.Attempts[0].ExternalID)
	}
	t.Logf("Group A Turn 1: %v (conv=%s pid=%d reply=%q)", t1Dur, r1.Attempts[0].ExternalID, pidA, r1.Text)
	t.Logf("Group A Turn 2: %v (conv=%s pid=%d reply=%q) speedup=%.2fx", t2Dur, r2.Attempts[0].ExternalID, pidA2, r2.Text, float64(t1Dur)/float64(t2Dur))

	// (c) Group B gets an isolated worker PID and conversation_id.
	tBStart := time.Now()
	rB, err := engine.Execute(context.Background(), Request{
		TraceID:    "live-b-1",
		GroupID:    "live-group-b",
		UserPrompt: "Reply with the exact token LIVE_B_1 and nothing else.",
	})
	tBDur := time.Since(tBStart)
	if err != nil {
		t.Fatalf("Group B Turn 1 failed: %v", err)
	}
	if !strings.Contains(rB.Text, "LIVE_B_1") {
		t.Fatalf("unexpected Group B reply: %q", rB.Text)
	}
	workersAfterB := engine.agyPool.snapshotWorkers()
	var pidB int
	for k, pid := range workersAfterB {
		if k.groupID == "live-group-b" {
			pidB = pid
		}
	}
	if pidB <= 0 || pidB == pidA {
		t.Fatalf("expected isolated PID for live-group-b (pidA=%d pidB=%d)", pidA, pidB)
	}
	if rB.Attempts[0].ExternalID == r1.Attempts[0].ExternalID {
		t.Fatalf("expected distinct conversation_id for Group B, got %q", rB.Attempts[0].ExternalID)
	}
	t.Logf("Group B Turn 1: %v (conv=%s pid=%d reply=%q)", tBDur, rB.Attempts[0].ExternalID, pidB, rB.Text)

	// (d) Close() terminates all warm agy processes cleanly with zero leaks.
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	waitProcessDead(t, pidA, 3*time.Second)
	waitProcessDead(t, pidB, 3*time.Second)
	t.Logf("Verified zero leaked agy processes after Close() (pidA=%d pidB=%d exited)", pidA, pidB)
}
