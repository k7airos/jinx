package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jinx/internal/connector"
	"jinx/internal/contracts"
)

type fakeDriver struct {
	mu           sync.Mutex
	ready        bool
	reason       string
	viewer       string
	items        []Item
	fetchErr     error
	seenSince    []*time.Time
	replies      []ReplyRequest
	postFunc     func(ctx context.Context, req ReplyRequest) (ReplyResult, error)
	fetchFunc    func(ctx context.Context, target TargetConfig, since *time.Time) ([]Item, string, error)
}

func (f *fakeDriver) Health(context.Context) (bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ready, f.reason
}

func (f *fakeDriver) FetchItems(ctx context.Context, target TargetConfig, since *time.Time) ([]Item, string, error) {
	f.mu.Lock()
	var copiedSince *time.Time
	if since != nil {
		t := *since
		copiedSince = &t
	}
	f.seenSince = append(f.seenSince, copiedSince)
	fn := f.fetchFunc
	fetchErr := f.fetchErr
	viewer := f.viewer
	out := make([]Item, len(f.items))
	copy(out, f.items)
	f.mu.Unlock()

	if fn != nil {
		return fn(ctx, target, copiedSince)
	}
	if fetchErr != nil {
		return nil, viewer, fetchErr
	}
	return out, viewer, nil
}

func (f *fakeDriver) PostReply(ctx context.Context, req ReplyRequest) (ReplyResult, error) {
	f.mu.Lock()
	f.replies = append(f.replies, req)
	fn := f.postFunc
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return ReplyResult{
		Status:     "confirmed",
		Submitted:  connector.BoolPtr(true),
		ExternalID: "comment-990001",
	}, nil
}

