// Package github implements JINX's reference GitHub repository issue/comment
// polling and reply Action Connector. It decouples GitHub transport behind the
// Driver interface so operators can swap GhDriver (local gh CLI) for any other
// API client without changing Relay or Dispatcher contracts.
package github

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"jinx/internal/contracts"
)

const Platform = contracts.Platform("github")

type Item struct {
	ID          string `json:"id"`            // "issue-<N>" or "comment-<cid>"
	ItemKind    string `json:"item_kind"`     // "issue" | "comment"
	Owner       string `json:"owner"`
	Repo        string `json:"repo"`
	IssueNumber int    `json:"issue_number"`
	CommentID   int64  `json:"comment_id,omitempty"` // 0 for issue body
	IssueTitle  string `json:"issue_title,omitempty"`
	SenderLogin string `json:"sender_login"`
	Content     string `json:"content"`
	Permalink   string `json:"permalink,omitempty"`
	CreatedAtMS int64  `json:"created_at_ms"`
	UpdatedAtMS int64  `json:"updated_at_ms"`
	IsSelf      bool   `json:"is_self,omitempty"`
}

type ReplyRequest struct {
	Target       TargetConfig
	Owner        string
	Repo         string
	IssueNumber  int
	ReplyToID    string
	ReplyToLogin string
	Text         string
}

type ReplyResult struct {
	Status     string // "confirmed" | "failed" | "unknown"
	Submitted  *bool
	ExternalID string // "comment-<new_comment_id>" on confirmed
	ReasonCode string
	Detail     string
}

// Driver abstracts GitHub issue/comment polling and reply submission.
// GhDriver is the built-in gh CLI implementation; callers may pass a custom
// Driver to NewConnector.
type Driver interface {
	Health(ctx context.Context) (ready bool, reason string)
	FetchItems(ctx context.Context, target TargetConfig, since *time.Time) (items []Item, viewerLogin string, err error)
	PostReply(ctx context.Context, req ReplyRequest) (ReplyResult, error)
}

// SanitizeSenderID converts a GitHub login (including app bots like
// "dependabot[bot]") into a JINX contracts.ValidID-safe sender_id.
func SanitizeSenderID(login string) string {
	trimmed := strings.TrimSpace(login)
	if trimmed == "" {
		return "unknown"
	}
	trimmed = strings.ReplaceAll(trimmed, "[bot]", "-bot")
	trimmed = strings.ReplaceAll(trimmed, "[BOT]", "-bot")
	var b strings.Builder
	b.Grow(len(trimmed))
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') ||
			ch == '_' || ch == '.' || ch == ':' || ch == '@' || ch == '+' || ch == '-' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('-')
		}
	}
	out := b.String()
	if out == "" {
		return "unknown"
	}
	first := out[0]
	if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') || (first >= '0' && first <= '9')) {
		out = "u" + out
	}
	if len(out) > 256 {
		out = out[:256]
	}
	return out
}

// FormatIssueContent builds the canonical InboundPayload.Content for an issue.
func FormatIssueContent(issueNumber int, title, body string) string {
	cleanTitle := strings.TrimSpace(title)
	cleanBody := strings.TrimSpace(body)
	header := fmt.Sprintf("[Issue #%d]", issueNumber)
	if cleanTitle != "" {
		header = fmt.Sprintf("[Issue #%d] %s", issueNumber, cleanTitle)
	}
	if cleanBody == "" {
		return header
	}
	return header + "\n\n" + cleanBody
}

// FormatReplyText optionally prepends "@<replyToLogin> " using the same
// duplicate-mention guard as the V2EX connector.
func FormatReplyText(text, replyToLogin string, autoMention bool) string {
	login := strings.TrimSpace(replyToLogin)
	if !autoMention || login == "" {
		return text
	}
	trimmed := strings.TrimSpace(text)
	prefix := "@" + login
	if len(trimmed) >= len(prefix) && strings.EqualFold(trimmed[:len(prefix)], prefix) {
		rest := trimmed[len(prefix):]
		if rest == "" {
			return text
		}
		r, _ := utf8.DecodeRuneInString(rest)
		if unicode.IsSpace(r) || r == ':' || r == '：' || r == ',' || r == '，' || r == '#' {
			return text
		}
	}
	return prefix + " " + text
}

// ParseIssueID parses an "issue-<N>" identifier into its positive issue number.
func ParseIssueID(raw string) (int, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "issue-") {
		return 0, false
	}
	numStr := strings.TrimPrefix(trimmed, "issue-")
	if numStr == "" {
		return 0, false
	}
	n, err := strconv.Atoi(numStr)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func IssuePermalink(owner, repo string, issueNumber int) string {
	return fmt.Sprintf("https://github.com/%s/%s/issues/%d", owner, repo, issueNumber)
}

func CommentPermalink(owner, repo string, issueNumber int, commentID int64) string {
	return fmt.Sprintf("https://github.com/%s/%s/issues/%d#issuecomment-%d", owner, repo, issueNumber, commentID)
}
