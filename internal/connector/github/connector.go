package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"jinx/internal/connector"
	"jinx/internal/contracts"
)

const watermarkOverlap = 60 * time.Second

type PollOptions struct {
	SkipRelay         bool
	IncludeHistorical bool
	MaxForward        int
}

type PollReport struct {
	TargetsPolled     int    `json:"targets_polled"`
	ItemsFetched      int    `json:"items_fetched"`
	Forwarded         int    `json:"forwarded"`
	RelayBlocked      int    `json:"relay_blocked"`
	SkippedSeen       int    `json:"skipped_seen"`
	SkippedHistorical int    `json:"skipped_historical"`
	PushErrors        int    `json:"push_errors"`
	FetchedItems      []Item `json:"-"`
}

type replyContextPayload struct {
	Owner       string `json:"owner,omitempty"`
	Repo        string `json:"repo,omitempty"`
	IssueNumber int    `json:"issue_number,omitempty"`
	CommentID   int64  `json:"comment_id,omitempty"`
	ItemKind    string `json:"item_kind,omitempty"`
	IssueTitle  string `json:"issue_title,omitempty"`
	AuthorLogin string `json:"author_login,omitempty"`
	Permalink   string `json:"permalink,omitempty"`
}

type Connector struct {
	cfg               Config
	driver            Driver
	relay             *connector.RelayClient
	cursors           *connector.CursorStore
	watermarks        *WatermarkStore
	idem              *connector.IdempotencyStore
	stats             *connector.TargetStatsStore
	overrides         *connector.TargetOverrideStore
	server            *connector.Server
	targets           map[string]TargetConfig
	selfSet           map[string]bool
	configPath        string
	pollMu            sync.Mutex
	statusMu          sync.RWMutex
	lastPollAt        *time.Time
	lastPollErrorCode string
	now               func() time.Time
}

func NewConnector(cfg Config, driver Driver) (*Connector, error) {
	if err := cfg.NormalizeAndValidate(); err != nil {
		return nil, err
	}
	if driver == nil {
		driver = NewGhDriver(cfg.GH)
	}
	relayClient, err := connector.NewRelayClient(cfg.RelayURL, 10*time.Second)
	if err != nil {
		return nil, err
	}
	cursors, err := connector.OpenCursorStore(filepath.Join(cfg.StateDir, "cursor.json"))
	if err != nil {
		return nil, err
	}
	watermarks, err := OpenWatermarkStore(filepath.Join(cfg.StateDir, "watermarks.json"))
	if err != nil {
		return nil, err
	}
	idem, err := connector.OpenIdempotencyStore(filepath.Join(cfg.StateDir, "idempotency.json"))
	if err != nil {
		return nil, err
	}
	stats, err := connector.OpenTargetStatsStore(filepath.Join(cfg.StateDir, "stats.json"))
	if err != nil {
		return nil, err
	}
	overrides, err := connector.OpenTargetOverrideStore(filepath.Join(cfg.StateDir, "target_overrides.json"))
	if err != nil {
		return nil, err
	}
	targets := make(map[string]TargetConfig, len(cfg.Targets))
	for _, t := range cfg.Targets {
		targets[t.ContainerID] = t
	}
	selfSet := make(map[string]bool, len(cfg.SelfLogins))
	for _, login := range cfg.SelfLogins {
		selfSet[strings.ToLower(login)] = true
	}
	c := &Connector{
		cfg:        cfg,
		driver:     driver,
		relay:      relayClient,
		cursors:    cursors,
		watermarks: watermarks,
		idem:       idem,
		stats:      stats,
		overrides:  overrides,
		targets:    targets,
		selfSet:    selfSet,
		now:        time.Now,
	}
	c.server = connector.NewServer(connector.ServerOptions{
		Executor: c,
		Store:    idem,
		DryRun:   cfg.IsDryRun(),
		Now:      func() time.Time { return c.now() },
	})
	return c, nil
}

// SetConfigPath enables atomic persistence of runtime target changes back to
// the connector's JSON config file.
func (c *Connector) SetConfigPath(path string) {
	c.statusMu.Lock()
	c.configPath = strings.TrimSpace(path)
	c.statusMu.Unlock()
}