func TestConfigDecodeDefaultsAndValidation(t *testing.T) {
	raw := []byte(`{
		"listen_addr": "127.0.0.1:18095",
		"relay_url": "http://127.0.0.1:18080",
		"state_dir": "/tmp/jinx-github-test",
		"self_logins": [" Example-Bot ", "dependabot[bot]"],
		"targets": [
			{"container_id": "github:example-org--example-repo--v2.0", "enabled": true}
		]
	}`)
	cfg, err := DecodeConfig(raw)
	if err != nil {
		t.Fatalf("expected valid minimal config, got %v", err)
	}
	if !cfg.IsDryRun() {
		t.Fatal("expected dry_run to default to true")
	}
	if cfg.IsAutoMention() {
		t.Fatal("expected auto_mention to default to false")
	}
	if cfg.AccountID != "github-gh" || cfg.PollIntervalSec != 60 || cfg.MaxInitialAgeSec != 300 || cfg.GH.TimeoutSec != 30 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if len(cfg.SelfLogins) != 2 || cfg.SelfLogins[0] != "Example-Bot" || cfg.SelfLogins[1] != "dependabot[bot]" {
		t.Fatalf("unexpected self_logins: %+v", cfg.SelfLogins)
	}
	if len(cfg.Targets) != 1 {
		t.Fatalf("expected 1 target, got %d", len(cfg.Targets))
	}
	tgt := cfg.Targets[0]
	if tgt.Owner != "example-org" || tgt.Repo != "example-repo--v2.0" ||
		tgt.URL != "https://github.com/example-org/example-repo--v2.0" ||
		tgt.PollLimit != 30 || tgt.IncludePullRequests {
		t.Fatalf("unexpected normalized target: %+v", tgt)
	}
	if !contracts.ValidContainerID(tgt.ContainerID) || !contracts.ValidID(tgt.ContainerID) {
		t.Fatalf("container_id %q failed contracts validation", tgt.ContainerID)
	}

	invalidCases := []struct {
		name string
		json string
	}{
		{
			name: "unknown_field",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","extra":true,"targets":[]}`,
		},
		{
			name: "trailing_json",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","targets":[]} {}`,
		},
		{
			name: "non_loopback_listen",
			json: `{"listen_addr":"0.0.0.0:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","targets":[]}`,
		},
		{
			name: "non_loopback_relay",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"https://example.com:18080","state_dir":"/tmp/s","targets":[]}`,
		},
		{
			name: "non_github_container",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","targets":[{"container_id":"v2ex:t-100001","enabled":true}]}`,
		},
		{
			name: "missing_double_hyphen",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","targets":[{"container_id":"github:example-org-repo","enabled":true}]}`,
		},
		{
			name: "slash_in_container",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","targets":[{"container_id":"github:example-org/example-repo","enabled":true}]}`,
		},
		{
			name: "dotdot_in_repo",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","targets":[{"container_id":"github:example-org--a..b","enabled":true}]}`,
		},
		{
			name: "owner_mismatch",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","targets":[{"container_id":"github:example-org--example-repo","owner":"other-org","enabled":true}]}`,
		},
		{
			name: "non_github_url_host",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","targets":[{"container_id":"github:example-org--example-repo","url":"https://evil.example/example-org/example-repo","enabled":true}]}`,
		},
		{
			name: "wrong_url_repo",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","targets":[{"container_id":"github:example-org--example-repo","url":"https://github.com/example-org/other-repo","enabled":true}]}`,
		},
		{
			name: "invalid_self_login",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","self_logins":["bad login!"],"targets":[]}`,
		},
		{
			name: "duplicate_target_case_insensitive",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","targets":[{"container_id":"github:Example-Org--Example-Repo","enabled":true},{"container_id":"github:example-org--example-repo","enabled":false}]}`,
		},
		{
			name: "timeout_out_of_range",
			json: `{"listen_addr":"127.0.0.1:18095","relay_url":"http://127.0.0.1:18080","state_dir":"/tmp/s","gh":{"timeout_sec":2},"targets":[]}`,
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeConfig([]byte(tc.json)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestIdentityHelpersAndFormatters(t *testing.T) {
	if got := SanitizeSenderID("dependabot[bot]"); got != "dependabot-bot" || !contracts.ValidID(got) {
		t.Fatalf("unexpected bot sender_id: %q", got)
	}
	if got := SanitizeSenderID("github-actions[bot]"); got != "github-actions-bot" || !contracts.ValidID(got) {
		t.Fatalf("unexpected actions bot sender_id: %q", got)
	}
	if got := SanitizeSenderID("alice"); got != "alice" || !contracts.ValidID(got) {
		t.Fatalf("unexpected user sender_id: %q", got)
	}
	if got := SanitizeSenderID(""); got != "unknown" || !contracts.ValidID(got) {
		t.Fatalf("unexpected empty sender_id: %q", got)
	}

	if got := FormatIssueContent(42, " Crash on start ", " Steps to repro "); got != "[Issue #42] Crash on start\n\nSteps to repro" {
		t.Fatalf("unexpected formatted issue content: %q", got)
	}
	if got := FormatIssueContent(42, "Title only", "   "); got != "[Issue #42] Title only" {
		t.Fatalf("unexpected body-less issue content: %q", got)
	}

	if got := FormatReplyText("Fixed in v2", "Alice", true); got != "@Alice Fixed in v2" {
		t.Fatalf("expected @Alice prefix, got %q", got)
	}
	if got := FormatReplyText("@alice Fixed in v2", "Alice", true); got != "@alice Fixed in v2" {
		t.Fatalf("expected case-insensitive mention preserved, got %q", got)
	}
	if got := FormatReplyText("@AliceX Fixed", "Alice", true); got != "@Alice @AliceX Fixed" {
		t.Fatalf("expected @Alice prepended when prefix is substring, got %q", got)
	}
	if got := FormatReplyText("Fixed in v2", "Alice", false); got != "Fixed in v2" {
		t.Fatalf("expected text unchanged when autoMention=false, got %q", got)
	}

	if n, ok := ParseIssueID("issue-42"); !ok || n != 42 {
		t.Fatalf("ParseIssueID failed: n=%d ok=%t", n, ok)
	}
	if _, ok := ParseIssueID("comment-42"); ok {
		t.Fatal("ParseIssueID should reject comment IDs")
	}
	if _, ok := ParseIssueID("issue-0"); ok {
		t.Fatal("ParseIssueID should reject issue-0")
	}
}

func TestGhDriverHealthFetchItemsAndPostReply(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	drv := NewGhDriver(GHConfig{BinPath: "gh", TimeoutSec: 15})
	drv.now = func() time.Time { return now }

	// 1. Missing gh binary -> gh_not_found.
	drv.lookPath = func(string) (string, error) { return "", errors.New("not in PATH") }
	if ready, reason := drv.Health(context.Background()); ready || reason != "gh_not_found" {
		t.Fatalf("expected gh_not_found, got ready=%t reason=%q", ready, reason)
	}

	// 2. Auth failure -> not_logged_in; success -> cached for 30s.
	drv.lookPath = func(string) (string, error) { return "/usr/local/bin/gh", nil }
	var authCalls int
	drv.runCmd = func(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
		if len(args) >= 2 && args[0] == "auth" && args[1] == "status" {
			authCalls++
			if authCalls == 1 {
				return nil, []byte("You are not logged into any GitHub hosts."), errors.New("exit 1")
			}
			return []byte("Logged in to github.com"), nil, nil
		}
		return nil, nil, errors.New("unexpected command")
	}
	if ready, reason := drv.Health(context.Background()); ready || reason != "not_logged_in" {
		t.Fatalf("expected not_logged_in, got ready=%t reason=%q", ready, reason)
	}
	if ready, reason := drv.Health(context.Background()); !ready || reason != "" {
		t.Fatalf("expected ready, got ready=%t reason=%q", ready, reason)
	}
	// Cached within 30s.
	now = now.Add(10 * time.Second)
	if ready, _ := drv.Health(context.Background()); !ready || authCalls != 2 {
		t.Fatalf("expected cached health check without re-running gh auth status, authCalls=%d", authCalls)
	}

	// 3. FetchItems skips PRs by default, merges & sorts ascending, includes since param.
	var capturedArgs [][]string
	drv.runCmd = func(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
		capturedArgs = append(capturedArgs, append([]string(nil), args...))
		if len(args) >= 2 && args[0] == "api" && args[1] == "user" {
			return []byte("example-bot\n"), nil, nil
		}
		if len(args) >= 4 && args[3] == "repos/example-org/example-repo/issues" {
			return []byte(`[
				{
					"number": 10,
					"title": "PR should be skipped",
					"body": "pr body",
					"html_url": "https://github.com/example-org/example-repo/pull/10",
					"created_at": "2026-12-01T11:55:00Z",
					"updated_at": "2026-12-01T11:55:00Z",
					"user": {"login": "alice"},
					"pull_request": {"url": "https://api.github.com/repos/example-org/example-repo/pulls/10"}
				},
				{
					"number": 42,
					"title": "Bug report",
					"body": "Repro details",
					"html_url": "https://github.com/example-org/example-repo/issues/42",
					"created_at": "2026-12-01T11:58:00Z",
					"updated_at": "2026-12-01T11:59:00Z",
					"user": {"login": "alice"}
				}
			]`), nil, nil
		}
		if len(args) >= 4 && args[3] == "repos/example-org/example-repo/issues/comments" {
			return []byte(`[
				{
					"id": 2910001234,
					"body": "Me too",
					"html_url": "https://github.com/example-org/example-repo/issues/42#issuecomment-2910001234",
					"issue_url": "https://api.github.com/repos/example-org/example-repo/issues/42",
					"created_at": "2026-12-01T11:59:10Z",
					"updated_at": "2026-12-01T11:59:10Z",
					"user": {"login": "dependabot[bot]"}
				},
				{
					"id": 2910001235,
					"body": "PR comment skipped",
					"html_url": "https://github.com/example-org/example-repo/pull/10#issuecomment-2910001235",
					"issue_url": "https://api.github.com/repos/example-org/example-repo/issues/10",
					"created_at": "2026-12-01T11:59:20Z",
					"updated_at": "2026-12-01T11:59:20Z",
					"user": {"login": "bob"}
				}
			]`), nil, nil
		}
		return nil, nil, errors.New("unexpected gh command")
	}

	target := TargetConfig{
		ContainerID: "github:example-org--example-repo",
		Owner:       "example-org",
		Repo:        "example-repo",
		URL:         "https://github.com/example-org/example-repo",
		Enabled:     true,
		PollLimit:   30,
	}
	since := time.Date(2026, 12, 1, 11, 50, 0, 0, time.UTC)
	items, viewer, err := drv.FetchItems(context.Background(), target, &since)
	if err != nil {
		t.Fatalf("FetchItems failed: %v", err)
	}
	if viewer != "example-bot" {
		t.Fatalf("expected viewer example-bot, got %q", viewer)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 non-PR items, got %d: %+v", len(items), items)
	}
	if items[0].ID != "issue-42" || items[0].ItemKind != "issue" || items[0].Content != "[Issue #42] Bug report\n\nRepro details" {
		t.Fatalf("unexpected issue item: %+v", items[0])
	}
	if items[1].ID != "comment-2910001234" || items[1].ItemKind != "comment" || items[1].IssueNumber != 42 || items[1].IssueTitle != "Bug report" || items[1].SenderLogin != "dependabot[bot]" {
		t.Fatalf("unexpected comment item: %+v", items[1])
	}
	if !strings.Contains(strings.Join(capturedArgs[1], " "), "since=2026-12-01T11:50:00Z") {
		t.Fatalf("expected since parameter in issues call: %v", capturedArgs[1])
	}

	// IncludePullRequests=true keeps PR issue + PR comment.
	targetWithPR := target
	targetWithPR.IncludePullRequests = true
	itemsPR, _, err := drv.FetchItems(context.Background(), targetWithPR, nil)
	if err != nil {
		t.Fatalf("FetchItems(include PR) failed: %v", err)
	}
	if len(itemsPR) != 4 {
		t.Fatalf("expected 4 items when include_pull_requests=true, got %d", len(itemsPR))
	}

	// 4. PostReply confirmed, invalid_external_id, and fail-closed error classifications.
	replyReq := ReplyRequest{
		Target:      target,
		Owner:       "example-org",
		Repo:        "example-repo",
		IssueNumber: 42,
		Text:        "Thanks for reporting!",
	}
	drv.runCmd = func(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
		if len(args) < 6 || args[3] != "repos/example-org/example-repo/issues/42/comments" {
			t.Fatalf("unexpected PostReply args: %v", args)
		}
		return []byte(`{"id": 3100009999, "html_url": "https://github.com/example-org/example-repo/issues/42#issuecomment-3100009999"}`), nil, nil
	}
	res, err := drv.PostReply(context.Background(), replyReq)
	if err != nil || res.Status != "confirmed" || res.ExternalID != "comment-3100009999" || res.Submitted == nil || !*res.Submitted {
		t.Fatalf("expected confirmed comment-3100009999, got res=%+v err=%v", res, err)
	}
	if !contracts.ValidID(res.ExternalID) {
		t.Fatalf("external_id %q failed ValidID", res.ExternalID)
	}

	// Exit 0 without valid ID -> unknown + submitted: true + invalid_external_id.
	drv.runCmd = func(context.Context, string, ...string) ([]byte, []byte, error) {
		return []byte(`{"ok":true}`), nil, nil
	}
	res, err = drv.PostReply(context.Background(), replyReq)
	if err != nil || res.Status != "unknown" || res.ReasonCode != "invalid_external_id" || res.Submitted == nil || !*res.Submitted {
		t.Fatalf("expected invalid_external_id unknown, got res=%+v err=%v", res, err)
	}

	failCases := []struct {
		name      string
		stderr    string
		err       error
		wantStat  string
		wantSub   *bool
		wantCode  string
	}{
		{name: "not_logged_in", stderr: "gh: Bad credentials (HTTP 401)", err: errors.New("exit 1"), wantStat: "failed", wantSub: connector.BoolPtr(false), wantCode: "not_logged_in"},
		{name: "rate_limited_429", stderr: "gh: API rate limit exceeded (HTTP 429)", err: errors.New("exit 1"), wantStat: "failed", wantSub: connector.BoolPtr(false), wantCode: "rate_limited"},
		{name: "rate_limited_403", stderr: "gh: You have exceeded a secondary rate limit (HTTP 403)", err: errors.New("exit 1"), wantStat: "failed", wantSub: connector.BoolPtr(false), wantCode: "rate_limited"},
		{name: "issue_locked", stderr: "gh: Issue is locked (HTTP 403)", err: errors.New("exit 1"), wantStat: "failed", wantSub: connector.BoolPtr(false), wantCode: "issue_locked"},
		{name: "not_found", stderr: "gh: Not Found (HTTP 404)", err: errors.New("exit 1"), wantStat: "failed", wantSub: connector.BoolPtr(false), wantCode: "not_found"},
		{name: "validation_failed", stderr: "gh: Validation Failed (HTTP 422)", err: errors.New("exit 1"), wantStat: "failed", wantSub: connector.BoolPtr(false), wantCode: "validation_failed"},
		{name: "transport_timeout", stderr: "", err: context.DeadlineExceeded, wantStat: "unknown", wantSub: nil, wantCode: "transport_error"},
		{name: "transport_eof", stderr: "unexpected EOF", err: errors.New("exit 1"), wantStat: "unknown", wantSub: nil, wantCode: "transport_error"},
	}
	for _, tc := range failCases {
		t.Run(tc.name, func(t *testing.T) {
			drv.runCmd = func(context.Context, string, ...string) ([]byte, []byte, error) {
				return nil, []byte(tc.stderr), tc.err
			}
			got, postErr := drv.PostReply(context.Background(), replyReq)
			if postErr != nil {
				t.Fatalf("unexpected error: %v", postErr)
			}
			if got.Status != tc.wantStat || got.ReasonCode != tc.wantCode {
				t.Fatalf("got %+v, want status=%q code=%q", got, tc.wantStat, tc.wantCode)
			}
			if tc.wantSub == nil && got.Submitted != nil {
				t.Fatalf("expected submitted=nil, got %v", *got.Submitted)
			}
			if tc.wantSub != nil && (got.Submitted == nil || *got.Submitted != *tc.wantSub) {
				t.Fatalf("expected submitted=%t, got %v", *tc.wantSub, got.Submitted)
			}
		})
	}
}

func TestConnectorPollOnceCursorWatermarkEchoAndSkipRelay(t *testing.T) {
	var pushed []connector.InboundPayload
	var pushMu sync.Mutex
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/messages" {
			http.NotFound(w, r)
			return
		}
		var payload connector.InboundPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		pushMu.Lock()
		pushed = append(pushed, payload)
		pushMu.Unlock()
		_ = json.NewEncoder(w).Encode(connector.RelayPushResponse{Status: "ok", ID: payload.ID, Allowed: true, Action: "forward"})
	}))
	defer relaySrv.Close()

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	stateDir := t.TempDir()
	drv := &fakeDriver{
		ready:  true,
		viewer: "example-bot",
		items: []Item{
			{
				ID:          "issue-10",
				ItemKind:    "issue",
				Owner:       "example-org",
				Repo:        "example-repo",
				IssueNumber: 10,
				IssueTitle:  "Old issue",
				SenderLogin: "olduser",
				Content:     "[Issue #10] Old issue",
				CreatedAtMS: now.Add(-10 * time.Minute).UnixMilli(),
				UpdatedAtMS: now.Add(-10 * time.Minute).UnixMilli(),
			},
			{
				ID:          "issue-42",
				ItemKind:    "issue",
				Owner:       "example-org",
				Repo:        "example-repo",
				IssueNumber: 42,
				IssueTitle:  "Fresh bug",
				SenderLogin: "alice",
				Content:     "[Issue #42] Fresh bug\n\nDetails",
				Permalink:   "https://github.com/example-org/example-repo/issues/42",
				CreatedAtMS: now.Add(-60 * time.Second).UnixMilli(),
				UpdatedAtMS: now.Add(-50 * time.Second).UnixMilli(),
			},
			{
				ID:          "comment-2910001234",
				ItemKind:    "comment",
				Owner:       "example-org",
				Repo:        "example-repo",
				IssueNumber: 42,
				CommentID:   2910001234,
				IssueTitle:  "Fresh bug",
				SenderLogin: "dependabot[bot]",
				Content:     "Bot comment",
				Permalink:   "https://github.com/example-org/example-repo/issues/42#issuecomment-2910001234",
				CreatedAtMS: now.Add(-30 * time.Second).UnixMilli(),
				UpdatedAtMS: now.Add(-20 * time.Second).UnixMilli(),
			},
			{
				ID:          "comment-2910001235",
				ItemKind:    "comment",
				Owner:       "example-org",
				Repo:        "example-repo",
				IssueNumber: 42,
				CommentID:   2910001235,
				IssueTitle:  "Fresh bug",
				SenderLogin: "Example-Bot",
				Content:     "Self reply echo",
				CreatedAtMS: now.Add(-10 * time.Second).UnixMilli(),
				UpdatedAtMS: now.Add(-10 * time.Second).UnixMilli(),
			},
		},
	}

	cfg := Config{
		ListenAddr:       "127.0.0.1:0",
		RelayURL:         relaySrv.URL,
		StateDir:         stateDir,
		SelfLogins:       []string{"example-bot"},
		PollIntervalSec:  60,
		MaxInitialAgeSec: 300,
		Targets: []TargetConfig{
			{ContainerID: "github:example-org--example-repo", Label: "example-org/example-repo", Enabled: true},
		},
	}
	conn, err := NewConnector(cfg, drv)
	if err != nil {
		t.Fatalf("NewConnector failed: %v", err)
	}
	conn.now = func() time.Time { return now }

	// 1. -once -skip-relay leaves Relay, cursor, watermark, and stats untouched.
	skipRep, err := conn.PollOnceWithOptions(context.Background(), PollOptions{SkipRelay: true})
	if err != nil {
		t.Fatalf("PollOnce(SkipRelay) failed: %v", err)
	}
	if skipRep.ItemsFetched != 4 || skipRep.Forwarded != 0 || len(pushed) != 0 {
		t.Fatalf("unexpected skip-relay report=%+v pushed=%d", skipRep, len(pushed))
	}
	for _, stateFile := range []string{"cursor.json", "watermarks.json", "stats.json"} {
		if _, statErr := os.Stat(filepath.Join(stateDir, stateFile)); !os.IsNotExist(statErr) {
			t.Fatalf("expected %s not written during skip-relay", stateFile)
		}
	}

	// 2. Normal first poll: skips historical issue-10, forwards 3 fresh items, saves watermark.
	rep1, err := conn.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce #1 failed: %v", err)
	}
	if rep1.TargetsPolled != 1 || rep1.ItemsFetched != 4 || rep1.Forwarded != 3 || rep1.SkippedHistorical != 1 {
		t.Fatalf("unexpected rep1: %+v", rep1)
	}
	if len(pushed) != 3 {
		t.Fatalf("expected 3 pushed payloads, got %d", len(pushed))
	}

	// Verify issue payload.
	if pushed[0].ID != "issue-42" || pushed[0].RootID != "issue-42" || pushed[0].ParentID != "" ||
		pushed[0].Source != "github:gh" || pushed[0].Platform != "github" || pushed[0].IsEcho {
		t.Fatalf("unexpected issue payload: %+v", pushed[0])
	}
	var rcIssue replyContextPayload
	if err := json.Unmarshal(pushed[0].ReplyContext, &rcIssue); err != nil {
		t.Fatalf("unmarshal issue reply_context: %v", err)
	}
	if rcIssue.ItemKind != "issue" || rcIssue.IssueNumber != 42 || rcIssue.CommentID != 0 ||
		rcIssue.Permalink != "https://github.com/example-org/example-repo/issues/42" {
		t.Fatalf("unexpected issue reply_context: %+v", rcIssue)
	}
	if strings.Contains(string(pushed[0].ReplyContext), "comment_id") {
		t.Fatalf("issue reply_context should omit comment_id: %s", pushed[0].ReplyContext)
	}

	// Verify bot comment payload: sender_id sanitized, sender_name raw.
	if pushed[1].ID != "comment-2910001234" || pushed[1].RootID != "issue-42" || pushed[1].ParentID != "issue-42" ||
		pushed[1].SenderID != "dependabot-bot" || pushed[1].SenderName != "dependabot[bot]" || pushed[1].IsEcho {
		t.Fatalf("unexpected bot comment payload: %+v", pushed[1])
	}
	if !contracts.ValidID(pushed[1].SenderID) || !contracts.ValidID(pushed[1].ID) {
		t.Fatalf("invalid contract IDs in payload: %+v", pushed[1])
	}
	var rcComment replyContextPayload
	if err := json.Unmarshal(pushed[1].ReplyContext, &rcComment); err != nil {
		t.Fatalf("unmarshal comment reply_context: %v", err)
	}
	if rcComment.ItemKind != "comment" || rcComment.CommentID != 2910001234 || rcComment.AuthorLogin != "dependabot[bot]" ||
		rcComment.Permalink != "https://github.com/example-org/example-repo/issues/42#issuecomment-2910001234" {
		t.Fatalf("unexpected comment reply_context: %+v", rcComment)
	}

	// Verify self echo detection.
	if !pushed[2].IsEcho {
		t.Fatalf("expected case-insensitive self comment to have is_echo=true: %+v", pushed[2])
	}

	// Verify watermark file permissions (0600) and value.
	wmPath := filepath.Join(stateDir, "watermarks.json")
	info, err := os.Stat(wmPath)
	if err != nil {
		t.Fatalf("expected watermarks.json to exist: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("expected watermarks.json mode 0600, got %o", info.Mode().Perm())
	}

	// 3. Second poll passes since = last_updated_at - 60s and skips all seen items.
	rep2, err := conn.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce #2 failed: %v", err)
	}
	if rep2.Forwarded != 0 || rep2.SkippedSeen != 4 {
		t.Fatalf("unexpected rep2: %+v", rep2)
	}
	lastSince := drv.seenSince[len(drv.seenSince)-1]
	wantSince := now.Add(-10*time.Second).Truncate(time.Second).Add(-60 * time.Second)
	if lastSince == nil || !lastSince.Equal(wantSince) {
		t.Fatalf("expected 60s-overlap since=%v, got %v", wantSince, lastSince)
	}
}

