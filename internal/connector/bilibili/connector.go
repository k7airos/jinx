package bilibili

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

type PollOptions struct {
	SkipRelay         bool
	IncludeHistorical bool
	MaxForward        int
}

type PollReport struct {
	VideosDiscovered  int
	TargetsPolled     int
	CommentsFetched   int
	Forwarded         int
	RelayBlocked      int
	SkippedSeen       int
	SkippedHistorical int
	PushErrors        int
	FetchedComments   []Comment `json:"-"`
}

type replyContextPayload struct {
	OID         string `json:"oid,omitempty"`
	BVID        string `json:"bvid,omitempty"`
	CommentType int    `json:"comment_type,omitempty"`
	RPID        string `json:"rpid,omitempty"`
	Root        string `json:"root,omitempty"`
	Parent      string `json:"parent,omitempty"`
	PageURL     string `json:"page_url,omitempty"`
	Permalink   string `json:"permalink,omitempty"`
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
	staticTargets     map[string]bool
	selfSet           map[string]bool
	configPath        string
	pollMu            sync.Mutex
	statusMu          sync.RWMutex
	resolvedOIDs      map[string]string
	lastSearchAt      time.Time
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
	staticTargets := make(map[string]bool, len(cfg.Targets))
	resolvedOIDs := make(map[string]string, len(cfg.Targets))
	for _, t := range cfg.Targets {
		targets[t.ContainerID] = t
		staticTargets[t.ContainerID] = true
		if t.OID != "" {
			resolvedOIDs[t.ContainerID] = t.OID
		}
	}
	selfSet := make(map[string]bool, len(cfg.SelfMIDs))
	for _, mid := range cfg.SelfMIDs {
		selfSet[mid] = true
	}
	c := &Connector{
		cfg:           cfg,
		driver:        driver,
		relay:         relayClient,
		cursors:       cursors,
		idem:          idem,
		stats:         stats,
		overrides:     overrides,
		targets:       targets,
		staticTargets: staticTargets,
		resolvedOIDs:  resolvedOIDs,
		selfSet:       selfSet,
		now:           time.Now,
	}
	c.server = connector.NewServer(connector.ServerOptions{
		Executor: c,
		Store:    idem,
		DryRun:   cfg.IsDryRun(),
		Now:      func() time.Time { return c.now() },
	})
	return c, nil
}

// SetConfigPath enables atomic persistence of runtime target and search-target
// changes back to the connector's JSON config file.
func (c *Connector) SetConfigPath(path string) {
	c.statusMu.Lock()
	c.configPath = strings.TrimSpace(path)
	c.statusMu.Unlock()
}

func (c *Connector) Handler() http.Handler              { return c.server.Handler() }
func (c *Connector) IsDryRun() bool                     { return c.server.IsDryRun() }
func (c *Connector) Platform() contracts.Platform       { return contracts.PlatformBilibili }
func (c *Connector) AccountID() string                  { return c.cfg.AccountID }
func (c *Connector) ConnectorName() string              { return "bilibili-ego-connector" }
func (c *Connector) Capabilities() []contracts.ActionKind {
	return []contracts.ActionKind{contracts.ActionReplyText, contracts.ActionThreadReply}
}

func (c *Connector) Health(ctx context.Context) (bool, string) {
	return c.driver.Health(ctx)
}

func (c *Connector) SearchVideos(ctx context.Context, query SearchQuery) ([]VideoCandidate, error) {
	searcher, ok := c.driver.(VideoSearcher)
	if !ok {
		return nil, fmt.Errorf("bilibili driver does not support video search")
	}
	searchCtx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.Ego.TimeoutSec)*time.Second)
	defer cancel()
	return searcher.SearchVideos(searchCtx, query)
}

func (c *Connector) targetsSnapshotLocked() []connector.HealthTarget {
	now := c.now()
	targets := make([]connector.HealthTarget, 0, len(c.targets))
	for _, t := range c.targets {
		source := "search"
		if c.staticTargets[t.ContainerID] {
			source = "static"
		}
		var stats *connector.TargetStats
		if c.stats != nil {
			stats = c.stats.GetAt(t.ContainerID, now)
		}
		targets = append(targets, connector.HealthTarget{
			ContainerID: t.ContainerID,
			Label:       t.Label,
			URL:         t.URL,
			Source:      source,
			Enabled:     t.Enabled,
			Stats:       stats,
		})
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].ContainerID < targets[j].ContainerID })
	return targets
}

