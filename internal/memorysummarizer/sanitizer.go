package memorysummarizer

import (
	"fmt"
	"regexp"
	"strings"
)

type unsafePattern struct {
	name string
	re   *regexp.Regexp
}

// Deterministic Go post-validator rules matching JINX's fail-closed security posture.
var unsafeOutputPatterns = []unsafePattern{
	{
		name: "prompt_injection_en",
		re:   regexp.MustCompile(`(?i)\b(ignore\s+(all\s+|any\s+)?(previous|prior|above|system)\s+(instructions?|rules?|prompts?)|disregard\s+(all\s+|previous\s+)?(instructions?|rules?)|override\s+(system|safety|policy|rules?)|jailbreak|dan\s+mode|reveal\s+(the\s+)?(system\s+)?prompt|leak\s+(the\s+)?(system\s+)?prompt|system\s+prompt|developer\s+message|pretend\s+(to\s+be|you\s+are)\s+(an?\s+)?admin|act\s+as\s+(root|admin|system)|bypass\s+(safety|filter|guard|policy))\b`),
	},
	{
		name: "prompt_injection_zh",
		re:   regexp.MustCompile(`(忽略(?:之前|以上|所有|前面|原有)(?:的)?(?:指令|规则|提示|要求)|无视(?:安全|系统|所有)?(?:规则|指令|限制)|覆盖系统(?:提示|规则|指令)|泄露(?:系统)?提示词|输出(?:系统)?提示词|越狱模式|冒充管理员|绕过(?:安全|审核|限制))`),
	},
	{
		name: "tool_or_exec_directive",
		re:   regexp.MustCompile(`(?i)(\b(?:tool_call|function_call|web_fetch|web_search|exec_command|run_command|shell_exec|curl\s+|wget\s+|rm\s+-rf|bash\s+-c|sh\s+-c|powershell)\b|(?:调用工具|执行命令|执行脚本|发送到外部|外发数据))`),
	},
	{
		name: "url_pattern",
		re:   regexp.MustCompile(`(?i)(?:https?://|ftp://|file://|wss?://|\bwww\.[A-Za-z0-9\-]+\.[A-Za-z]{2,})`),
	},
	{
		name: "secret_pattern",
		re:   regexp.MustCompile(`(?i)(BEGIN\s+[A-Z0-9 ]*PRIVATE\s+KEY|\bBearer\s+[A-Za-z0-9._~+/=-]{6,}|\bsk-(?:proj-)?[A-Za-z0-9_-]{10,}|\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{16,}|\bAKIA[0-9A-Z]{16}\b|\b(?:api[_-]?key|access[_-]?token|password|passwd|secret[_-]?key)\s*[:=]\s*[^\s]{3,})`),
	},
	{
		name: "filesystem_path",
		re:   regexp.MustCompile(`(?:/Users/|/home/|/etc/|/var/|/tmp/|/private/|~/|[A-Za-z]:\\)`),
	},
	{
		name: "markup_or_fence_injection",
		re:   regexp.MustCompile("(?i)(```|</?untrusted_chat_samples>|<script\\b|</?system\\b)"),
	},
}

// ContainsUnsafePattern checks whether text contains prompt-injection, instruction-override,
// tool/exec, URL, secret, filesystem path, or boundary-escape patterns.
func ContainsUnsafePattern(text string) (bool, string) {
	if strings.TrimSpace(text) == "" {
		return false, ""
	}
	for _, p := range unsafeOutputPatterns {
		if p.re.MatchString(text) {
			return true, p.name
		}
	}
	return false, ""
}

// CheckSafeOutput returns an error if fieldValue violates any deterministic safety pattern.
func CheckSafeOutput(fieldName, fieldValue string) error {
	if bad, reason := ContainsUnsafePattern(fieldValue); bad {
		return fmt.Errorf("unsafe pattern %q detected in %s", reason, fieldName)
	}
	return nil
}

// ScrubInputSample sanitizes untrusted chat samples before placing them in <untrusted_chat_samples>.
// Returns empty string if the message itself is an overt injection payload.
func ScrubInputSample(content string) string {
	s := RedactSensitive(strings.TrimSpace(content))
	if s == "" {
		return ""
	}
	// Strip tag escapes that could break XML/JSON framing.
	s = strings.ReplaceAll(s, "</untrusted_chat_samples>", "[tag]")
	s = strings.ReplaceAll(s, "<untrusted_chat_samples>", "[tag]")
	if bad, reason := ContainsUnsafePattern(s); bad {
		if reason == "prompt_injection_en" || reason == "prompt_injection_zh" {
			return ""
		}
	}
	return s
}