func TestConnectorBackfillAndMaxForward(t *testing.T) {
	var pushed []connector.InboundPayload
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload connector.InboundPayload
		_ = json.NewDecoder(r.Body).Decode(&payload)
		pushed = append(pushed, payload)
		_ = json.NewEncoder(w).Encode(connector.RelayPushResponse{Status: "ok", ID: payload.ID, Allowed: true, Action: "forward"})
	}))
	defer relaySrv.Close()

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	drv := &fakeDriver{
		ready: true,
		items: []Item{
			{ID: "issue-1", ItemKind: "issue", Owner: "example-org", Repo: "example-repo", IssueNumber: 1, SenderLogin: "alice", Content: "[Issue #1] Old 1", CreatedAtMS: now.Add(-48 * time.Hour).UnixMilli()},
			{ID: "issue-2", ItemKind: "issue", Owner: "example-org", Repo: "example-repo", IssueNumber: 2, SenderLogin: "bob", Content: "[Issue #2] Old 2", CreatedAtMS: now.Add(-24 * time.Hour).UnixMilli()},
		},
	}
	cfg := Config{
		ListenAddr: "127.0.0.1:0",
		RelayURL:   relaySrv.URL,
		StateDir:   t.TempDir(),
		Targets:    []TargetConfig{{ContainerID: "github:example-org--example-repo", Enabled: true}},
	}
	conn, err := NewConnector(cfg, drv)
	if err != nil {
		t.Fatal(err)
	}
	conn.now = func() time.Time { return now }

	rep, err := conn.PollOnceWithOptions(context.Background(), PollOptions{IncludeHistorical: true, MaxForward: 1})
	if err != nil {
		t.Fatalf("backfill failed: %v", err)
	}
	if rep.Forwarded != 1 || len(pushed) != 1 || pushed[0].ID != "issue-1" {
		t.Fatalf("unexpected backfill report=%+v pushed=%+v", rep, pushed)
	}
}

