package dispatcher

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"jinx/internal/contracts"
)

func writeMemoryFixture(t *testing.T, root, groupID, relPath, content string, perm os.FileMode) string {
	t.Helper()
	full := filepath.Join(root, contracts.SanitizeProfileSuffix(groupID), relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(full, perm); err != nil {
		t.Fatal(err)
	}
	return full
}

func TestMemoryLoaderSymlinkUnsafePermissionsAndFailOpen(t *testing.T) {
	memRoot := t.TempDir()
	loader := newMemoryLoader()

	// Missing directory / files fail open cleanly.
	if got := loader.Load(filepath.Join(memRoot, "missing"), groupA, memoryLoadOptions{}); got.Layer1 != "" || got.Layer2 != "" {
		t.Fatalf("missing memory dir must fail open, got %+v", got)
	}
	if got := loader.Load(memRoot, "../etc/passwd", memoryLoadOptions{}); got.Layer1 != "" || got.Layer2 != "" {
		t.Fatalf("invalid group id must fail open, got %+v", got)
	}

	// Valid 0600 Layer 1 and daily file.
	personaPath := writeMemoryFixture(t, memRoot, groupA, "layer1/persona.md", "语气轻松简短，不用官腔", 0600)
	writeMemoryFixture(t, memRoot, groupA, "layer2/daily/2026-12-05.md", "- [decision] 周五发布 1.2 版本", 0600)

	// Unsafe 0644 daily file and symlink daily file must be skipped while valid files still load.
	writeMemoryFixture(t, memRoot, groupA, "layer2/daily/2026-12-04.md", "- [fact] 不安全权限文件", 0644)
	outside := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(outside, []byte("- [fact] 外部机密内容"), 0600); err != nil {
		t.Fatal(err)
	}
	symDaily := filepath.Join(memRoot, contracts.SanitizeProfileSuffix(groupA), "layer2/daily/2026-12-03.md")
	if err := os.Symlink(outside, symDaily); err != nil {
		t.Fatal(err)
	}
	// Corrupt non-UTF8 daily file must be skipped fail-open.
	writeMemoryFixture(t, memRoot, groupA, "layer2/daily/2026-12-02.md", string([]byte{0xff, 0xfe, 0x00, 0x01}), 0600)
	// Oversized file (>64KB) must be skipped fail-open.
	writeMemoryFixture(t, memRoot, groupA, "layer2/daily/2026-12-01.md", strings.Repeat("a", maxMemoryFileBytes+16), 0600)

	got := loader.Load(memRoot, groupA, memoryLoadOptions{WindowDays: 7})
	if got.Layer1 != "语气轻松简短，不用官腔" {
		t.Fatalf("Layer1 = %q, want valid persona", got.Layer1)
	}
	if !strings.Contains(got.Layer2, "周五发布 1.2 版本") {
		t.Fatalf("Layer2 missing valid daily memory: %q", got.Layer2)
	}
	for _, forbidden := range []string{"不安全权限文件", "外部机密内容"} {
		if strings.Contains(got.Layer2, forbidden) {
			t.Fatalf("Layer2 loaded unsafe/symlinked file (%s): %q", forbidden, got.Layer2)
		}
	}

	// Second read without file changes hits stat cache (zero additional disk reads).
	readsBefore := loader.diskReads.Load()
	hitsBefore := loader.cacheHits.Load()
	got2 := loader.Load(memRoot, groupA, memoryLoadOptions{WindowDays: 7})
	if got2 != got {
		t.Fatalf("cached load mismatch: %+v vs %+v", got2, got)
	}
	if loader.diskReads.Load() != readsBefore || loader.cacheHits.Load() <= hitsBefore {
		t.Fatalf("expected stat cache hit: reads %d->%d hits %d->%d", readsBefore, loader.diskReads.Load(), hitsBefore, loader.cacheHits.Load())
	}

	// Atomic rename replacement invalidates stat cache (new inode).
	tmp := personaPath + ".tmp"
	if err := os.WriteFile(tmp, []byte("更新后的群聊风格"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, personaPath); err != nil {
		t.Fatal(err)
	}
	got3 := loader.Load(memRoot, groupA, memoryLoadOptions{WindowDays: 7})
	if got3.Layer1 != "更新后的群聊风格" {
		t.Fatalf("atomic rename did not refresh stat cache: got %q", got3.Layer1)
	}

	// Chmodding cached persona.md to 0644 immediately evicts and rejects it.
	if err := os.Chmod(personaPath, 0644); err != nil {
		t.Fatal(err)
	}
	got4 := loader.Load(memRoot, groupA, memoryLoadOptions{WindowDays: 7})
	if got4.Layer1 != "" {
		t.Fatalf("expected 0644 persona.md to be rejected after chmod, got %q", got4.Layer1)
	}

	// Replacing persona.md with a symlink must be rejected.
	if err := os.Remove(personaPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, personaPath); err != nil {
		t.Fatal(err)
	}
	got5 := loader.Load(memRoot, groupA, memoryLoadOptions{WindowDays: 7})
	if got5.Layer1 != "" {
		t.Fatalf("expected symlink persona.md to be rejected, got %q", got5.Layer1)
	}

	// Symlinked layer1 directory must be rejected.
	symGroupRoot := t.TempDir()
	realLayer1 := filepath.Join(t.TempDir(), "real-layer1")
	if err := os.MkdirAll(realLayer1, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realLayer1, "persona.md"), []byte("不应通过符号链接目录读取"), 0600); err != nil {
		t.Fatal(err)
	}
	symGroupDir := filepath.Join(symGroupRoot, contracts.SanitizeProfileSuffix(groupA))
	if err := os.MkdirAll(symGroupDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realLayer1, filepath.Join(symGroupDir, "layer1")); err != nil {
		t.Fatal(err)
	}
	if gotSymDir := loader.Load(symGroupRoot, groupA, memoryLoadOptions{}); gotSymDir.Layer1 != "" {
		t.Fatalf("expected symlinked layer1 dir to be rejected, got %q", gotSymDir.Layer1)
	}

	// Group/world-writable memory_dir must be rejected fail-open.
	writableRoot := t.TempDir()
	writeMemoryFixture(t, writableRoot, groupA, "layer1/persona.md", "不应读取", 0600)
	if err := os.Chmod(writableRoot, 0777); err != nil {
		t.Fatal(err)
	}
	if got6 := loader.Load(writableRoot, groupA, memoryLoadOptions{}); got6.Layer1 != "" || got6.Layer2 != "" {
		t.Fatalf("expected world-writable memory_dir to be rejected, got %+v", got6)
	}
}

func TestMemoryLoaderLayer1CapAndSupportModeGuard(t *testing.T) {
	memRoot := t.TempDir()
	loader := newMemoryLoader()

	longPersona := strings.Repeat("风", maxLayer1Runes+250)
	writeMemoryFixture(t, memRoot, supportGroup, "layer1/persona.md", longPersona, 0600)
	writeMemoryFixture(t, memRoot, supportGroup, "layer2/daily/2026-12-05.md", "- [fact] 用户反馈集中在大纲导出", 0600)

	normal := loader.Load(memRoot, supportGroup, memoryLoadOptions{WindowDays: 7, SupportMode: false})
	if gotRunes := utf8.RuneCountInString(normal.Layer1); gotRunes != maxLayer1Runes {
		t.Fatalf("Layer1 runes = %d, want cap %d", gotRunes, maxLayer1Runes)
	}

	// SupportMode suppresses Layer 1 completely while keeping Layer 2 available.
	sup := loader.Load(memRoot, supportGroup, memoryLoadOptions{WindowDays: 7, SupportMode: true})
	if sup.Layer1 != "" {
		t.Fatalf("SupportMode must suppress Layer 1 persona, got %q", sup.Layer1)
	}
	if !strings.Contains(sup.Layer2, "大纲导出") {
		t.Fatalf("SupportMode should still allow Layer 2 read-only background, got %q", sup.Layer2)
	}
}

func TestMemoryLoaderLayer2SlidingWindowAndIDFTruncationUnderBudget(t *testing.T) {
	memRoot := t.TempDir()
	loader := newMemoryLoader()

	// Create 8 daily files (newest-first: Dec 08 down to Dec 01) + 2 weekly archives.
	// Latest 2 days (Dec 08, Dec 07) total ~1,200 runes.
	day8 := "- [decision] 最新第一天核心决议A：" + strings.Repeat("甲", 240) + "\n- [fact] 最新第一天事实B：" + strings.Repeat("乙", 240)
	day7 := "- [decision] 最新第二天核心决议C：" + strings.Repeat("丙", 240) + "\n- [fact] 最新第二天事实D：" + strings.Repeat("丁", 240)
	writeMemoryFixture(t, memRoot, groupA, "layer2/daily/2026-12-08.md", day8, 0600)
	writeMemoryFixture(t, memRoot, groupA, "layer2/daily/2026-12-07.md", day7, 0600)

	// Days 3..7 (Dec 06..Dec 02): mostly bulky unrelated entries, plus one highly relevant
	// entry on Dec 03 (day 6) about "ClickHouse 分片压缩配置".
	for _, day := range []string{"2026-12-06", "2026-12-05", "2026-12-04", "2026-12-02"} {
		body := fmt.Sprintf("- [topic] %s 日常闲聊讨论记录：%s\n- [fact] %s 常规环境巡检记录：%s",
			day, strings.Repeat("闲", 220), day, strings.Repeat("巡", 220))
		writeMemoryFixture(t, memRoot, groupA, "layer2/daily/"+day+".md", body, 0600)
	}
	day3Body := "- [topic] 2026-12-03 普通流水账：" + strings.Repeat("水", 220) +
		"\n- [decision] 2026-12-03 ClickHouse 分片压缩配置改用 ZSTD level 3，磁盘节省 40%"
	writeMemoryFixture(t, memRoot, groupA, "layer2/daily/2026-12-03.md", day3Body, 0600)

	// Day 8 (Dec 01) falls outside default windowDays=7.
	writeMemoryFixture(t, memRoot, groupA, "layer2/daily/2026-12-01.md", "- [fact] ClickHouse 超出七天窗口的旧条目", 0600)

	// Weekly archives: W49 (latest) should be considered, W48 (older) ignored.
	writeMemoryFixture(t, memRoot, groupA, "layer2/archive/weekly-2026-W49.md",
		"- [fact] 每周归档：ClickHouse 副本同步延迟告警阈值定为 30 秒\n- [preference] 每周归档杂项："+strings.Repeat("杂", 220), 0600)
	writeMemoryFixture(t, memRoot, groupA, "layer2/archive/weekly-2026-W48.md",
		"- [fact] 更早周归档 ClickHouse 不应被读取", 0600)

	got := loader.Load(memRoot, groupA, memoryLoadOptions{
		WindowDays: 7,
		QueryTexts: []string{"请问 ClickHouse 分片压缩和副本同步延迟怎么配？"},
	})

	gotRunes := utf8.RuneCountInString(got.Layer2)
	if gotRunes == 0 || gotRunes > maxLayer2Runes {
		t.Fatalf("Layer2 runes = %d, must be in (0, %d]", gotRunes, maxLayer2Runes)
	}
	// Latest 2 days must remain completely intact.
	if !strings.Contains(got.Layer2, "最新第一天核心决议A") || !strings.Contains(got.Layer2, "最新第一天事实B") ||
		!strings.Contains(got.Layer2, "最新第二天核心决议C") || !strings.Contains(got.Layer2, "最新第二天事实D") {
		t.Fatalf("latest 2 daily files were not preserved intact: %s", got.Layer2)
	}
	// High-relevance older entries (Day 6 + latest weekly archive) must be selected via IDF.
	if !strings.Contains(got.Layer2, "ClickHouse 分片压缩配置改用 ZSTD level 3") {
		t.Fatalf("IDF scorer failed to select relevant Day 6 entry: %s", got.Layer2)
	}
	if !strings.Contains(got.Layer2, "ClickHouse 副本同步延迟告警阈值定为 30 秒") {
		t.Fatalf("IDF scorer failed to select relevant weekly archive entry: %s", got.Layer2)
	}
	// Day 8 (outside windowDays=7) and older weekly W48 must not appear.
	if strings.Contains(got.Layer2, "超出七天窗口的旧条目") || strings.Contains(got.Layer2, "更早周归档") {
		t.Fatalf("out-of-window daily or older weekly leaked into Layer2: %s", got.Layer2)
	}

	// Verify windowDays=14 includes Dec 01 when within window.
	got14 := loader.Load(memRoot, groupA, memoryLoadOptions{
		WindowDays: 20, // clamped to 14
		QueryTexts: []string{"ClickHouse 超出七天窗口"},
	})
	if utf8.RuneCountInString(got14.Layer2) > maxLayer2Runes {
		t.Fatalf("Layer2 exceeded cap on 14-day window: %d", utf8.RuneCountInString(got14.Layer2))
	}
	if !strings.Contains(got14.Layer2, "超出七天窗口的旧条目") {
		t.Fatalf("expected 14-day window to include Dec 01 relevant entry: %s", got14.Layer2)
	}
}

func TestBuildPromptPartsDualSlotMemoryInjectionAndHierarchy(t *testing.T) {
	memRoot := t.TempDir()
	kbFile := filepath.Join(t.TempDir(), "kb.md")
	if err := os.WriteFile(kbFile, []byte("KB_OFFICIAL_FACT_SENTINEL"), 0600); err != nil {
		t.Fatal(err)
	}
	writeMemoryFixture(t, memRoot, groupA, "layer1/persona.md", "LAYER1_PERSONA_SENTINEL：短句自然回应", 0600)
	writeMemoryFixture(t, memRoot, groupA, "layer2/daily/2026-12-05.md", "- [decision] LAYER2_DAILY_SENTINEL：下周二切流", 0600)
	writeMemoryFixture(t, memRoot, groupA, "layer2/archive/weekly-2026-W49.md", "- [fact] LAYER2_WEEKLY_SENTINEL：生产集群在东京", 0600)

	cfg := testConfig()
	cfg.localPolicy = &localPolicy{
		Version:   1,
		MemoryDir: memRoot,
		KnowledgeBases: map[string]knowledgeBasePolicy{
			"docs": {Files: []string{kbFile}},
		},
	}
	rule := cfg.Rules.GroupRules[groupA]
	rule.Scenario = "tech_community"
	rule.KnowledgeBases = []string{"docs"}
	rule.MemoryEnabled = false
	cfg.Rules.GroupRules[groupA] = rule
	if err := cfg.normalizeAndValidate(); err != nil {
		t.Fatal(err)
	}

	msg := testMessage(groupA, "mem-1")
	msg.Content = "东京集群下周二切流准备好了吗"

	// 1. MemoryEnabled == false -> zero memory injected.
	resolvedOff, _ := cfg.route(groupA)
	sysOff, usrOff := buildPromptParts(batch{GroupID: groupA, Messages: []RelayMessage{msg}, Rule: resolvedOff, Config: cfg})
	if strings.Contains(sysOff, "LAYER1_PERSONA_SENTINEL") || strings.Contains(usrOff, "LAYER2_DAILY_SENTINEL") || strings.Contains(sysOff, memoryLayer1Header) || strings.Contains(usrOff, memoryLayer2Header) {
		t.Fatalf("memory injected while MemoryEnabled=false")
	}

	// 2. MemoryEnabled == true -> Layer 1 in systemPrompt (after scenario & KB), Layer 2 in userPrompt (before JSON).
	rule.MemoryEnabled = true
	cfg.Rules.GroupRules[groupA] = rule
	resolvedOn, _ := cfg.route(groupA)
	if resolvedOn.MemoryWindowDays != defaultMemoryWindowDays {
		t.Fatalf("default MemoryWindowDays = %d, want %d", resolvedOn.MemoryWindowDays, defaultMemoryWindowDays)
	}
	sysOn, usrOn := buildPromptParts(batch{GroupID: groupA, Messages: []RelayMessage{msg}, Rule: resolvedOn, Config: cfg})

	if !strings.Contains(sysOn, memoryLayer1Header) || !strings.Contains(sysOn, "LAYER1_PERSONA_SENTINEL") {
		t.Fatalf("systemPrompt missing Layer 1 persona: %s", sysOn)
	}
	if strings.Contains(sysOn, "LAYER2_DAILY_SENTINEL") || strings.Contains(sysOn, "LAYER2_WEEKLY_SENTINEL") || strings.Contains(sysOn, memoryLayer2Header) {
		t.Fatalf("Layer 2 leaked into systemPrompt: %s", sysOn)
	}
	// Verify ordering in systemPrompt: coreSafetyRules -> scenario -> mountedKnowledge -> Layer 1.
	idxSafety := strings.Index(sysOn, "明确受话人优先")
	idxScenario := strings.Index(sysOn, "【场景策略：技术交流】")
	idxKB := strings.Index(sysOn, "KB_OFFICIAL_FACT_SENTINEL")
	idxLayer1 := strings.Index(sysOn, memoryLayer1Header)
	if !(idxSafety >= 0 && idxScenario > idxSafety && idxKB > idxScenario && idxLayer1 > idxKB) {
		t.Fatalf("systemPrompt hierarchy wrong: safety=%d scenario=%d kb=%d layer1=%d", idxSafety, idxScenario, idxKB, idxLayer1)
	}

	// Verify Layer 2 is in userPrompt strictly before 聊天数据 JSON, and Layer 1 is NOT in userPrompt.
	if strings.Contains(usrOn, "LAYER1_PERSONA_SENTINEL") || strings.Contains(usrOn, memoryLayer1Header) {
		t.Fatalf("Layer 1 leaked into userPrompt: %s", usrOn)
	}
	idxLayer2 := strings.Index(usrOn, memoryLayer2Header)
	idxJSON := strings.Index(usrOn, "聊天数据 JSON：")
	if idxLayer2 < 0 || idxJSON <= idxLayer2 || !strings.Contains(usrOn, "LAYER2_DAILY_SENTINEL") || !strings.Contains(usrOn, "LAYER2_WEEKLY_SENTINEL") {
		t.Fatalf("userPrompt missing Layer 2 before JSON: layer2=%d json=%d usr=%s", idxLayer2, idxJSON, usrOn)
	}

	// 3. SupportMode == true suppresses Layer 1 in systemPrompt, keeps Layer 2 in userPrompt.
	supCfg := supportTestConfig()
	supCfg.localPolicy.MemoryDir = memRoot
	writeMemoryFixture(t, memRoot, supportGroup, "layer1/persona.md", "SUPPORT_LAYER1_MUST_NOT_APPEAR", 0600)
	writeMemoryFixture(t, memRoot, supportGroup, "layer2/daily/2026-12-05.md", "- [fact] SUPPORT_LAYER2_ALLOWED", 0600)
	supRule := supCfg.Rules.GroupRules[supportGroup]
	supRule.MemoryEnabled = true
	supCfg.Rules.GroupRules[supportGroup] = supRule
	resolvedSup, _ := supCfg.route(supportGroup)
	supMsg := testMessage(supportGroup, "sup-mem-1")
	supMsg.Content = "请问导出功能支持 Markdown 吗"
	sysSup, usrSup := buildPromptParts(batch{GroupID: supportGroup, Messages: []RelayMessage{supMsg}, Rule: resolvedSup, Config: supCfg})
	if strings.Contains(sysSup, "SUPPORT_LAYER1_MUST_NOT_APPEAR") || strings.Contains(sysSup, memoryLayer1Header) {
		t.Fatalf("SupportMode leaked Layer 1 into systemPrompt: %s", sysSup)
	}
	if !strings.Contains(usrSup, "SUPPORT_LAYER2_ALLOWED") || !strings.Contains(usrSup, memoryLayer2Header) {
		t.Fatalf("SupportMode missing Layer 2 in userPrompt: %s", usrSup)
	}
}

func TestLocalPolicyMemoryDirValidationAndNoAPILeak(t *testing.T) {
	memRoot := t.TempDir()
	cfg := supportTestConfig()
	cfg.localPolicy.MemoryDir = memRoot
	cfg.localPolicy.HistoryKeepDays = 10

	// Validation checks on localPolicy.MemoryDir and HistoryKeepDays (including JSON round-trip).
	if err := cfg.localPolicy.validate(); err != nil {
		t.Fatalf("valid memory_dir rejected: %v", err)
	}
	policyPath := writeTestPolicy(t, cfg.localPolicy)
	loadedPolicy, err := loadLocalPolicy(policyPath)
	if err != nil || loadedPolicy.MemoryDir != memRoot || loadedPolicy.HistoryKeepDays != 10 {
		t.Fatalf("loadLocalPolicy failed to preserve memory_dir/history_keep_days: %+v err=%v", loadedPolicy, err)
	}
	// Non-existent absolute directory is allowed (fail-open until summarizer creates it).
	cfg.localPolicy.MemoryDir = filepath.Join(memRoot, "not-yet-created")
	if err := cfg.localPolicy.validate(); err != nil {
		t.Fatalf("non-existent absolute memory_dir rejected: %v", err)
	}
	// Relative path must fail.
	cfg.localPolicy.MemoryDir = "relative/memory"
	if err := cfg.localPolicy.validate(); err == nil {
		t.Fatal("relative memory_dir accepted")
	}
	// Symlink memory_dir must fail.
	symDir := filepath.Join(t.TempDir(), "mem-link")
	if err := os.Symlink(memRoot, symDir); err != nil {
		t.Fatal(err)
	}
	cfg.localPolicy.MemoryDir = symDir
	if err := cfg.localPolicy.validate(); err == nil {
		t.Fatal("symlink memory_dir accepted")
	}
	// Regular file as memory_dir must fail.
	regFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(regFile, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.localPolicy.MemoryDir = regFile
	if err := cfg.localPolicy.validate(); err == nil {
		t.Fatal("regular file memory_dir accepted")
	}
	// Group/world-writable memory_dir must fail.
	writable := t.TempDir()
	if err := os.Chmod(writable, 0777); err != nil {
		t.Fatal(err)
	}
	cfg.localPolicy.MemoryDir = writable
	if err := cfg.localPolicy.validate(); err == nil {
		t.Fatal("world-writable memory_dir accepted")
	}
	// Negative history_keep_days must fail; out-of-range positive values clamp to 2..30.
	cfg.localPolicy.MemoryDir = memRoot
	cfg.localPolicy.HistoryKeepDays = -1
	if err := cfg.localPolicy.validate(); err == nil {
		t.Fatal("negative history_keep_days accepted")
	}
	cfg.localPolicy.HistoryKeepDays = 1
	if err := cfg.localPolicy.validate(); err != nil || cfg.localPolicy.HistoryKeepDays != 2 {
		t.Fatalf("expected history_keep_days=1 to clamp to 2, got %d err=%v", cfg.localPolicy.HistoryKeepDays, err)
	}
	cfg.localPolicy.HistoryKeepDays = 99
	if err := cfg.localPolicy.validate(); err != nil || cfg.localPolicy.HistoryKeepDays != 30 {
		t.Fatalf("expected history_keep_days=99 to clamp to 30, got %d err=%v", cfg.localPolicy.HistoryKeepDays, err)
	}

	// Negative GroupRule.MemoryWindowDays fails validation; >14 clamps to 14 on resolve.
	badCfg := testConfig()
	badRule := badCfg.Rules.GroupRules[groupA]
	badRule.MemoryWindowDays = -2
	badCfg.Rules.GroupRules[groupA] = badRule
	if err := badCfg.normalizeAndValidate(); err == nil {
		t.Fatal("negative memory_window_days accepted")
	}
	badRule.MemoryWindowDays = 30
	badCfg.Rules.GroupRules[groupA] = badRule
	if err := badCfg.normalizeAndValidate(); err != nil {
		t.Fatalf("memory_window_days=30 should clamp cleanly, got err=%v", err)
	}
	if r, _ := badCfg.route(groupA); r.MemoryWindowDays != 14 {
		t.Fatalf("resolved MemoryWindowDays = %d, want clamped 14", r.MemoryWindowDays)
	}

	// Ensure memory_dir is NEVER leaked in /api/config, /api/catalog, or /api/trace/config-snapshots/.
	secretDir := filepath.Join(t.TempDir(), "SECRET_MEMORY_DIR_SENTINEL")
	if err := os.MkdirAll(secretDir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg.localPolicy.MemoryDir = secretDir
	cfg.localPolicy.HistoryKeepDays = 10
	r := cfg.Rules.GroupRules[groupA]
	r.MemoryEnabled = true
	r.MemoryWindowDays = 5
	cfg.Rules.GroupRules[groupA] = r

	d := newTestDispatcher(t, cfg)
	b := batch{GroupID: groupA, Config: d.cfg, Rule: d.cfg.resolveRule(groupA, d.cfg.Rules.GroupRules[groupA]), Policy: policyID(d.cfg)}
	d.mu.Lock()
	snapshotID, err := d.retainConfigSnapshotLocked(b, time.Now())
	d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	for _, endpoint := range []string{"/api/config", "/api/catalog", "/api/trace/config-snapshots/" + snapshotID} {
		rec := httptest.NewRecorder()
		d.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+endpoint, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d", endpoint, rec.Code)
		}
		body := rec.Body.String()
		for _, secret := range []string{"SECRET_MEMORY_DIR_SENTINEL", "memory_dir", "history_keep_days"} {
			if strings.Contains(body, secret) {
				t.Fatalf("endpoint %s leaked %q: %s", endpoint, secret, body)
			}
		}
	}

	// Verify /api/config exposes logical memory_enabled toggle cleanly.
	rec := httptest.NewRecorder()
	d.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/config", nil))
	var out Config
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Rules.GroupRules[groupA].MemoryEnabled || out.Rules.GroupRules[groupA].MemoryWindowDays != 5 {
		t.Fatalf("expected logical memory fields on GroupRule, got %+v", out.Rules.GroupRules[groupA])
	}
}