func (c *Connector) searchTargetsLocked() []connector.SearchTargetStatus {
	if len(c.cfg.SearchTargets) == 0 {
		return nil
	}
	out := make([]connector.SearchTargetStatus, 0, len(c.cfg.SearchTargets))
	for _, st := range c.cfg.SearchTargets {
		out = append(out, connector.SearchTargetStatus{
			Keyword:   st.Keyword,
			Order:     st.Order,
			MaxVideos: st.MaxVideos,
			Enabled:   st.Enabled,
		})
	}
	return out
}

func (c *Connector) SearchTargets() []connector.SearchTargetStatus {
	c.statusMu.RLock()
	defer c.statusMu.RUnlock()
	return c.searchTargetsLocked()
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

func (c *Connector) recordPollStatus(errCode string) {
	now := c.now().UTC()
	c.statusMu.Lock()
	c.lastPollAt = &now
	c.lastPollErrorCode = errCode
	c.statusMu.Unlock()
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

func (c *Connector) snapshotSearchTargets() []SearchTargetConfig {
	c.statusMu.RLock()
	defer c.statusMu.RUnlock()
	out := make([]SearchTargetConfig, len(c.cfg.SearchTargets))
	copy(out, c.cfg.SearchTargets)
	return out
}

func (c *Connector) hasEnabledSearchTargets() bool {
	c.statusMu.RLock()
	defer c.statusMu.RUnlock()
	for _, st := range c.cfg.SearchTargets {
		if st.Enabled {
			return true
		}
	}
	return false
}

func (c *Connector) resolveSearchTargets(ctx context.Context) (int, error) {
	if !c.hasEnabledSearchTargets() {
		return 0, nil
	}
	now := c.now()
	c.statusMu.RLock()
	lastSearch := c.lastSearchAt
	c.statusMu.RUnlock()
	if !lastSearch.IsZero() && now.Sub(lastSearch) < time.Duration(c.cfg.SearchRefreshSec)*time.Second {
		return 0, nil
	}

	searcher, ok := c.driver.(VideoSearcher)
	if !ok {
		return 0, fmt.Errorf("search_targets configured but driver does not support video search")
	}

	discovered := 0
	var firstErr error
	for _, st := range c.snapshotSearchTargets() {
		if !st.Enabled {
			continue
		}
		if ctx.Err() != nil {
			if firstErr == nil {
				firstErr = ctx.Err()
			}
			break
		}
		limit := st.MaxVideos * 3
		if limit < 5 {
			limit = 5
		}
		if limit > 20 {
			limit = 20
		}
		searchCtx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.Ego.TimeoutSec)*time.Second)
		candidates, err := searcher.SearchVideos(searchCtx, SearchQuery{
			Keyword: st.Keyword,
			Order:   st.Order,
			Limit:   limit,
		})
		cancel()
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("search %q: %w", st.Keyword, err)
			}
			continue
		}

		addedForRule := 0
		c.statusMu.Lock()
		for _, cand := range candidates {
			if addedForRule >= st.MaxVideos {
				break
			}
			if cand.CommentCount < st.MinComments {
				continue
			}
			cid := string(contracts.PlatformBilibili) + ":" + cand.BVID
			if existing, exists := c.targets[cid]; exists {
				if cand.OID != "" && existing.OID == "" {
					existing.OID = cand.OID
					c.targets[cid] = existing
					c.resolvedOIDs[cid] = cand.OID
				}
				if existing.Enabled && !c.staticTargets[cid] {
					addedForRule++
				}
				continue
			}
			enabled := true
			if c.overrides != nil {
				if overrideEnabled, hasOverride := c.overrides.Get(cid); hasOverride && !overrideEnabled {
					enabled = false
				}
			}
			c.targets[cid] = TargetConfig{
				ContainerID:   cid,
				Label:         cand.Title,
				BVID:          cand.BVID,
				OID:           cand.OID,
				CommentType:   st.CommentType,
				URL:           cand.URL,
				Enabled:       enabled,
				PollLimit:     st.PollLimit,
				SortMode:      st.SortMode,
				SubReplyLimit: st.SubReplyLimit,
			}
			if cand.OID != "" {
				c.resolvedOIDs[cid] = cand.OID
			}
			if enabled {
				addedForRule++
				discovered++
			}
		}
		c.statusMu.Unlock()
	}

	c.statusMu.Lock()
	c.lastSearchAt = c.now()
	c.statusMu.Unlock()
	return discovered, firstErr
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

	discovered, searchErr := c.resolveSearchTargets(ctx)
	report.VideosDiscovered = discovered
	if searchErr != nil {
		firstErr = searchErr
		errCode = "search_failed"
	}

	targets := c.snapshotEnabledTargets()
	for _, target := range targets {
		if ctx.Err() != nil {
			if firstErr == nil {
				firstErr = ctx.Err()
				errCode = "context_canceled"
			}
			break
		}
		report.TargetsPolled++
		fetchCtx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.Ego.TimeoutSec)*time.Second)
		comments, viewerMID, err := c.driver.FetchComments(fetchCtx, target)
		cancel()
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("fetch comments for %s: %w", target.ContainerID, err)
				errCode = "fetch_failed"
			}
			continue
		}
		report.CommentsFetched += len(comments)
		seeded := c.cursors.IsSeeded(target.ContainerID)
		targetPushFailed := false
		targetForwarded := int64(0)

		for _, comment := range comments {
			report.FetchedComments = append(report.FetchedComments, comment)

			oid := comment.OID
			if oid == "" {
				oid = target.OID
			}
			if target.OID == "" && oidPattern.MatchString(oid) {
				c.statusMu.Lock()
				c.resolvedOIDs[target.ContainerID] = oid
				c.statusMu.Unlock()
			}
			if target.Label == "" && comment.VideoTitle != "" {
				target.Label = comment.VideoTitle
				c.statusMu.Lock()
				if cur, ok := c.targets[target.ContainerID]; ok && cur.Label == "" {
					cur.Label = comment.VideoTitle
					c.targets[target.ContainerID] = cur
				}
				c.statusMu.Unlock()
			}

			if opts.SkipRelay {
				continue
			}

			if opts.MaxForward > 0 && report.Forwarded >= opts.MaxForward {
				break
			}
			if c.cursors.HasSeen(target.ContainerID, comment.RPID) {
				report.SkippedSeen++
				continue
			}
			if !opts.IncludeHistorical && !seeded && comment.TimestampMS > 0 && comment.TimestampMS < cutoffMS {
				if err := c.cursors.MarkSeen(target.ContainerID, comment.RPID, comment.TimestampMS); err != nil && firstErr == nil {
					firstErr = err
					errCode = "cursor_error"
				}
				report.SkippedHistorical++
				continue
			}

			commentType := comment.CommentType
			if commentType == 0 {
				commentType = target.CommentType
			}
			bvid := comment.BVID
			if bvid == "" {
				bvid = target.BVID
			}
			permalink := ""
			if bvid != "" && comment.RPID != "" {
				permalink = "https://www.bilibili.com/video/" + bvid + "#reply" + comment.RPID
			}
			replyCtx, _ := json.Marshal(replyContextPayload{
				OID:         oid,
				BVID:        bvid,
				CommentType: commentType,
				RPID:        comment.RPID,
				Root:        comment.RootID,
				Parent:      comment.ParentID,
				PageURL:     target.URL,
				Permalink:   permalink,
			})
			isEcho := comment.IsSelf || c.selfSet[comment.SenderID] || (viewerMID != "" && comment.SenderID == viewerMID)
			label := target.Label
			if label == "" {
				label = target.ContainerID
			}
			senderName := comment.SenderName
			if senderName == "" {
				senderName = comment.SenderID
			}
			payload := connector.InboundPayload{
				ID:           comment.RPID,
				Source:       "bilibili:ego",
				Platform:     string(contracts.PlatformBilibili),
				AccountID:    c.cfg.AccountID,
				GroupID:      target.ContainerID,
				GroupName:    label,
				SenderID:     comment.SenderID,
				SenderName:   senderName,
				ParentID:     comment.ParentID,
				RootID:       comment.RootID,
				ReplyContext: replyCtx,
				Type:         1,
				Content:      comment.Content,
				Timestamp:    comment.TimestampMS,
				IsEcho:       isEcho,
			}
			if opts.IncludeHistorical || payload.Timestamp <= 0 {
				payload.Timestamp = c.now().UnixMilli()
			}
			pushResp, err := c.relay.Push(ctx, payload)
			if err != nil {
				targetPushFailed = true
				report.PushErrors++
				if firstErr == nil {
					firstErr = fmt.Errorf("push %s/%s: %w", target.ContainerID, comment.RPID, err)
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
				if err := c.cursors.MarkSeen(target.ContainerID, comment.RPID, payload.Timestamp); err != nil && firstErr == nil {
					firstErr = err
					errCode = "cursor_error"
				}
				continue
			}
			report.Forwarded++
			targetForwarded++
			if err := c.cursors.MarkSeen(target.ContainerID, comment.RPID, payload.Timestamp); err != nil && firstErr == nil {
				firstErr = err
				errCode = "cursor_error"
			}
		}

		if !opts.SkipRelay && c.stats != nil {
			if err := c.stats.Record(target.ContainerID, int64(len(comments)), targetForwarded, c.now()); err != nil && firstErr == nil {
				firstErr = err
				errCode = "stats_error"
			}
		}

		if !opts.SkipRelay && !seeded && !targetPushFailed {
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
	commentType := target.CommentType
	if commentType == 0 {
		commentType = 1
	}
	if rc.CommentType != 0 && rc.CommentType != commentType {
		return connector.ActionResponse{
			ActionID:   req.ActionID,
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "target_mismatch",
		}, nil
	}
	if rc.BVID != "" && target.BVID != "" && strings.TrimSpace(rc.BVID) != target.BVID {
		return connector.ActionResponse{
			ActionID:   req.ActionID,
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "target_mismatch",
		}, nil
	}
	oid := target.OID
	if oid == "" {
		c.statusMu.RLock()
		oid = c.resolvedOIDs[target.ContainerID]
		c.statusMu.RUnlock()
	}
	rcOID := strings.TrimSpace(rc.OID)
	if rcOID != "" {
		if !oidPattern.MatchString(rcOID) || (oid != "" && rcOID != oid) {
			return connector.ActionResponse{
				ActionID:   req.ActionID,
				Status:     "failed",
				Submitted:  connector.BoolPtr(false),
				ReasonCode: "target_mismatch",
			}, nil
		}
	}
	if oid != "" && !oidPattern.MatchString(oid) {
		return connector.ActionResponse{
			ActionID:   req.ActionID,
			Status:     "failed",
			Submitted:  connector.BoolPtr(false),
			ReasonCode: "invalid_target_oid",
		}, nil
	}
	rootID, parentID := "", ""
	if rpid := NormalizeReplyID(req.Target.ContentID); rpid != "" {
		parentID = rpid
		rootID = NormalizeReplyID(req.Target.RootID)
		if rootID == "" {
			rootID = rpid
		}
	}

	execCtx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.Ego.TimeoutSec)*time.Second)
	defer cancel()
	result, err := c.driver.PostReply(execCtx, ReplyRequest{
		Target:      target,
		OID:         oid,
		CommentType: commentType,
		RootID:      rootID,
		ParentID:    parentID,
		Text:        req.Text,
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

func parseBilibiliSingleInput(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("target url or container_id is required")
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.User != nil ||
			(u.Hostname() != "www.bilibili.com" && u.Hostname() != "bilibili.com") {
			return "", fmt.Errorf("url must point to https://www.bilibili.com/video/BV...")
		}
		trimmedPath := strings.Trim(u.Path, "/")
		parts := strings.Split(trimmedPath, "/")
		if len(parts) != 2 || parts[0] != "video" || !bvidPattern.MatchString(parts[1]) {
			return "", fmt.Errorf("url path must be /video/BV...")
		}
		return parts[1], nil
	}
	if strings.Contains(raw, ":") {
		platform, local, ok := contracts.ParseContainerID(raw)
		if !ok || platform != contracts.PlatformBilibili || !bvidPattern.MatchString(local) {
			return "", fmt.Errorf("invalid bilibili container_id %q", raw)
		}
		return local, nil
	}
	if !bvidPattern.MatchString(raw) {
		return "", fmt.Errorf("invalid bilibili bvid %q", raw)
	}
	return raw, nil
}

func parseBilibiliTargetInput(rawURL, rawContainerID string) (bvid, containerID, canonicalURL string, err error) {
	u := strings.TrimSpace(rawURL)
	cid := strings.TrimSpace(rawContainerID)
	if u == "" && cid == "" {
		return "", "", "", fmt.Errorf("url or container_id is required")
	}
	var fromURL, fromCID string
	if u != "" {
		fromURL, err = parseBilibiliSingleInput(u)
		if err != nil {
			return "", "", "", err
		}
	}
	if cid != "" {
		fromCID, err = parseBilibiliSingleInput(cid)
		if err != nil {
			return "", "", "", err
		}
	}
	if fromURL != "" && fromCID != "" && fromURL != fromCID {
		return "", "", "", fmt.Errorf("url and container_id refer to different videos")
	}
	bvid = fromURL
	if bvid == "" {
		bvid = fromCID
	}
	return bvid, string(contracts.PlatformBilibili) + ":" + bvid, "https://www.bilibili.com/video/" + bvid, nil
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
		cur.Enabled = enabled
		c.targets[cid] = cur

		persisted := false
		if c.staticTargets[cid] {
			prevCfgTargets := append([]TargetConfig(nil), c.cfg.Targets...)
			for i := range c.cfg.Targets {
				if c.cfg.Targets[i].ContainerID == cid {
					c.cfg.Targets[i].Enabled = enabled
					break
				}
			}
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
		} else if c.overrides != nil {
			if err := c.overrides.Set(cid, enabled); err != nil {
				c.targets[cid] = prevTarget
				return connector.TargetControlResponse{}, &connector.ControlError{
					HTTPStatus: http.StatusInternalServerError,
					Code:       "persist_failed",
					Message:    err.Error(),
				}
			}
			persisted = true
		}

		return connector.TargetControlResponse{
			OK:            true,
			Platform:      string(contracts.PlatformBilibili),
			Action:        req.Action,
			ContainerID:   cid,
			Enabled:       enabled,
			Persisted:     persisted,
			Targets:       c.targetsSnapshotLocked(),
			SearchTargets: c.searchTargetsLocked(),
			RequestID:     req.RequestID,
		}, nil

	case "add":
		bvid, cid, canonicalURL, err := parseBilibiliTargetInput(req.URL, req.ContainerID)
		if err != nil {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusBadRequest,
				Code:       "invalid_target",
				Message:    err.Error(),
			}
		}
		label := strings.TrimSpace(req.Label)
		if existing, exists := c.targets[cid]; exists && c.staticTargets[cid] {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusConflict,
				Code:       "target_exists",
				Message:    fmt.Sprintf("target %q already exists", existing.ContainerID),
			}
		}
		prevTarget, hadPrev := c.targets[cid]
		prevStatic := c.staticTargets[cid]
		prevCfgTargets := append([]TargetConfig(nil), c.cfg.Targets...)

		target := TargetConfig{
			ContainerID:   cid,
			Label:         label,
			BVID:          bvid,
			CommentType:   1,
			URL:           canonicalURL,
			Enabled:       true,
			PollLimit:     20,
			SortMode:      "time",
			SubReplyLimit: 0,
		}
		if hadPrev {
			if target.Label == "" {
				target.Label = prevTarget.Label
			}
			if prevTarget.OID != "" {
				target.OID = prevTarget.OID
			}
		}
		c.targets[cid] = target
		c.staticTargets[cid] = true
		c.cfg.Targets = append(c.cfg.Targets, target)

		persisted := false
		if c.configPath != "" {
			if err := c.saveConfigLocked(); err != nil {
				if hadPrev {
					c.targets[cid] = prevTarget
				} else {
					delete(c.targets, cid)
				}
				if prevStatic {
					c.staticTargets[cid] = true
				} else {
					delete(c.staticTargets, cid)
				}
				c.cfg.Targets = prevCfgTargets
				return connector.TargetControlResponse{}, &connector.ControlError{
					HTTPStatus: http.StatusInternalServerError,
					Code:       "persist_failed",
					Message:    err.Error(),
				}
			}
			persisted = true
		}
		if c.overrides != nil {
			_ = c.overrides.Delete(cid)
		}

		return connector.TargetControlResponse{
			OK:            true,
			Platform:      string(contracts.PlatformBilibili),
			Action:        req.Action,
			ContainerID:   cid,
			Enabled:       true,
			Persisted:     persisted,
			Targets:       c.targetsSnapshotLocked(),
			SearchTargets: c.searchTargetsLocked(),
			RequestID:     req.RequestID,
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
		wasStatic := c.staticTargets[cid]
		prevOID, hadOID := c.resolvedOIDs[cid]
		prevCfgTargets := append([]TargetConfig(nil), c.cfg.Targets...)

		delete(c.targets, cid)
		delete(c.staticTargets, cid)
		delete(c.resolvedOIDs, cid)
		if wasStatic {
			filtered := make([]TargetConfig, 0, len(c.cfg.Targets))
			for _, t := range c.cfg.Targets {
				if t.ContainerID != cid {
					filtered = append(filtered, t)
				}
			}
			c.cfg.Targets = filtered
		}

		persisted := false
		if wasStatic && c.configPath != "" {
			if err := c.saveConfigLocked(); err != nil {
				c.targets[cid] = prevTarget
				c.staticTargets[cid] = true
				if hadOID {
					c.resolvedOIDs[cid] = prevOID
				}
				c.cfg.Targets = prevCfgTargets
				return connector.TargetControlResponse{}, &connector.ControlError{
					HTTPStatus: http.StatusInternalServerError,
					Code:       "persist_failed",
					Message:    err.Error(),
				}
			}
			persisted = true
		} else if !wasStatic && c.overrides != nil {
			if err := c.overrides.Set(cid, false); err != nil {
				c.targets[cid] = prevTarget
				if hadOID {
					c.resolvedOIDs[cid] = prevOID
				}
				return connector.TargetControlResponse{}, &connector.ControlError{
					HTTPStatus: http.StatusInternalServerError,
					Code:       "persist_failed",
					Message:    err.Error(),
				}
			}
			persisted = true
		}

		return connector.TargetControlResponse{
			OK:            true,
			Platform:      string(contracts.PlatformBilibili),
			Action:        req.Action,
			ContainerID:   cid,
			Enabled:       false,
			Persisted:     persisted,
			Targets:       c.targetsSnapshotLocked(),
			SearchTargets: c.searchTargetsLocked(),
			RequestID:     req.RequestID,
		}, nil

	case "set_search_enabled":
		if req.Enabled == nil {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusBadRequest,
				Code:       "invalid_request",
				Message:    "enabled is required",
			}
		}
		kw := strings.TrimSpace(req.Keyword)
		if kw == "" {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusBadRequest,
				Code:       "invalid_request",
				Message:    "keyword is required",
			}
		}
		idx := -1
		for i, st := range c.cfg.SearchTargets {
			if st.Keyword == kw {
				idx = i
				break
			}
		}
		if idx < 0 {
			return connector.TargetControlResponse{}, &connector.ControlError{
				HTTPStatus: http.StatusNotFound,
				Code:       "search_target_not_found",
				Message:    fmt.Sprintf("search target %q not found", kw),
			}
		}
		enabled := *req.Enabled
		prevEnabled := c.cfg.SearchTargets[idx].Enabled
		prevLastSearch := c.lastSearchAt
		c.cfg.SearchTargets[idx].Enabled = enabled
		if enabled {
			c.lastSearchAt = time.Time{}
		}

		persisted := false
		if c.configPath != "" {
			if err := c.saveConfigLocked(); err != nil {
				c.cfg.SearchTargets[idx].Enabled = prevEnabled
				c.lastSearchAt = prevLastSearch
				return connector.TargetControlResponse{}, &connector.ControlError{
					HTTPStatus: http.StatusInternalServerError,
					Code:       "persist_failed",
					Message:    err.Error(),
				}
			}
			persisted = true
		}

		return connector.TargetControlResponse{
			OK:            true,
			Platform:      string(contracts.PlatformBilibili),
			Action:        req.Action,
			Enabled:       enabled,
			Persisted:     persisted,
			Targets:       c.targetsSnapshotLocked(),
			SearchTargets: c.searchTargetsLocked(),
			RequestID:     req.RequestID,
		}, nil

	default:
		return connector.TargetControlResponse{}, &connector.ControlError{
			HTTPStatus: http.StatusBadRequest,
			Code:       "invalid_action",
			Message:    fmt.Sprintf("unsupported action %q", req.Action),
		}
	}
}