func (c *Connector) Handler() http.Handler        { return c.server.Handler() }
func (c *Connector) IsDryRun() bool               { return c.server.IsDryRun() }
func (c *Connector) Platform() contracts.Platform { return Platform }
func (c *Connector) AccountID() string            { return c.cfg.AccountID }
func (c *Connector) ConnectorName() string        { return "github-gh-connector" }
func (c *Connector) Capabilities() []contracts.ActionKind {
	return []contracts.ActionKind{contracts.ActionReplyText, contracts.ActionThreadReply}
}

func (c *Connector) Health(ctx context.Context) (bool, string) {
	return c.driver.Health(ctx)
}

func (c *Connector) targetsSnapshotLocked() []connector.HealthTarget {
	now := c.now()
	targets := make([]connector.HealthTarget, 0, len(c.targets))
	for _, t := range c.targets {
		var stats *connector.TargetStats
		if c.stats != nil {
			stats = c.stats.GetAt(t.ContainerID, now)
		}
		targets = append(targets, connector.HealthTarget{
			ContainerID: t.ContainerID,
			Label:       t.Label,
			URL:         t.URL,
			Source:      "static",
			Enabled:     t.Enabled,
			Stats:       stats,
		})
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].ContainerID < targets[j].ContainerID })
	return targets
}

func (c *Connector) Status() connector.StatusSnapshot {
	c.statusMu.RLock()
	defer c.statusMu.RUnlock()
	targets := c.targetsSnapshotLocked()
	var polledAt *time.Time
	if c.lastPollAt != nil {
		copied := *c.lastPollAt
		polledAt = &copied
	}
	return connector.StatusSnapshot{
		Targets:           targets,
		LastPollAt:        polledAt,
		LastPollErrorCode: c.lastPollErrorCode,
	}
}

func (c *Connector) snapshotEnabledTargets() []TargetConfig {
	c.statusMu.RLock()
	defer c.statusMu.RUnlock()
	out := make([]TargetConfig, 0, len(c.targets))
	for _, t := range c.targets {
		if t.Enabled {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ContainerID < out[j].ContainerID })
	return out
}

func (c *Connector) recordPollStatus(errCode string) {
	now := c.now().UTC()
	c.statusMu.Lock()
	c.lastPollAt = &now
	c.lastPollErrorCode = errCode
	c.statusMu.Unlock()
}

func (c *Connector) PollOnce(ctx context.Context) (PollReport, error) {
	return c.PollOnceWithOptions(ctx, PollOptions{})
}