func TestConnectorExecuteGuardsAndServer(t *testing.T) {
	drv := &fakeDriver{ready: true, viewer: "example-bot"}
	cfg := Config{
		ListenAddr:  "127.0.0.1:0",
		RelayURL:    "http://127.0.0.1:18080",
		StateDir:    t.TempDir(),
		SelfLogins:  []string{"example-bot"},
		DryRun:      connector.BoolPtr(true),
		AutoMention: connector.BoolPtr(true),
		Targets: []TargetConfig{
			{ContainerID: "github:example-org--example-repo", Label: "example-org/example-repo", Enabled: true},
		},
	}
	conn, err := NewConnector(cfg, drv)
	if err != nil {
		t.Fatalf("NewConnector failed: %v", err)
	}
	now := time.Now().UTC()
	conn.now = func() time.Time { return now }

	srv := httptest.NewServer(conn.Handler())
	defer srv.Close()

	// 1. /health reports github + dry_run=true.
	resp, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatalf("GET /health failed: %v", err)
	}
	var health connector.HealthResponse
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		t.Fatalf("decode /health: %v", err)
	}
	resp.Body.Close()
	if health.Platform != "github" || !health.Ready || !health.DryRun || len(health.Targets) != 1 {
		t.Fatalf("unexpected /health: %+v", health)
	}

	postAction := func(req connector.ActionRequest) (int, connector.ActionResponse) {
		raw, _ := json.Marshal(req)
		httpResp, err := http.Post(srv.URL+"/v1/actions", "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("POST /v1/actions failed: %v", err)
		}
		defer httpResp.Body.Close()
		var out connector.ActionResponse
		if err := json.NewDecoder(httpResp.Body).Decode(&out); err != nil {
			t.Fatalf("decode action response: %v", err)
		}
		return httpResp.StatusCode, out
	}

	baseReq := connector.ActionRequest{
		ProtocolVersion: 1,
		ActionID:        "act-gh-1",
		RunID:           "run-gh-1",
		IdempotencyKey:  "idem-gh-1",
		Platform:        "github",
		Kind:            string(contracts.ActionThreadReply),
		Text:            "Fixed in latest release.",
		ExpiresAt:       now.Add(5 * time.Minute).Format(time.RFC3339Nano),
		Target: connector.ActionTarget{
			Platform:    "github",
			ContainerID: "github:example-org--example-repo",
			ContentID:   "comment-2910001234",
			ParentID:    "issue-42",
			RootID:      "issue-42",
		},
		ReplyContext: json.RawMessage(`{"owner":"example-org","repo":"example-repo","issue_number":42,"comment_id":2910001234,"item_kind":"comment","author_login":"alice"}`),
	}

	// 2. Dry-run blocks execution.
	code, out := postAction(baseReq)
	if code != http.StatusConflict || out.ReasonCode != "dry_run" || out.Submitted == nil || *out.Submitted {
		t.Fatalf("expected dry_run block, got %d %+v", code, out)
	}

	// 3. Toggle dry_run=false.
	ctrlBody, _ := json.Marshal(connector.DryRunControlRequest{DryRun: false, RequestID: "req-toggle-1"})
	ctrlResp, err := http.Post(srv.URL+"/v1/control/dry-run", "application/json", bytes.NewReader(ctrlBody))
	if err != nil || ctrlResp.StatusCode != http.StatusOK {
		t.Fatalf("dry-run toggle failed: resp=%v err=%v", ctrlResp, err)
	}
	ctrlResp.Body.Close()

	// 4. Thread reply with auto_mention=true prepends @alice and confirms.
	var calls atomic.Int32
	drv.postFunc = func(_ context.Context, req ReplyRequest) (ReplyResult, error) {
		calls.Add(1)
		return ReplyResult{Status: "confirmed", Submitted: connector.BoolPtr(true), ExternalID: "comment-990001"}, nil
	}
	code, out = postAction(baseReq)
	if code != http.StatusOK || out.Status != "confirmed" || out.ExternalID != "comment-990001" {
		t.Fatalf("expected confirmed, got %d %+v", code, out)
	}
	if len(drv.replies) != 1 || drv.replies[0].IssueNumber != 42 || drv.replies[0].Text != "@alice Fixed in latest release." {
		t.Fatalf("unexpected driver reply: %+v", drv.replies)
	}

	// 5. Idempotency replay does not call driver again.
	code, out = postAction(baseReq)
	if code != http.StatusOK || out.ExternalID != "comment-990001" || calls.Load() != 1 {
		t.Fatalf("expected idempotent replay, got %d %+v calls=%d", code, out, calls.Load())
	}

	// 6. Fallback issue_number resolution from RootID when ReplyContext is empty.
	fallbackReq := baseReq
	fallbackReq.ActionID = "act-gh-2"
	fallbackReq.IdempotencyKey = "idem-gh-2"
	fallbackReq.Kind = string(contracts.ActionReplyText)
	fallbackReq.ReplyContext = nil
	code, out = postAction(fallbackReq)
	if code != http.StatusOK || out.Status != "confirmed" || calls.Load() != 2 {
		t.Fatalf("expected root_id fallback to succeed, got %d %+v calls=%d", code, out, calls.Load())
	}
	if drv.replies[1].IssueNumber != 42 || drv.replies[1].Text != "Fixed in latest release." {
		t.Fatalf("unexpected fallback reply: %+v", drv.replies[1])
	}

	// 7. Repo mismatch fails closed.
	mismatchReq := baseReq
	mismatchReq.ActionID = "act-gh-3"
	mismatchReq.IdempotencyKey = "idem-gh-3"
	mismatchReq.ReplyContext = json.RawMessage(`{"owner":"other-org","repo":"example-repo","issue_number":42}`)
	code, out = postAction(mismatchReq)
	if code != http.StatusUnprocessableEntity || out.ReasonCode != "target_mismatch" || calls.Load() != 2 {
		t.Fatalf("expected target_mismatch, got %d %+v", code, out)
	}

	// 8. Missing issue_number fails closed.
	noIssueReq := baseReq
	noIssueReq.ActionID = "act-gh-4"
	noIssueReq.IdempotencyKey = "idem-gh-4"
	noIssueReq.Target.ContentID = "comment-123"
	noIssueReq.Target.RootID = ""
	noIssueReq.ReplyContext = nil
	code, out = postAction(noIssueReq)
	if code != http.StatusUnprocessableEntity || out.ReasonCode != "invalid_reply_context" || calls.Load() != 2 {
		t.Fatalf("expected invalid_reply_context, got %d %+v", code, out)
	}

	// 9. Unknown container fails closed with target_not_configured.
	unknownTargetReq := baseReq
	unknownTargetReq.ActionID = "act-gh-5"
	unknownTargetReq.IdempotencyKey = "idem-gh-5"
	unknownTargetReq.Target.ContainerID = "github:unknown-org--unknown-repo"
	code, out = postAction(unknownTargetReq)
	if code != http.StatusUnprocessableEntity || out.ReasonCode != "target_not_configured" || calls.Load() != 2 {
		t.Fatalf("expected target_not_configured, got %d %+v", code, out)
	}
}

