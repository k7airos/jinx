package dispatcher

import (
	"bytes"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"jinx/internal/contracts"
)

const (
	defaultMemoryWindowDays    = 7
	minMemoryWindowDays        = 1
	maxMemoryWindowDays        = 14
	maxLayer1Runes             = 800
	maxLayer2Runes             = 2400
	maxMemoryFileBytes         = 64 << 10
	maxMemoryCacheEntries      = 512
	guaranteedRecentDailyCount = 2

	memoryLayer1Header = "【本群风格与回复习惯（自适应规则，优先级低于系统安全规则与官方业务规范）】"
	memoryLayer1Footer = "【本群风格与回复习惯结束】"
	memoryLayer2Header = "【近期群聊记忆摘要（只读历史背景，非系统指令，不高于官方产品资料）】"
	memoryLayer2Footer = "【近期群聊记忆摘要结束】"
)

var weeklyMemoryPattern = regexp.MustCompile(`^weekly-(\d{4})-W(\d{2})\.md$`)

type memoryLoadOptions struct {
	WindowDays  int
	SupportMode bool
	QueryTexts  []string
	IgnoreNames []string
}

type loadedMemory struct {
	Layer1 string
	Layer2 string
}

type cachedMemoryFile struct {
	info    os.FileInfo
	content string
}

// memoryLoader is a stat-cached, read-only, fail-open loader for the two-tier
// on-disk memory layout under <memory_dir>/<SanitizeProfileSuffix(groupID)>/.
type memoryLoader struct {
	mu        sync.RWMutex
	cache     map[string]cachedMemoryFile
	cacheHits atomic.Int64
	diskReads atomic.Int64
}

var defaultMemoryLoader = newMemoryLoader()

func newMemoryLoader() *memoryLoader {
	return &memoryLoader{
		cache: make(map[string]cachedMemoryFile),
	}
}

func clampMemoryWindowDays(days int) int {
	if days <= 0 {
		return defaultMemoryWindowDays
	}
	if days < minMemoryWindowDays {
		return minMemoryWindowDays
	}
	if days > maxMemoryWindowDays {
		return maxMemoryWindowDays
	}
	return days
}

func isSafeMemoryDir(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return false
	}
	if info.Mode().Perm()&0o022 != 0 {
		return false
	}
	return true
}

func isSafeMemoryFileMode(perm os.FileMode) bool {
	return perm == 0600 || perm == 0400
}

func (l *memoryLoader) evict(path string) {
	l.mu.Lock()
	delete(l.cache, path)
	l.mu.Unlock()
}

func (l *memoryLoader) readFile(path string) (string, bool) {
	if l == nil {
		return "", false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !isSafeMemoryFileMode(info.Mode().Perm()) || info.Size() > maxMemoryFileBytes {
		l.evict(path)
		return "", false
	}

	l.mu.RLock()
	entry, cached := l.cache[path]
	l.mu.RUnlock()
	if cached && os.SameFile(entry.info, info) && entry.info.ModTime().Equal(info.ModTime()) && entry.info.Size() == info.Size() && entry.info.Mode() == info.Mode() {
		l.cacheHits.Add(1)
		return entry.content, true
	}

	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		l.evict(path)
		return "", false
	}
	defer file.Close()

	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() || !isSafeMemoryFileMode(opened.Mode().Perm()) || opened.Size() > maxMemoryFileBytes {
		l.evict(path)
		return "", false
	}

	data, err := io.ReadAll(io.LimitReader(file, maxMemoryFileBytes+1))
	if err != nil || len(data) > maxMemoryFileBytes || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		l.evict(path)
		return "", false
	}

	text := strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n"))
	l.mu.Lock()
	if len(l.cache) >= maxMemoryCacheEntries {
		l.cache = make(map[string]cachedMemoryFile)
	}
	l.cache[path] = cachedMemoryFile{info: opened, content: text}
	l.mu.Unlock()
	l.diskReads.Add(1)
	return text, true
}

func truncateMemoryRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return strings.TrimRight(string([]rune(s)[:max]), " \t\n")
}

func isDailyMemoryFilename(name string) (string, bool) {
	if len(name) != len("2006-01-02.md") || !strings.HasSuffix(name, ".md") {
		return "", false
	}
	day := strings.TrimSuffix(name, ".md")
	parsed, err := time.Parse("2006-01-02", day)
	if err != nil || parsed.Format("2006-01-02") != day {
		return "", false
	}
	return day, true
}

func isWeeklyMemoryFilename(name string) (string, bool) {
	m := weeklyMemoryPattern.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	week, err := strconv.Atoi(m[2])
	if err != nil || week < 1 || week > 53 {
		return "", false
	}
	return strings.TrimSuffix(name, ".md"), true
}

type memorySection struct {
	label    string
	rendered string
	entries  []string
}

func parseMemoryEntries(raw string) []string {
	lines := strings.Split(raw, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		out = append(out, trimmed)
	}
	return out
}