func (c *Connector) PollOnceWithOptions(ctx context.Context, opts PollOptions) (PollReport, error) {
	c.pollMu.Lock()
	defer c.pollMu.Unlock()

	var report PollReport
	var firstErr error
	var errCode string
	cutoffMS := c.now().Add(-time.Duration(c.cfg.MaxInitialAgeSec) * time.Second).UnixMilli()

	for _, target := range c.snapshotEnabledTargets() {
		if ctx.Err() != nil {
			if firstErr == nil {
				firstErr = ctx.Err()
				errCode = "context_canceled"
			}
			break
		}
		report.TargetsPolled++

		var since *time.Time
		if !opts.IncludeHistorical && c.watermarks != nil {
			since = c.watermarks.SinceWithOverlap(target.ContainerID, watermarkOverlap)
		}

		fetchCtx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.GH.TimeoutSec)*time.Second)
		items, viewerLogin, err := c.driver.FetchItems(fetchCtx, target, since)
		cancel()
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("fetch items for %s: %w", target.ContainerID, err)
				errCode = "fetch_failed"
			}
			continue
		}

		report.ItemsFetched += len(items)
		seeded := c.cursors.IsSeeded(target.ContainerID)
		targetPushFailed := false
		hitMaxForward := false
		targetForwarded := int64(0)
		maxUpdatedMS := int64(0)

		for _, item := range items {
			report.FetchedItems = append(report.FetchedItems, item)

			itemUpdatedMS := item.UpdatedAtMS
			if itemUpdatedMS <= 0 {
				itemUpdatedMS = item.CreatedAtMS
			}

			if opts.SkipRelay {
				continue
			}
			if opts.MaxForward > 0 && report.Forwarded >= opts.MaxForward {
				hitMaxForward = true
				break
			}
			itemID := strings.TrimSpace(item.ID)
			if itemID == "" || !contracts.ValidID(itemID) || strings.TrimSpace(item.Content) == "" || item.IssueNumber <= 0 {
				continue
			}
			if c.cursors.HasSeen(target.ContainerID, itemID) {
				report.SkippedSeen++
				if itemUpdatedMS > maxUpdatedMS {
					maxUpdatedMS = itemUpdatedMS
				}
				continue
			}
			if !opts.IncludeHistorical && !seeded && item.CreatedAtMS > 0 && item.CreatedAtMS < cutoffMS {
				if err := c.cursors.MarkSeen(target.ContainerID, itemID, item.CreatedAtMS); err != nil && firstErr == nil {
					firstErr = err
					errCode = "cursor_error"
				}
				report.SkippedHistorical++
				if itemUpdatedMS > maxUpdatedMS {
					maxUpdatedMS = itemUpdatedMS
				}
				continue
			}

			owner := strings.TrimSpace(item.Owner)
			if owner == "" {
				owner = target.Owner
			}
			repo := strings.TrimSpace(item.Repo)
			if repo == "" {
				repo = target.Repo
			}
			itemKind := strings.TrimSpace(item.ItemKind)
			if itemKind == "" {
				if item.CommentID > 0 {
					itemKind = "comment"
				} else {
					itemKind = "issue"
				}
			}

			rawLogin := strings.TrimSpace(item.SenderLogin)
			senderID := SanitizeSenderID(rawLogin)
			senderName := rawLogin
			if senderName == "" {
				senderName = senderID
			}

			rootID := fmt.Sprintf("issue-%d", item.IssueNumber)
			parentID := ""
			if itemKind == "comment" {
				parentID = rootID
			}

			permalink := strings.TrimSpace(item.Permalink)
			if permalink == "" {
				if itemKind == "comment" && item.CommentID > 0 {
					permalink = CommentPermalink(owner, repo, item.IssueNumber, item.CommentID)
				} else {
					permalink = IssuePermalink(owner, repo, item.IssueNumber)
				}
			}

			rcPayload := replyContextPayload{
				Owner:       owner,
				Repo:        repo,
				IssueNumber: item.IssueNumber,
				ItemKind:    itemKind,
				IssueTitle:  strings.TrimSpace(item.IssueTitle),
				AuthorLogin: rawLogin,
				Permalink:   permalink,
			}
			if itemKind == "comment" && item.CommentID > 0 {
				rcPayload.CommentID = item.CommentID
			}
			replyCtx, _ := json.Marshal(rcPayload)

			isEcho := item.IsSelf ||
				(rawLogin != "" && c.selfSet[strings.ToLower(rawLogin)]) ||
				(viewerLogin != "" && rawLogin != "" && strings.EqualFold(rawLogin, viewerLogin))

			label := target.Label
			if label == "" {
				label = owner + "/" + repo
			}
			ts := item.CreatedAtMS
			if ts <= 0 {
				ts = c.now().UnixMilli()
			}

			payload := connector.InboundPayload{
				ID:           itemID,
				Source:       "github:gh",
				Platform:     string(Platform),
				AccountID:    c.cfg.AccountID,
				GroupID:      target.ContainerID,
				GroupName:    label,
				SenderID:     senderID,
				SenderName:   senderName,
				ParentID:     parentID,
				RootID:       rootID,
				ReplyContext: replyCtx,
				Type:         1,
				Content:      item.Content,
				Timestamp:    ts,
				IsEcho:       isEcho,
			}

			pushResp, err := c.relay.Push(ctx, payload)
			if err != nil {
				targetPushFailed = true
				report.PushErrors++
				if firstErr == nil {
					firstErr = fmt.Errorf("push %s/%s: %w", target.ContainerID, itemID, err)
					errCode = "relay_push_failed"
				}
				continue
			}
			if !pushResp.Allowed {
				report.RelayBlocked++
				if pushResp.Action == "blocked_unmonitored" || pushResp.Action == "blocked_unexposed" {
					targetPushFailed = true
					continue
				}
				if err := c.cursors.MarkSeen(target.ContainerID, itemID, payload.Timestamp); err != nil && firstErr == nil {
					firstErr = err
					errCode = "cursor_error"
				}
				if itemUpdatedMS > maxUpdatedMS {
					maxUpdatedMS = itemUpdatedMS
				}
				continue
			}

			report.Forwarded++
			targetForwarded++
			if err := c.cursors.MarkSeen(target.ContainerID, itemID, payload.Timestamp); err != nil && firstErr == nil {
				firstErr = err
				errCode = "cursor_error"
			}
			if itemUpdatedMS > maxUpdatedMS {
				maxUpdatedMS = itemUpdatedMS
			}
		}

		if !opts.SkipRelay && c.stats != nil {
			if err := c.stats.Record(target.ContainerID, int64(len(items)), targetForwarded, c.now()); err != nil && firstErr == nil {
				firstErr = err
				errCode = "stats_error"
			}
		}

		if !opts.SkipRelay && !seeded && !targetPushFailed && !hitMaxForward {
			if err := c.cursors.MarkSeeded(target.ContainerID); err != nil && firstErr == nil {
				firstErr = err
				errCode = "cursor_error"
			}
		}

		if !opts.SkipRelay && !targetPushFailed && !hitMaxForward && maxUpdatedMS > 0 && c.watermarks != nil {
			if err := c.watermarks.Advance(target.ContainerID, time.UnixMilli(maxUpdatedMS).UTC()); err != nil && firstErr == nil {
				firstErr = err
				errCode = "watermark_error"
			}
		}
	}

	c.recordPollStatus(errCode)
	return report, firstErr
}

