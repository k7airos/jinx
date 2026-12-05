package memorysummarizer

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	rePrivateKeyBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reBearerToken     = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{8,}`)
	reOpenAIKey       = regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9_-]{12,}\b`)
	reGitHubToken     = regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b|\bgithub_pat_[A-Za-z0-9_]{20,}\b`)
	reAWSAccessKey    = regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)
	reSlackToken      = regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`)
	reGoogleAPIKey    = regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{20,}\b`)
	reJWT             = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)
	reKVSecret        = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|auth[_-]?token|refresh[_-]?token|secret[_-]?key|client[_-]?secret|password|passwd|pwd|token)\s*([:=])\s*["']?([^\s"',;]{4,})["']?`)
	reEmail           = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`)
	reCNPhone         = regexp.MustCompile(`(?:^|[^0-9A-Za-z])((?:\+?86[- ]?)?1[3-9]\d{9})(?:$|[^0-9A-Za-z])`)
	reIntlPhone       = regexp.MustCompile(`(?:\+\d{1,3}[-.\s]?\(?\d{2,4}\)?[-.\s]?\d{3,4}[-.\s]?\d{3,4})`)
)

// RedactSensitive replaces API keys, Bearer tokens, passwords, private keys, emails, and phone numbers.
func RedactSensitive(text string) string {
	if text == "" {
		return ""
	}
	s := text
	s = rePrivateKeyBlock.ReplaceAllString(s, "[REDACTED_PRIVATE_KEY]")
	s = reBearerToken.ReplaceAllString(s, "Bearer [REDACTED_TOKEN]")
	s = reOpenAIKey.ReplaceAllString(s, "[REDACTED_API_KEY]")
	s = reGitHubToken.ReplaceAllString(s, "[REDACTED_TOKEN]")
	s = reAWSAccessKey.ReplaceAllString(s, "[REDACTED_API_KEY]")
	s = reSlackToken.ReplaceAllString(s, "[REDACTED_TOKEN]")
	s = reGoogleAPIKey.ReplaceAllString(s, "[REDACTED_API_KEY]")
	s = reJWT.ReplaceAllString(s, "[REDACTED_JWT]")
	s = reKVSecret.ReplaceAllString(s, "$1$2[REDACTED]")
	s = reEmail.ReplaceAllString(s, "[REDACTED_EMAIL]")
	s = reCNPhone.ReplaceAllStringFunc(s, func(m string) string {
		// Preserve optional leading/trailing delimiter character.
		runes := []rune(m)
		prefix := ""
		suffix := ""
		if len(runes) > 0 && !unicode.IsDigit(runes[0]) && runes[0] != '+' {
			prefix = string(runes[0])
		}
		if len(runes) > 0 && !unicode.IsDigit(runes[len(runes)-1]) {
			suffix = string(runes[len(runes)-1])
		}
		return prefix + "[REDACTED_PHONE]" + suffix
	})
	s = reIntlPhone.ReplaceAllString(s, "[REDACTED_PHONE]")
	return s
}

var (
	reOnlyPlaceholder = regexp.MustCompile(`^(?:\[[^\]]{1,16}\]\s*)+$`)
	reLaughter        = regexp.MustCompile(`^(?:哈+|呵+|嘿+|嘻+|嗯+|哦+|啊+|哇+|额+|呃+|h+|H+|6+|233+|w+|lol|lmao|ok|okay|nice|cool|thx|thanks|ty|gn|gm|\+1|\?+|？+|!+|！+|\.+|。+|~+)$`)
)

var noiseExact = map[string]bool{
	"收到": true, "好的": true, "好哒": true, "好嘞": true, "没问题": true,
	"谢谢": true, "感谢": true, "多谢": true, "不客气": true, "没事": true,
	"早": true, "早安": true, "早上好": true, "晚安": true, "午安": true,
	"在吗": true, "在的": true, "来了": true, "走了": true, "拜拜": true,
	"牛": true, "牛逼": true, "厉害": true, "赞": true, "强": true,
	"可以": true, "行": true, "行吧": true, "确实": true, "是的": true,
	"对": true, "对的": true, "哈哈": true, "哈哈哈": true, "哈哈哈哈": true,
	"草": true, "笑死": true, "awsl": true, "yyds": true, "打卡": true,
	"签到": true, "路过": true, "围观": true, "吃瓜": true, "顶": true,
}

// IsNoiseMessage reports whether a history record is low-signal chatter, bot echo, or placeholder.
func IsNoiseMessage(r HistoryRecord) bool {
	if r.IsEcho {
		return true
	}
	c := strings.TrimSpace(r.Content)
	if c == "" {
		return true
	}
	if reOnlyPlaceholder.MatchString(c) {
		return true
	}
	lower := strings.ToLower(c)
	// Strip surrounding punctuation for exact small-talk match.
	trimmed := strings.TrimFunc(lower, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	})
	if trimmed == "" {
		return true
	}
	if noiseExact[trimmed] || reLaughter.MatchString(trimmed) {
		return true
	}
	// Very short messages (<= 2 runes) without digits/tech symbols are almost always filler.
	if utf8.RuneCountInString(trimmed) <= 2 {
		return true
	}
	return false
}

// FilterHumanNonNoise returns human messages excluding bot echoes and low-signal noise.
func FilterHumanNonNoise(records []HistoryRecord) []HistoryRecord {
	out := make([]HistoryRecord, 0, len(records))
	for _, r := range records {
		if IsNoiseMessage(r) {
			continue
		}
		out = append(out, r)
	}
	return out
}
