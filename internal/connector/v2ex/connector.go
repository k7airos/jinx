package v2ex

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

type PollReport struct {
	TargetsPolled     int
	CommentsFetched   int
	Forwarded         int
	SkippedSeen       int
	SkippedHistorical int
	PushErrors        int
}

type replyContextPayload struct {
	TopicID       string `json:"topic_id,omitempty"`
	ReplyID       string `json:"reply_id,omitempty"`
	ReplyNo       int    `json:"reply_no,omitempty"`
	ReplyToMember string `json:"reply_to_member,omitempty"`
	PageURL       string `json:"page_url,omitempty"`
	Permalink     string `json:"permalink,omitempty"`
}

type Connector struct {
	cfg               Config
	driver            Driver
	relay             *connector.RelayClient
	cursors           *connector.CursorStore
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
		driver = NewEgoDriver(cfg.Ego)
	}
	relayClient, err := connector.NewRelayClient(cfg.RelayURL, 10*time.Second)
	if err != nil {
		return nil, err
	}
	cursors, err := connector.OpenCursorStore(filepath.Join(cfg.StateDir, "cursor.json"))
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
	selfSet := make(map[string]bool, len(cfg.SelfUsernames))
	for _, username := range cfg.SelfUsernames {
		selfSet[strings.ToLower(username)] = true
	}
	c := &Connector{
		cfg:       cfg,
		driver:    driver,
		relay:     relayClient,
		cursors:   cursors,
		idem:      idem,
		stats:     stats,
		overrides: overrides,
		targets:   targets,
		selfSet:   selfSet,
		now:       time.Now,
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
func (c *Connector) ConnectorName() string        { return "v2ex-ego-connector" }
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
		fetchCtx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.Ego.TimeoutSec)*time.Second)
		comments, viewerUsername, err := c.driver.FetchComments(fetchCtx, target)
		cancel()
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("fetch comments for %s: %w", target.ContainerID, err)
				errCode = "fetch_failed"
			}
			continue
		}
		if target.PollLimit > 0 && len(comments) > target.PollLimit {
			comments = comments[len(comments)-target.PollLimit:]
		}
		report.CommentsFetched += len(comments)
		seeded := c.cursors.IsSeeded(target.ContainerID)
		targetPushFailed := false
		targetForwarded := int64(0)

		for _, comment := range comments {
			replyID := NormalizeReplyID(comment.ReplyID)
			if replyID == "" || strings.TrimSpace(comment.Content) == "" {
				continue
			}
			if c.cursors.HasSeen(target.ContainerID, replyID) {
				report.SkippedSeen++
				continue
			}
			if !seeded && comment.TimestampMS > 0 && comment.TimestampMS < cutoffMS {
				if err := c.cursors.MarkSeen(target.ContainerID, replyID, comment.TimestampMS); err != nil && firstErr == nil {
					firstErr = err
					errCode = "cursor_error"
				}
				report.SkippedHistorical++
				continue
			}

			topicID := strings.TrimSpace(comment.TopicID)
			if topicID == "" {
				topicID = target.TopicID
			}
			senderID := strings.TrimSpace(comment.SenderID)
			senderName := strings.TrimSpace(comment.SenderName)
			if senderName == "" {
				senderName = senderID
			}
			replyCtx, _ := json.Marshal(replyContextPayload{
				TopicID:       topicID,
				ReplyID:       replyID,
				ReplyNo:       comment.Floor,
				ReplyToMember: senderID,
				PageURL:       target.URL,
				Permalink:     "https://www.v2ex.com/t/" + topicID + "#r_" + replyID,
			})
			isEcho := comment.IsSelf ||
				(senderID != "" && c.selfSet[strings.ToLower(senderID)]) ||
				(viewerUsername != "" && senderID != "" && strings.EqualFold(senderID, viewerUsername))
			label := target.Label
			if label == "" {
				label = target.ContainerID
			}
			payload := connector.InboundPayload{
				ID:           replyID,
				Source:       "v2ex:ego",
				Platform:     string(Platform),
				AccountID:    c.cfg.AccountID,
				GroupID:      target.ContainerID,
				GroupName:    label,
				SenderID:     senderID,
				SenderName:   senderName,
				ReplyContext: replyCtx,
				Type:         1,
				Content:      comment.Content,
				Timestamp:    comment.TimestampMS,
				IsEcho:       isEcho,
			}
			if payload.Timestamp <= 0 {
				payload.Timestamp = c.now().UnixMilli()
			}
			if _, err := c.relay.Push(ctx, payload); err != nil {
				targetPushFailed = true
				report.PushErrors++
				if firstErr == nil {
					firstErr = fmt.Errorf("push %s/%s: %w", target.ContainerID, replyID, err)
					errCode = "relay_push_failed"
				}
				continue
			}
			report.Forwarded++
			targetForwarded++
			if err := c.cursors.MarkSeen(target.ContainerID, replyID, payload.Timestamp); err != nil && firstErr == nil {
				firstErr = err
				errCode = "cursor_error"
			}
		}

		if c.stats != nil {
			if err := c.stats.Record(target.ContainerID, int64(len(comments)), targetForwarded, c.now()); err != nil && firstErr == nil {
				firstErr = err
				errCode = "stats_error"
			}
		}

		if !seeded && !targetPushFailed {
			if err := c.cursors.MarkSeeded(target.ContainerID); err != nil && firstErr == nil {
				firstErr = err
				errCode = "cursor_error"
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
	if rcTopic := strings.TrimSpace(rc.TopicID); rcTopic != "" && rcTopic != target.TopicID {
		return connector.ActionResponse{
			ActionID:   req.ActionID,
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "target_mismatch",
		}, nil
	}
	replyToMember := strings.TrimSpace(rc.ReplyToMember)
	if replyToMember != "" && !usernamePattern.MatchString(replyToMember) {
		return connector.ActionResponse{
			ActionID:   req.ActionID,
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "invalid_reply_context",
		}, nil
	}
	replyToID := NormalizeReplyID(req.Target.ContentID)
	text := req.Text
	if req.Kind == string(contracts.ActionThreadReply) &&
		replyToID != "" &&
		replyToMember != "" &&
		!c.selfSet[strings.ToLower(replyToMember)] {
		text = FormatReplyText(req.Text, replyToMember, c.cfg.IsAutoMention())
	}

	execCtx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.Ego.TimeoutSec)*time.Second)
	defer cancel()
	result, err := c.driver.PostReply(execCtx, ReplyRequest{
		Target:        target,
		TopicID:       target.TopicID,
		ReplyToID:     replyToID,
		ReplyToMember: replyToMember,
		ReplyToFloor:  rc.ReplyNo,
		Text:          text,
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

func parseV2EXSingleInput(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("target url or container_id is required")
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.User != nil ||
			(u.Hostname() != "www.v2ex.com" && u.Hostname() != "v2ex.com") {
			return "", fmt.Errorf("url must point to https://www.v2ex.com/t/<id>")
		}
		trimmedPath := strings.Trim(u.Path, "/")
		parts := strings.Split(trimmedPath, "/")
		if len(parts) != 2 || parts[0] != "t" || !topicIDPattern.MatchString(parts[1]) {
			return "", fmt.Errorf("url path must be /t/<id>")
		}
		return parts[1], nil
	}
	if strings.Contains(raw, ":") {
		platform, local, ok := contracts.ParseContainerID(raw)
		if !ok || platform != Platform {
			return "", fmt.Errorf("invalid v2ex container_id %q", raw)
		}
		match := containerTopicPattern.FindStringSubmatch(local)
		if match == nil {
			return "", fmt.Errorf("invalid v2ex topic id in %q", raw)
		}
		return match[1], nil
	}
	if !topicIDPattern.MatchString(raw) {
		return "", fmt.Errorf("invalid v2ex topic id %q", raw)
	}
	return raw, nil
}

func parseV2EXTargetInput(rawURL, rawContainerID string) (topicID, containerID, canonicalURL string, err error) {
	u := strings.TrimSpace(rawURL)
	cid := strings.TrimSpace(rawContainerID)
	if u == "" && cid == "" {
		return "", "", "", fmt.Errorf("url or container_id is required")
	}
	var fromURL, fromCID string
	if u != "" {
		fromURL, err = parseV2EXSingleInput(u)
		if err != nil {
			return "", "", "", err
		}
	}
	if cid != "" {
		fromCID, err = parseV2EXSingleInput(cid)
		if err != nil {
			return "", "", "", err
		}
	}
	if fromURL != "" && fromCID != "" && fromURL != fromCID {
		return "", "", "", fmt.Errorf("url and container_id refer to different topics")
	}
	topicID = fromURL
	if topicID == "" {
		topicID = fromCID
	}
	return topicID, string(Platform) + ":t-" + topicID, "https://www.v2ex.com/t/" + topicID, nil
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
		topicID, cid, canonicalURL, err := parseV2EXTargetInput(req.URL, req.ContainerID)
		if err != nil {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusBadRequest,
				Code:       "invalid_target",
				Message:    err.Error(),
			}
		}
		if _, exists := c.targets[cid]; exists {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusConflict,
				Code:       "target_exists",
				Message:    fmt.Sprintf("target %q already exists", cid),
			}
		}
		target := TargetConfig{
			ContainerID: cid,
			Label:       strings.TrimSpace(req.Label),
			TopicID:     topicID,
			URL:         canonicalURL,
			Enabled:     true,
			PollLimit:   20,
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
			Message:    "v2ex connector does not support search targets",
		}

	default:
		return connector.TargetControlResponse{}, &connector.ControlError{
			HTTPStatus: http.StatusBadRequest,
			Code:       "invalid_action",
			Message:    fmt.Sprintf("unsupported action %q", req.Action),
		}
	}
}