func (c *Connector) Execute(ctx context.Context, req connector.ActionRequest) (connector.ActionResponse, error) {
	c.statusMu.RLock()
	target, ok := c.targets[req.Target.ContainerID]
	c.statusMu.RUnlock()
	if !ok || !target.Enabled {
		return connector.ActionResponse{
			ActionID:   req.ActionID,
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "target_not_configured",
		}, nil
	}

	var rc replyContextPayload
	if len(req.ReplyContext) > 0 {
		if err := json.Unmarshal(req.ReplyContext, &rc); err != nil {
			return connector.ActionResponse{
				ActionID:   req.ActionID,
				Status:     "failed",
				Submitted:  connector.BoolPtr(false),
				ReasonCode: "invalid_reply_context",
			}, nil
		}
	}

	if rcOwner := strings.TrimSpace(rc.Owner); rcOwner != "" && !strings.EqualFold(rcOwner, target.Owner) {
		return connector.ActionResponse{
			ActionID:   req.ActionID,
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "target_mismatch",
		}, nil
	}
	if rcRepo := strings.TrimSpace(rc.Repo); rcRepo != "" && !strings.EqualFold(rcRepo, target.Repo) {
		return connector.ActionResponse{
			ActionID:   req.ActionID,
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "target_mismatch",
		}, nil
	}

	if rc.IssueNumber < 0 {
		return connector.ActionResponse{
			ActionID:   req.ActionID,
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "invalid_reply_context",
		}, nil
	}
	issueNumber := rc.IssueNumber
	if rootNum, ok := ParseIssueID(req.Target.RootID); ok {
		if issueNumber > 0 && issueNumber != rootNum {
			return connector.ActionResponse{
				ActionID:   req.ActionID,
				Status:     "failed",
				Submitted:  connector.BoolPtr(false),
				ReasonCode: "target_mismatch",
			}, nil
		}
		if issueNumber == 0 {
			issueNumber = rootNum
		}
	}
	if issueNumber == 0 {
		if contentNum, ok := ParseIssueID(req.Target.ContentID); ok {
			issueNumber = contentNum
		}
	}
	if issueNumber <= 0 {
		return connector.ActionResponse{
			ActionID:   req.ActionID,
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "invalid_reply_context",
		}, nil
	}

	authorLogin := strings.TrimSpace(rc.AuthorLogin)
	if authorLogin != "" && !ValidGitHubLogin(authorLogin) {
		return connector.ActionResponse{
			ActionID:   req.ActionID,
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "invalid_reply_context",
		}, nil
	}

	text := req.Text
	if req.Kind == string(contracts.ActionThreadReply) &&
		c.cfg.IsAutoMention() &&
		authorLogin != "" &&
		!c.selfSet[strings.ToLower(authorLogin)] {
		text = FormatReplyText(req.Text, authorLogin, true)
	}

	execCtx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.GH.TimeoutSec)*time.Second)
	defer cancel()
	result, err := c.driver.PostReply(execCtx, ReplyRequest{
		Target:       target,
		Owner:        target.Owner,
		Repo:         target.Repo,
		IssueNumber:  issueNumber,
		ReplyToID:    strings.TrimSpace(req.Target.ContentID),
		ReplyToLogin: authorLogin,
		Text:         text,
	})
	if err != nil {
		if result.Status == "failed" && result.Submitted != nil && !*result.Submitted {
			return connector.ActionResponse{
				ActionID:   req.ActionID,
				Status:     "failed",
				Submitted:  connector.BoolPtr(false),
				ReasonCode: result.ReasonCode,
				Detail:     result.Detail,
			}, err
		}
		return connector.ActionResponse{
			ActionID:   req.ActionID,
			Status:     "unknown",
			ReasonCode: result.ReasonCode,
		}, err
	}
	return connector.ActionResponse{
		ActionID:   req.ActionID,
		Status:     result.Status,
		Submitted:  result.Submitted,
		ExternalID: result.ExternalID,
		ReasonCode: result.ReasonCode,
		Detail:     result.Detail,
	}, nil
}