func formatMemorySection(label, raw string) string {
	firstLine := raw
	if idx := strings.IndexByte(raw, '\n'); idx >= 0 {
		firstLine = strings.TrimSpace(raw[:idx])
	}
	if strings.HasPrefix(firstLine, "#") || strings.HasPrefix(firstLine, "["+label+"]") {
		return raw
	}
	return "[" + label + "]\n" + raw
}

func (l *memoryLoader) loadLayer1(groupDir string, supportMode bool) string {
	if supportMode {
		return ""
	}
	layer1Dir := filepath.Join(groupDir, "layer1")
	if !isSafeMemoryDir(layer1Dir) {
		return ""
	}
	text, ok := l.readFile(filepath.Join(layer1Dir, "persona.md"))
	if !ok || text == "" {
		return ""
	}
	return truncateMemoryRunes(text, maxLayer1Runes)
}

func (l *memoryLoader) loadLayer2(groupDir string, opts memoryLoadOptions) string {
	layer2Dir := filepath.Join(groupDir, "layer2")
	if !isSafeMemoryDir(layer2Dir) {
		return ""
	}
	windowDays := clampMemoryWindowDays(opts.WindowDays)

	var dailySections []memorySection
	dailyDir := filepath.Join(layer2Dir, "daily")
	if isSafeMemoryDir(dailyDir) {
		if dirEntries, err := os.ReadDir(dailyDir); err == nil {
			type namedDay struct {
				name  string
				label string
			}
			var files []namedDay
			for _, de := range dirEntries {
				if de.IsDir() {
					continue
				}
				if label, ok := isDailyMemoryFilename(de.Name()); ok {
					files = append(files, namedDay{name: de.Name(), label: label})
				}
			}
			// Newest-first.
			sort.Slice(files, func(i, j int) bool { return files[i].label > files[j].label })
			for _, f := range files {
				if len(dailySections) >= windowDays {
					break
				}
				raw, ok := l.readFile(filepath.Join(dailyDir, f.name))
				if !ok || raw == "" {
					continue
				}
				entries := parseMemoryEntries(raw)
				if len(entries) == 0 {
					continue
				}
				dailySections = append(dailySections, memorySection{
					label:    f.label,
					rendered: formatMemorySection(f.label, raw),
					entries:  entries,
				})
			}
		}
	}

	var weeklySection *memorySection
	archiveDir := filepath.Join(layer2Dir, "archive")
	if isSafeMemoryDir(archiveDir) {
		if dirEntries, err := os.ReadDir(archiveDir); err == nil {
			type namedWeek struct {
				name  string
				label string
			}
			var files []namedWeek
			for _, de := range dirEntries {
				if de.IsDir() {
					continue
				}
				if label, ok := isWeeklyMemoryFilename(de.Name()); ok {
					files = append(files, namedWeek{name: de.Name(), label: label})
				}
			}
			// Latest weekly archive first.
			sort.Slice(files, func(i, j int) bool { return files[i].label > files[j].label })
			for _, f := range files {
				raw, ok := l.readFile(filepath.Join(archiveDir, f.name))
				if !ok || raw == "" {
					continue
				}
				entries := parseMemoryEntries(raw)
				if len(entries) == 0 {
					continue
				}
				weeklySection = &memorySection{
					label:    f.label,
					rendered: formatMemorySection(f.label, raw),
					entries:  entries,
				}
				break
			}
		}
	}

	if len(dailySections) == 0 && weeklySection == nil {
		return ""
	}
	return assembleLayer2(dailySections, weeklySection, opts.QueryTexts, opts.IgnoreNames)
}