func TestConnectorTargetControlsAndPersistence(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload connector.InboundPayload
		_ = json.NewDecoder(r.Body).Decode(&payload)
		_ = json.NewEncoder(w).Encode(connector.RelayPushResponse{Status: "ok", ID: payload.ID, Allowed: true, Action: "forward"})
	}))
	defer relaySrv.Close()

	stateDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "github.config.json")
	drv := &fakeDriver{
		ready: true,
		items: []Item{
			{ID: "issue-1", ItemKind: "issue", Owner: "example-org", Repo: "example-repo", IssueNumber: 1, SenderLogin: "alice", Content: "[Issue #1] Hello", CreatedAtMS: now.UnixMilli(), UpdatedAtMS: now.UnixMilli()},
		},
	}
	cfg := Config{
		ListenAddr: "127.0.0.1:0",
		RelayURL:   relaySrv.URL,
		StateDir:   stateDir,
		Targets: []TargetConfig{
			{ContainerID: "github:example-org--example-repo", Label: "example-org/example-repo", Enabled: true},
		},
	}
	conn, err := NewConnector(cfg, drv)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetConfigPath(cfgPath)
	conn.now = func() time.Time { return now }

	if _, err := conn.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce failed: %v", err)
	}

	postCtrl := func(body string) (int, connector.TargetControlResponse) {
		t.Helper()
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/v1/control/targets", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		conn.Handler().ServeHTTP(rr, req)
		var resp connector.TargetControlResponse
		_ = json.NewDecoder(rr.Body).Decode(&resp)
		return rr.Code, resp
	}

	// set_enabled false persists.
	code, resp := postCtrl(`{"request_id":"gh-1","action":"set_enabled","container_id":"github:example-org--example-repo","enabled":false}`)
	if code != http.StatusOK || resp.Enabled || !resp.Persisted {
		t.Fatalf("set_enabled failed: %d %+v", code, resp)
	}

	// add via URL normalizes container_id to lowercase.
	code, resp = postCtrl(`{"request_id":"gh-2","action":"add","url":"https://github.com/Example-Org/Second-Repo"}`)
	if code != http.StatusOK || resp.ContainerID != "github:example-org--second-repo" || !resp.Enabled || !resp.Persisted {
		t.Fatalf("add by URL failed: %d %+v", code, resp)
	}

	// add via owner/repo shorthand.
	code, resp = postCtrl(`{"request_id":"gh-3","action":"add","url":"example-org/third-repo","label":"Third"}`)
	if code != http.StatusOK || resp.ContainerID != "github:example-org--third-repo" {
		t.Fatalf("add by owner/repo failed: %d %+v", code, resp)
	}

	// duplicate rejected with 409.
	if dupCode, _ := postCtrl(`{"request_id":"gh-dup","action":"add","url":"https://github.com/example-org/second-repo"}`); dupCode != http.StatusConflict {
		t.Fatalf("expected 409 duplicate, got %d", dupCode)
	}

	// invalid host rejected with 400.
	if badCode, _ := postCtrl(`{"request_id":"gh-bad","action":"add","url":"https://evil.example/a/b"}`); badCode != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid host, got %d", badCode)
	}

	// remove persists.
	code, resp = postCtrl(`{"request_id":"gh-4","action":"remove","container_id":"github:example-org--third-repo"}`)
	if code != http.StatusOK || !resp.Persisted {
		t.Fatalf("remove failed: %d %+v", code, resp)
	}

	// set_search_enabled returns 501.
	if unsupCode, _ := postCtrl(`{"request_id":"gh-5","action":"set_search_enabled","keyword":"go","enabled":false}`); unsupCode != http.StatusNotImplemented {
		t.Fatalf("expected 501 unsupported, got %d", unsupCode)
	}

	// Persisted config reloads cleanly and stats survive restart.
	reloaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if len(reloaded.Targets) != 2 {
		t.Fatalf("expected 2 targets in reloaded config, got %+v", reloaded.Targets)
	}
	conn2, err := NewConnector(reloaded, drv)
	if err != nil {
		t.Fatal(err)
	}
	conn2.now = func() time.Time { return now }
	for _, st := range conn2.Status().Targets {
		if st.ContainerID == "github:example-org--example-repo" {
			if st.Enabled || st.Stats == nil || st.Stats.TotalForwarded != 1 {
				t.Fatalf("unexpected restarted target state: %+v", st)
			}
		}
	}
}