func (c *Connector) saveConfigLocked() error {
	if c.configPath == "" {
		return nil
	}
	data, err := json.MarshalIndent(c.cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return connector.AtomicWriteFile(c.configPath, data, 0600)
}

func parseGitHubSingleInput(raw string) (owner, repo string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", fmt.Errorf("target url or container_id is required")
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.User != nil ||
			(strings.ToLower(u.Hostname()) != "github.com" && strings.ToLower(u.Hostname()) != "www.github.com") {
			return "", "", fmt.Errorf("url must point to https://github.com/<owner>/<repo>")
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) != 2 || !ValidOwner(parts[0]) || !ValidRepo(parts[1]) {
			return "", "", fmt.Errorf("url path must be /<owner>/<repo>")
		}
		return parts[0], parts[1], nil
	}
	if strings.Contains(raw, ":") {
		o, r, ok := ParseContainerID(raw)
		if !ok {
			return "", "", fmt.Errorf("invalid github container_id %q", raw)
		}
		return o, r, nil
	}
	if strings.Contains(raw, "/") {
		parts := strings.Split(strings.Trim(raw, "/"), "/")
		if len(parts) != 2 || !ValidOwner(parts[0]) || !ValidRepo(parts[1]) {
			return "", "", fmt.Errorf("invalid github repo %q", raw)
		}
		return parts[0], parts[1], nil
	}
	return "", "", fmt.Errorf("invalid github target %q", raw)
}

func parseGitHubTargetInput(rawURL, rawContainerID string) (owner, repo, containerID, canonicalURL string, err error) {
	u := strings.TrimSpace(rawURL)
	cid := strings.TrimSpace(rawContainerID)
	if u == "" && cid == "" {
		return "", "", "", "", fmt.Errorf("url or container_id is required")
	}
	var urlOwner, urlRepo, cidOwner, cidRepo string
	if u != "" {
		urlOwner, urlRepo, err = parseGitHubSingleInput(u)
		if err != nil {
			return "", "", "", "", err
		}
	}
	if cid != "" {
		cidOwner, cidRepo, err = parseGitHubSingleInput(cid)
		if err != nil {
			return "", "", "", "", err
		}
	}
	if urlOwner != "" && cidOwner != "" && (!strings.EqualFold(urlOwner, cidOwner) || !strings.EqualFold(urlRepo, cidRepo)) {
		return "", "", "", "", fmt.Errorf("url and container_id refer to different repositories")
	}
	owner, repo = urlOwner, urlRepo
	if owner == "" {
		owner, repo = cidOwner, cidRepo
	}
	owner = strings.ToLower(owner)
	repo = strings.ToLower(repo)
	return owner, repo, FormatContainerID(owner, repo), "https://github.com/" + owner + "/" + repo, nil
}