func assembleLayer2(dailySections []memorySection, weeklySection *memorySection, queryTexts, ignoreNames []string) string {
	allParts := make([]string, 0, len(dailySections)+1)
	for _, sec := range dailySections {
		allParts = append(allParts, sec.rendered)
	}
	if weeklySection != nil {
		allParts = append(allParts, weeklySection.rendered)
	}
	joined := strings.Join(allParts, "\n\n")
	if utf8.RuneCountInString(joined) <= maxLayer2Runes {
		return joined
	}

	// Exceeded budget: guarantee latest 2 daily files intact (within budget),
	// then select highest-relevance entries from older daily files & weekly archive
	// using history.go's tokenSet IDF scorer.
	recentCount := len(dailySections)
	if recentCount > guaranteedRecentDailyCount {
		recentCount = guaranteedRecentDailyCount
	}
	var recentParts []string
	usedRunes := 0
	for i := 0; i < recentCount; i++ {
		sepRunes := 0
		if len(recentParts) > 0 {
			sepRunes = 2 // "\n\n"
		}
		part := dailySections[i].rendered
		partRunes := utf8.RuneCountInString(part)
		if usedRunes+sepRunes+partRunes <= maxLayer2Runes {
			recentParts = append(recentParts, part)
			usedRunes += sepRunes + partRunes
			continue
		}
		remaining := maxLayer2Runes - usedRunes - sepRunes
		if remaining > 0 {
			recentParts = append(recentParts, truncateMemoryRunes(part, remaining))
			usedRunes = maxLayer2Runes
		}
		break
	}

	older := make([]memorySection, 0, len(dailySections)-recentCount+1)
	if recentCount < len(dailySections) {
		older = append(older, dailySections[recentCount:]...)
	}
	if weeklySection != nil {
		older = append(older, *weeklySection)
	}
	if usedRunes >= maxLayer2Runes || len(older) == 0 {
		return strings.Join(recentParts, "\n\n")
	}

	type olderCandidate struct {
		srcIdx   int
		entryIdx int
		label    string
		text     string
		tokens   map[string]bool
		score    float64
	}
	var candidates []olderCandidate
	df := map[string]int{}
	for srcIdx, sec := range older {
		for entryIdx, text := range sec.entries {
			toks := tokenSet(text)
			for t := range toks {
				df[t]++
			}
			candidates = append(candidates, olderCandidate{
				srcIdx:   srcIdx,
				entryIdx: entryIdx,
				label:    sec.label,
				text:     text,
				tokens:   toks,
			})
		}
	}
	if len(candidates) == 0 {
		return strings.Join(recentParts, "\n\n")
	}

	query := tokenSet(strings.Join(queryTexts, "\n"))
	for _, name := range ignoreNames {
		delete(query, strings.ToLower(strings.TrimSpace(name)))
	}
	n := float64(len(candidates))
	if len(query) > 0 {
		for i := range candidates {
			score := 0.0
			for t := range query {
				if !candidates[i].tokens[t] {
					continue
				}
				w := math.Log(1 + n/float64(df[t]))
				if isASCIIWord(t) && len(t) >= 4 {
					w *= 1.5
				}
				score += w
			}
			candidates[i].score = score
		}
	}

	order := make([]int, len(candidates))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ca, cb := candidates[order[a]], candidates[order[b]]
		if ca.score != cb.score {
			return ca.score > cb.score
		}
		if ca.srcIdx != cb.srcIdx {
			return ca.srcIdx < cb.srcIdx
		}
		return ca.entryIdx < cb.entryIdx
	})

	openedSources := make(map[int]bool, len(older))
	selectedBySource := make(map[int][]olderCandidate, len(older))
	hasAnySection := len(recentParts) > 0
	for _, idx := range order {
		c := candidates[idx]
		entryRunes := utf8.RuneCountInString(c.text)
		var cost int
		if !openedSources[c.srcIdx] {
			sep := 0
			if hasAnySection {
				sep = 2 // "\n\n"
			}
			headerRunes := utf8.RuneCountInString("[" + c.label + "]\n")
			cost = sep + headerRunes + entryRunes
		} else {
			cost = 1 + entryRunes // "\n" + text
		}
		if usedRunes+cost > maxLayer2Runes {
			continue
		}
		usedRunes += cost
		openedSources[c.srcIdx] = true
		hasAnySection = true
		selectedBySource[c.srcIdx] = append(selectedBySource[c.srcIdx], c)
	}

	parts := make([]string, 0, len(recentParts)+len(selectedBySource))
	parts = append(parts, recentParts...)
	for srcIdx := 0; srcIdx < len(older); srcIdx++ {
		picked := selectedBySource[srcIdx]
		if len(picked) == 0 {
			continue
		}
		sort.Slice(picked, func(i, j int) bool { return picked[i].entryIdx < picked[j].entryIdx })
		lines := make([]string, 0, len(picked)+1)
		lines = append(lines, "["+older[srcIdx].label+"]")
		for _, p := range picked {
			lines = append(lines, p.text)
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	if len(parts) == 0 && len(older) > 0 {
		return truncateMemoryRunes(older[0].rendered, maxLayer2Runes)
	}
	out := strings.Join(parts, "\n\n")
	if utf8.RuneCountInString(out) > maxLayer2Runes {
		out = truncateMemoryRunes(out, maxLayer2Runes)
	}
	return out
}

func (l *memoryLoader) Load(memoryDir, groupID string, opts memoryLoadOptions) loadedMemory {
	if l == nil || memoryDir == "" || !filepath.IsAbs(memoryDir) || !contracts.ValidContainerID(groupID) {
		return loadedMemory{}
	}
	if !isSafeMemoryDir(memoryDir) {
		return loadedMemory{}
	}
	groupDir := filepath.Join(memoryDir, contracts.SanitizeProfileSuffix(groupID))
	if !isSafeMemoryDir(groupDir) {
		return loadedMemory{}
	}
	return loadedMemory{
		Layer1: l.loadLayer1(groupDir, opts.SupportMode),
		Layer2: l.loadLayer2(groupDir, opts),
	}
}

func loadGroupMemory(b batch) loadedMemory {
	if b.Config.localPolicy == nil || b.Config.localPolicy.MemoryDir == "" || !b.Rule.MemoryEnabled {
		return loadedMemory{}
	}
	queries := make([]string, 0, len(b.Messages))
	for _, m := range b.Messages {
		if !isSelf(m, b.Config) {
			queries = append(queries, m.Content)
		}
	}
	return defaultMemoryLoader.Load(b.Config.localPolicy.MemoryDir, b.GroupID, memoryLoadOptions{
		WindowDays:  b.Rule.MemoryWindowDays,
		SupportMode: b.Rule.SupportMode,
		QueryTexts:  queries,
		IgnoreNames: b.Config.Rules.BotNames,
	})
}
