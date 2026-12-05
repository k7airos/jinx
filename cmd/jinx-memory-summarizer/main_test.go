package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jinx/internal/memorysummarizer"
)

func TestCLICheckConfigAndOnceEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	historyDir := filepath.Join(tmp, "history")
	memoryDir := filepath.Join(tmp, "memory")
	if err := os.MkdirAll(historyDir, 0700); err != nil {
		t.Fatal(err)
	}

	day := "2026-12-04"
	base := time.Date(2026, 12, 4, 11, 0, 0, 0, time.Local)
	var lines []string
	for i := 0; i < 15; i++ {
		rec := memorysummarizer.HistoryRecord{
			ID:         fmt.Sprintf("c%d", i),
			Timestamp:  base.Add(time.Duration(i*5) * time.Minute).UnixMilli(),
			SenderName: fmt.Sprintf("User%d", i%3),
			SenderID:   fmt.Sprintf("u%d", i%3),
			Type:       1,
			Content:    fmt.Sprintf("CLI 测试消息 %d：决定周六上线文件记忆插件并关闭常驻向量服务", i),
			GroupID:    "200@chatroom",
		}
		b, _ := json.Marshal(rec)
		lines = append(lines, string(b))
	}
	if err := os.WriteFile(filepath.Join(historyDir, "200_"+day+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			TraceID string `json:"traceId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if strings.HasPrefix(body.TraceID, "l1-") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"text": `{"tone_and_register":"自然简洁","length_and_density":"短句为主","cadence_and_silence":"水聊输出 NONE","do_rules":["直接给答案"],"observed_evidence":[{"kind":"do_rule","text":"直接给答案","speakers":["User0","User1","User2"]}]}`,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"text": `{"items":[{"category":"decision","summary":"周六上线文件记忆插件并关闭常驻向量服务"}]}`,
		})
	}))
	defer srv.Close()

	cfgPath := filepath.Join(tmp, "config.json")
	cfgJSON := fmt.Sprintf(`{
		"history_dir": %q,
		"memory_dir": %q,
		"llm": {
			"provider": "jinx_agent",
			"base_url": %q,
			"model": "group/cheap-first"
		}
	}`, historyDir, memoryDir, srv.URL)
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0600); err != nil {
		t.Fatal(err)
	}

	// 1. -check-config succeeds
	var outBuf, errBuf bytes.Buffer
	if code := run([]string{"-config", cfgPath, "-check-config"}, &outBuf, &errBuf); code != 0 {
		t.Fatalf("-check-config exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(outBuf.String(), "config OK") {
		t.Fatalf("unexpected check-config output: %s", outBuf.String())
	}

	// 2. -once and -daemon together rejected
	outBuf.Reset()
	errBuf.Reset()
	if code := run([]string{"-config", cfgPath, "-once", "-daemon"}, &outBuf, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for -once -daemon, got %d", code)
	}

	// 3. -once -date ... -force-layer1 generates full layout
	outBuf.Reset()
	errBuf.Reset()
	if code := run([]string{"-config", cfgPath, "-once", "-date", day, "-force-layer1"}, &outBuf, &errBuf); code != 0 {
		t.Fatalf("-once exit=%d stderr=%s", code, errBuf.String())
	}
	for _, rel := range []string{
		"200/manifest.json",
		"200/memory.md",
		"200/layer1/persona.md",
		"200/layer1/persona.json",
		"200/layer2/daily/" + day + ".md",
	} {
		p := filepath.Join(memoryDir, rel)
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("missing generated file %s: %v", rel, err)
		}
		if fi.Mode().Perm() != 0600 {
			t.Fatalf("file %s perm = %o, want 0600", rel, fi.Mode().Perm())
		}
	}
}