func (c *Connector) ControlTarget(_ context.Context, req connector.TargetControlRequest) (connector.TargetControlResponse, error) {
	c.statusMu.Lock()
	defer c.statusMu.Unlock()

	switch req.Action {
	case "set_enabled":
		if req.Enabled == nil {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusBadRequest,
				Code:       "invalid_request",
				Message:    "enabled is required",
			}
		}
		cid := strings.TrimSpace(req.ContainerID)
		if cid == "" {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusBadRequest,
				Code:       "invalid_request",
				Message:    "container_id is required",
			}
		}
		cur, ok := c.targets[cid]
		if !ok {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusNotFound,
				Code:       "target_not_found",
				Message:    fmt.Sprintf("target %q not found", cid),
			}
		}
		enabled := *req.Enabled
		prevTarget := cur
		prevCfgTargets := append([]TargetConfig(nil), c.cfg.Targets...)
		cur.Enabled = enabled
		c.targets[cid] = cur
		for i := range c.cfg.Targets {
			if c.cfg.Targets[i].ContainerID == cid {
				c.cfg.Targets[i].Enabled = enabled
				break
			}
		}

		persisted := false
		if c.configPath != "" {
			if err := c.saveConfigLocked(); err != nil {
				c.targets[cid] = prevTarget
				c.cfg.Targets = prevCfgTargets
				return connector.TargetControlResponse{}, &connector.ControlError{
					HTTPStatus: http.StatusInternalServerError,
					Code:       "persist_failed",
					Message:    err.Error(),
				}
			}
			persisted = true
		}

		return connector.TargetControlResponse{
			OK:          true,
			Platform:    string(Platform),
			Action:      req.Action,
			ContainerID: cid,
			Enabled:     enabled,
			Persisted:   persisted,
			Targets:     c.targetsSnapshotLocked(),
			RequestID:   req.RequestID,
		}, nil

	case "add":
		owner, repo, cid, canonicalURL, err := parseGitHubTargetInput(req.URL, req.ContainerID)
		if err != nil {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusBadRequest,
				Code:       "invalid_target",
				Message:    err.Error(),
			}
		}
		for existingCID := range c.targets {
			if strings.EqualFold(existingCID, cid) {
				return connector.TargetControlResponse{}, &connector.ControlError{
					HTTPStatus: http.StatusConflict,
					Code:       "target_exists",
					Message:    fmt.Sprintf("target %q already exists", cid),
				}
			}
		}
		label := strings.TrimSpace(req.Label)
		if label == "" {
			label = owner + "/" + repo
		}
		target := TargetConfig{
			ContainerID: cid,
			Label:       label,
			Owner:       owner,
			Repo:        repo,
			URL:         canonicalURL,
			Enabled:     true,
			PollLimit:   30,
		}
		prevCfgTargets := append([]TargetConfig(nil), c.cfg.Targets...)
		c.targets[cid] = target
		c.cfg.Targets = append(c.cfg.Targets, target)

		persisted := false
		if c.configPath != "" {
			if err := c.saveConfigLocked(); err != nil {
				delete(c.targets, cid)
				c.cfg.Targets = prevCfgTargets
				return connector.TargetControlResponse{}, &connector.ControlError{
					HTTPStatus: http.StatusInternalServerError,
					Code:       "persist_failed",
					Message:    err.Error(),
				}
			}
			persisted = true
		}

		return connector.TargetControlResponse{
			OK:          true,
			Platform:    string(Platform),
			Action:      req.Action,
			ContainerID: cid,
			Enabled:     true,
			Persisted:   persisted,
			Targets:     c.targetsSnapshotLocked(),
			RequestID:   req.RequestID,
		}, nil

	case "remove":
		cid := strings.TrimSpace(req.ContainerID)
		if cid == "" {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusBadRequest,
				Code:       "invalid_request",
				Message:    "container_id is required",
			}
		}
		prevTarget, exists := c.targets[cid]
		if !exists {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusNotFound,
				Code:       "target_not_found",
				Message:    fmt.Sprintf("target %q not found", cid),
			}
		}
		prevCfgTargets := append([]TargetConfig(nil), c.cfg.Targets...)
		delete(c.targets, cid)
		filtered := make([]TargetConfig, 0, len(c.cfg.Targets))
		for _, t := range c.cfg.Targets {
			if t.ContainerID != cid {
				filtered = append(filtered, t)
			}
		}
		c.cfg.Targets = filtered

		persisted := false
		if c.configPath != "" {
			if err := c.saveConfigLocked(); err != nil {
				c.targets[cid] = prevTarget
				c.cfg.Targets = prevCfgTargets
				return connector.TargetControlResponse{}, &connector.ControlError{
					HTTPStatus: http.StatusInternalServerError,
					Code:       "persist_failed",
					Message:    err.Error(),
				}
			}
			persisted = true
		}

		return connector.TargetControlResponse{
			OK:          true,
			Platform:    string(Platform),
			Action:      req.Action,
			ContainerID: cid,
			Enabled:     false,
			Persisted:   persisted,
			Targets:     c.targetsSnapshotLocked(),
			RequestID:   req.RequestID,
		}, nil

	case "set_search_enabled":
		return connector.TargetControlResponse{}, &connector.ControlError{
			HTTPStatus: http.StatusNotImplemented,
			Code:       "unsupported",
			Message:    "github connector does not support search targets",
		}

	default:
		return connector.TargetControlResponse{}, &connector.ControlError{
			HTTPStatus: http.StatusBadRequest,
			Code:       "invalid_action",
			Message:    fmt.Sprintf("unsupported action %q", req.Action),
		}
	}
}
