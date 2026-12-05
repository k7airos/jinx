package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"jinx/internal/connector"
)

const healthCacheTTL = 30 * time.Second

var issueURLNumberPattern = regexp.MustCompile(`/issues/([0-9]+)(?:$|[#?/])`)

// GhDriver executes GitHub REST queries and reply writes through the local `gh`
// CLI using exec.CommandContext (never via a shell).
type GhDriver struct {
	cfg      GHConfig
	lookPath func(file string) (string, error)
	runCmd   func(ctx context.Context, bin string, args ...string) (stdout, stderr []byte, err error)
	now      func() time.Time

	mu          sync.Mutex
	healthOKAt  time.Time
	viewerLogin string
}

func NewGhDriver(cfg GHConfig) *GhDriver {
	if cfg.TimeoutSec <= 0 {
		cfg.TimeoutSec = 30
	}
	return &GhDriver{
		cfg:      cfg,
		lookPath: exec.LookPath,
		runCmd:   defaultRunCmd,
		now:      time.Now,
	}
}

func defaultRunCmd(ctx context.Context, bin string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func (d *GhDriver) resolveBin() (string, error) {
	bin := strings.TrimSpace(d.cfg.BinPath)
	if bin == "" {
		bin = "gh"
	}
	return d.lookPath(bin)
}

func (d *GhDriver) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := time.Duration(d.cfg.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < timeout {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, timeout)
}

func (d *GhDriver) Health(ctx context.Context) (bool, string) {
	bin, err := d.resolveBin()
	if err != nil {
		return false, "gh_not_found"
	}
	d.mu.Lock()
	if !d.healthOKAt.IsZero() && d.now().Sub(d.healthOKAt) < healthCacheTTL {
		d.mu.Unlock()
		return true, ""
	}
	d.mu.Unlock()

	cmdCtx, cancel := d.withTimeout(ctx)
	defer cancel()
	if _, _, err := d.runCmd(cmdCtx, bin, "auth", "status"); err != nil {
		d.mu.Lock()
		d.healthOKAt = time.Time{}
		d.mu.Unlock()
		return false, "not_logged_in"
	}
	d.mu.Lock()
	d.healthOKAt = d.now()
	d.mu.Unlock()
	return true, ""
}

func (d *GhDriver) resolveViewerLogin(ctx context.Context, bin string) string {
	d.mu.Lock()
	cached := d.viewerLogin
	d.mu.Unlock()
	if cached != "" {
		return cached
	}
	cmdCtx, cancel := d.withTimeout(ctx)
	defer cancel()
	stdout, _, err := d.runCmd(cmdCtx, bin, "api", "user", "--jq", ".login")
	if err != nil {
		return ""
	}
	login := strings.TrimSpace(string(stdout))
	if login == "" || strings.ContainsAny(login, "\r\n ") {
		return ""
	}
	d.mu.Lock()
	d.viewerLogin = login
	d.mu.Unlock()
	return login
}

type ghUser struct {
	Login string `json:"login"`
}

type ghIssue struct {
	Number      int             `json:"number"`
	Title       string          `json:"title"`
	Body        string          `json:"body"`
	HTMLURL     string          `json:"html_url"`
	CreatedAt   string          `json:"created_at"`
	UpdatedAt   string          `json:"updated_at"`
	User        *ghUser         `json:"user"`
	PullRequest json.RawMessage `json:"pull_request"`
}

type ghComment struct {
	ID        int64   `json:"id"`
	Body      string  `json:"body"`
	HTMLURL   string  `json:"html_url"`
	IssueURL  string  `json:"issue_url"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
	User      *ghUser `json:"user"`
}

func parseGitHubTimestampMS(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UnixMilli()
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UnixMilli()
	}
	return 0
}

func isJSONNonNull(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

func extractIssueNumberFromURL(raw string) int {
	match := issueURLNumberPattern.FindStringSubmatch(raw)
	if match == nil {
		return 0
	}
	n, err := strconv.Atoi(match[1])
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func (d *GhDriver) FetchItems(ctx context.Context, target TargetConfig, since *time.Time) ([]Item, string, error) {
	if !ValidOwner(target.Owner) || !ValidRepo(target.Repo) {
		return nil, "", fmt.Errorf("invalid target owner/repo %q/%q", target.Owner, target.Repo)
	}
	bin, err := d.resolveBin()
	if err != nil {
		return nil, "", fmt.Errorf("gh_not_found: %w", err)
	}
	viewerLogin := d.resolveViewerLogin(ctx, bin)

	pollLimit := target.PollLimit
	if pollLimit <= 0 {
		pollLimit = 30
	}

	issueArgs := []string{
		"api", "--method", "GET",
		fmt.Sprintf("repos/%s/%s/issues", target.Owner, target.Repo),
		"-f", "state=all",
		"-f", "sort=updated",
		"-f", "direction=asc",
		"-f", fmt.Sprintf("per_page=%d", pollLimit),
	}
	commentArgs := []string{
		"api", "--method", "GET",
		fmt.Sprintf("repos/%s/%s/issues/comments", target.Owner, target.Repo),
		"-f", "sort=updated",
		"-f", "direction=asc",
		"-f", fmt.Sprintf("per_page=%d", pollLimit),
	}
	if since != nil {
		sinceStr := since.UTC().Format(time.RFC3339)
		issueArgs = append(issueArgs, "-f", "since="+sinceStr)
		commentArgs = append(commentArgs, "-f", "since="+sinceStr)
	}

	issueCtx, issueCancel := d.withTimeout(ctx)
	issueOut, issueErrBuf, err := d.runCmd(issueCtx, bin, issueArgs...)
	issueCancel()
	if err != nil {
		return nil, viewerLogin, fmt.Errorf("fetch issues: %w: %s", err, compactOutput(issueErrBuf, issueOut))
	}
	var rawIssues []ghIssue
	if err := json.Unmarshal(issueOut, &rawIssues); err != nil {
		return nil, viewerLogin, fmt.Errorf("decode issues json: %w", err)
	}

	commentCtx, commentCancel := d.withTimeout(ctx)
	commentOut, commentErrBuf, err := d.runCmd(commentCtx, bin, commentArgs...)
	commentCancel()
	if err != nil {
		return nil, viewerLogin, fmt.Errorf("fetch comments: %w: %s", err, compactOutput(commentErrBuf, commentOut))
	}
	var rawComments []ghComment
	if err := json.Unmarshal(commentOut, &rawComments); err != nil {
		return nil, viewerLogin, fmt.Errorf("decode comments json: %w", err)
	}

	issueTitles := make(map[int]string, len(rawIssues))
	items := make([]Item, 0, len(rawIssues)+len(rawComments))

	for _, iss := range rawIssues {
		if iss.Number <= 0 {
			continue
		}
		if !target.IncludePullRequests && isJSONNonNull(iss.PullRequest) {
			continue
		}
		title := strings.TrimSpace(iss.Title)
		issueTitles[iss.Number] = title
		login := ""
		if iss.User != nil {
			login = strings.TrimSpace(iss.User.Login)
		}
		createdMS := parseGitHubTimestampMS(iss.CreatedAt)
		updatedMS := parseGitHubTimestampMS(iss.UpdatedAt)
		if updatedMS <= 0 {
			updatedMS = createdMS
		}
		permalink := strings.TrimSpace(iss.HTMLURL)
		if permalink == "" {
			permalink = IssuePermalink(target.Owner, target.Repo, iss.Number)
		}
		items = append(items, Item{
			ID:          fmt.Sprintf("issue-%d", iss.Number),
			ItemKind:    "issue",
			Owner:       target.Owner,
			Repo:        target.Repo,
			IssueNumber: iss.Number,
			IssueTitle:  title,
			SenderLogin: login,
			Content:     FormatIssueContent(iss.Number, iss.Title, iss.Body),
			Permalink:   permalink,
			CreatedAtMS: createdMS,
			UpdatedAtMS: updatedMS,
			IsSelf:      viewerLogin != "" && login != "" && strings.EqualFold(login, viewerLogin),
		})
	}

	for _, cmt := range rawComments {
		if cmt.ID <= 0 {
			continue
		}
		if !target.IncludePullRequests && strings.Contains(cmt.HTMLURL, "/pull/") {
			continue
		}
		issueNumber := extractIssueNumberFromURL(cmt.IssueURL)
		if issueNumber <= 0 {
			issueNumber = extractIssueNumberFromURL(cmt.HTMLURL)
		}
		if issueNumber <= 0 {
			continue
		}
		login := ""
		if cmt.User != nil {
			login = strings.TrimSpace(cmt.User.Login)
		}
		createdMS := parseGitHubTimestampMS(cmt.CreatedAt)
		updatedMS := parseGitHubTimestampMS(cmt.UpdatedAt)
		if updatedMS <= 0 {
			updatedMS = createdMS
		}
		permalink := strings.TrimSpace(cmt.HTMLURL)
		if permalink == "" {
			permalink = CommentPermalink(target.Owner, target.Repo, issueNumber, cmt.ID)
		}
		items = append(items, Item{
			ID:          fmt.Sprintf("comment-%d", cmt.ID),
			ItemKind:    "comment",
			Owner:       target.Owner,
			Repo:        target.Repo,
			IssueNumber: issueNumber,
			CommentID:   cmt.ID,
			IssueTitle:  issueTitles[issueNumber],
			SenderLogin: login,
			Content:     strings.TrimSpace(cmt.Body),
			Permalink:   permalink,
			CreatedAtMS: createdMS,
			UpdatedAtMS: updatedMS,
			IsSelf:      viewerLogin != "" && login != "" && strings.EqualFold(login, viewerLogin),
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAtMS != items[j].CreatedAtMS {
			return items[i].CreatedAtMS < items[j].CreatedAtMS
		}
		return items[i].ID < items[j].ID
	})
	return items, viewerLogin, nil
}

func (d *GhDriver) PostReply(ctx context.Context, req ReplyRequest) (ReplyResult, error) {
	if !ValidOwner(req.Owner) || !ValidRepo(req.Repo) || req.IssueNumber <= 0 {
		return ReplyResult{
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "invalid_reply_context",
			Detail:     "valid owner, repo, and issue_number are required",
		}, nil
	}
	bin, err := d.resolveBin()
	if err != nil {
		return ReplyResult{
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "gh_not_found",
			Detail:     err.Error(),
		}, nil
	}

	cmdCtx, cancel := d.withTimeout(ctx)
	defer cancel()
	endpoint := fmt.Sprintf("repos/%s/%s/issues/%d/comments", req.Owner, req.Repo, req.IssueNumber)
	stdout, stderr, err := d.runCmd(cmdCtx, bin, "api", "--method", "POST", endpoint, "-f", "body="+req.Text)
	if err != nil {
		return classifyGhPostError(cmdCtx, err, stdout, stderr), nil
	}

	var created struct {
		ID      int64  `json:"id"`
		HTMLURL string `json:"html_url"`
	}
	if unmarshalErr := json.Unmarshal(stdout, &created); unmarshalErr != nil || created.ID <= 0 {
		return ReplyResult{
			Status:     "unknown",
			Submitted:  connector.BoolPtr(true),
			ReasonCode: "invalid_external_id",
			Detail:     "gh api succeeded without a valid comment id",
		}, nil
	}

	return ReplyResult{
		Status:     "confirmed",
		Submitted:  connector.BoolPtr(true),
		ExternalID: fmt.Sprintf("comment-%d", created.ID),
	}, nil
}

func classifyGhPostError(ctx context.Context, err error, stdout, stderr []byte) ReplyResult {
	detail := compactOutput(stderr, stdout)
	if detail == "" && err != nil {
		detail = err.Error()
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil {
		return ReplyResult{
			Status:     "unknown",
			ReasonCode: "transport_error",
			Detail:     detail,
		}
	}

	lower := strings.ToLower(detail)
	switch {
	case strings.Contains(lower, "http 401") ||
		strings.Contains(lower, "not logged into") ||
		strings.Contains(lower, "bad credentials") ||
		strings.Contains(lower, "requires authentication") ||
		strings.Contains(lower, "gh auth login"):
		return ReplyResult{
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "not_logged_in",
			Detail:     detail,
		}
	case strings.Contains(lower, "http 429") ||
		strings.Contains(lower, "rate limit") ||
		strings.Contains(lower, "secondary rate limit") ||
		strings.Contains(lower, "abuse detection"):
		return ReplyResult{
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "rate_limited",
			Detail:     detail,
		}
	case strings.Contains(lower, "issue is locked") ||
		strings.Contains(lower, "conversation has been locked") ||
		strings.Contains(lower, "http 410") ||
		(strings.Contains(lower, "http 403") && strings.Contains(lower, "locked")):
		return ReplyResult{
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "issue_locked",
			Detail:     detail,
		}
	case strings.Contains(lower, "http 404") || strings.Contains(lower, "not found"):
		return ReplyResult{
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "not_found",
			Detail:     detail,
		}
	case strings.Contains(lower, "http 422") || strings.Contains(lower, "validation failed"):
		return ReplyResult{
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "validation_failed",
			Detail:     detail,
		}
	default:
		return ReplyResult{
			Status:     "unknown",
			ReasonCode: "transport_error",
			Detail:     detail,
		}
	}
}

func compactOutput(stderr, stdout []byte) string {
	var parts []string
	if s := strings.TrimSpace(string(stderr)); s != "" {
		parts = append(parts, s)
	}
	if s := strings.TrimSpace(string(stdout)); s != "" {
		parts = append(parts, s)
	}
	joined := strings.Join(parts, " | ")
	if len(joined) > 512 {
		joined = joined[:512]
	}
	return joined
}
