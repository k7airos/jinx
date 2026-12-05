package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	ghconn "jinx/internal/connector/github"
)

type stubDriver struct {
	items []ghconn.Item
}

func (s *stubDriver) Health(context.Context) (bool, string) { return true, "" }

func (s *stubDriver) FetchItems(context.Context, ghconn.TargetConfig, *time.Time) ([]ghconn.Item, string, error) {
	return s.items, "example-bot", nil
}

func (s *stubDriver) PostReply(context.Context, ghconn.ReplyRequest) (ghconn.ReplyResult, error) {
	return ghconn.ReplyResult{Status: "failed", ReasonCode: "unused"}, nil
}

func TestConfigExampleLoadsCleanly(t *testing.T) {
	cfg, err := ghconn.LoadConfig("config.example.json")
	if err != nil {
		t.Fatalf("LoadConfig(config.example.json) failed: %v", err)
	}
	if !cfg.IsDryRun() {
		t.Fatal("config.example.json must default dry_run to true")
	}
	if cfg.IsAutoMention() {
		t.Fatal("config.example.json must default auto_mention to false")
	}
	if cfg.AccountID != "github-gh" || len(cfg.Targets) != 1 || cfg.Targets[0].ContainerID != "github:example-org--example-repo" {
		t.Fatalf("unexpected example config: %+v", cfg)
	}
}

func TestRunOnceSkipRelayJSONAndHumanOutput(t *testing.T) {
	cfg := ghconn.Config{
		ListenAddr: "127.0.0.1:0",
		RelayURL:   "http://127.0.0.1:18080",
		StateDir:   t.TempDir(),
		Targets: []ghconn.TargetConfig{
			{ContainerID: "github:example-org--example-repo", Enabled: true},
		},
	}
	drv := &stubDriver{
		items: []ghconn.Item{
			{
				ID:          "issue-42",
				ItemKind:    "issue",
				Owner:       "example-org",
				Repo:        "example-repo",
				IssueNumber: 42,
				IssueTitle:  "Example title",
				SenderLogin: "alice",
				Content:     "[Issue #42] Example title\n\nBody text",
				CreatedAtMS: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC).UnixMilli(),
				UpdatedAtMS: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC).UnixMilli(),
			},
		},
	}
	conn, err := ghconn.NewConnector(cfg, drv)
	if err != nil {
		t.Fatalf("NewConnector failed: %v", err)
	}

	var jsonBuf bytes.Buffer
	if err := runOnce(context.Background(), conn, ghconn.PollOptions{SkipRelay: true}, true, true, &jsonBuf); err != nil {
		t.Fatalf("runOnce JSON failed: %v", err)
	}
	var parsed struct {
		Report ghconn.PollReport `json:"report"`
		Items  []ghconn.Item     `json:"items"`
		Error  string            `json:"error"`
	}
	if err := json.Unmarshal(jsonBuf.Bytes(), &parsed); err != nil {
		t.Fatalf("decode runOnce JSON: %v", err)
	}
	if parsed.Report.TargetsPolled != 1 || parsed.Report.ItemsFetched != 1 || parsed.Report.Forwarded != 0 || len(parsed.Items) != 1 || parsed.Items[0].ID != "issue-42" {
		t.Fatalf("unexpected JSON output: %+v", parsed)
	}

	var textBuf bytes.Buffer
	if err := runOnce(context.Background(), conn, ghconn.PollOptions{SkipRelay: true}, true, false, &textBuf); err != nil {
		t.Fatalf("runOnce human output failed: %v", err)
	}
	if !strings.Contains(textBuf.String(), "example-org/example-repo#42") || !strings.Contains(textBuf.String(), "issue-42") {
		t.Fatalf("unexpected human summary: %q", textBuf.String())
	}
}
