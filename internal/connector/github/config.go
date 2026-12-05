package github

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"

	"jinx/internal/connector"
	"jinx/internal/contracts"
)

var (
	// GitHub owner: 1..39 ASCII alnum or single internal hyphens (never starts/ends with '-', never contains "--").
	ownerPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
	// GitHub repo: 1..100 ASCII alnum, '.', '_', '-' (rejecting ".", "..", and any "..").
	repoPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// ValidOwner reports whether owner is a valid GitHub organization/user login
// without double hyphens so "<owner>--<repo>" parses unambiguously.
func ValidOwner(owner string) bool {
	return ownerPattern.MatchString(owner) && !strings.Contains(owner, "--")
}

// ValidRepo reports whether repo is a valid GitHub repository name safe for
// JINX container identifiers and API paths.
func ValidRepo(repo string) bool {
	return repoPattern.MatchString(repo) && repo != "." && repo != ".." && !strings.Contains(repo, "..")
}

// ValidGitHubLogin reports whether login is a valid GitHub user or app bot login
// (e.g. "example-user" or "dependabot[bot]").
func ValidGitHubLogin(login string) bool {
	trimmed := strings.TrimSpace(login)
	if trimmed == "" {
		return false
	}
	if strings.HasSuffix(trimmed, "[bot]") {
		base := strings.TrimSuffix(trimmed, "[bot]")
		return ValidOwner(base)
	}
	return ValidOwner(trimmed)
}

// ParseRepoLocal splits a "<owner>--<repo>" container local identifier.
func ParseRepoLocal(local string) (owner, repo string, ok bool) {
	owner, repo, found := strings.Cut(local, "--")
	if !found || !ValidOwner(owner) || !ValidRepo(repo) {
		return "", "", false
	}
	return owner, repo, true
}

// ParseContainerID validates and parses a "github:<owner>--<repo>" container ID.
func ParseContainerID(cid string) (owner, repo string, ok bool) {
	platform, local, valid := contracts.ParseContainerID(cid)
	if !valid || platform != Platform {
		return "", "", false
	}
	return ParseRepoLocal(local)
}

// FormatContainerID builds the canonical lowercase "github:<owner>--<repo>" container ID.
func FormatContainerID(owner, repo string) string {
	return string(Platform) + ":" + strings.ToLower(owner) + "--" + strings.ToLower(repo)
}

type GHConfig struct {
	BinPath    string `json:"bin_path,omitempty"`
	TimeoutSec int    `json:"timeout_sec,omitempty"`
}

type TargetConfig struct {
	ContainerID         string `json:"container_id"`
	Label               string `json:"label,omitempty"`
	Owner               string `json:"owner,omitempty"`
	Repo                string `json:"repo,omitempty"`
	URL                 string `json:"url,omitempty"`
	Enabled             bool   `json:"enabled"`
	PollLimit           int    `json:"poll_limit,omitempty"`
	IncludePullRequests bool   `json:"include_pull_requests,omitempty"`
}

type Config struct {
	ListenAddr       string                         `json:"listen_addr"`
	RelayURL         string                         `json:"relay_url"`
	StateDir         string                         `json:"state_dir"`
	AccountID        string                         `json:"account_id,omitempty"`
	SelfLogins       []string                       `json:"self_logins,omitempty"`
	DryRun           *bool                          `json:"dry_run,omitempty"`
	AutoMention      *bool                          `json:"auto_mention,omitempty"`
	PollIntervalSec  int                            `json:"poll_interval_sec,omitempty"`
	MaxInitialAgeSec int                            `json:"max_initial_age_sec,omitempty"`
	GH               GHConfig                       `json:"gh"`
	Targets          []TargetConfig                 `json:"targets"`
	Registry         connector.RegistryClientConfig `json:"registry,omitempty"`
}

func (c Config) IsDryRun() bool {
	if c.DryRun == nil {
		return true
	}
	return *c.DryRun
}

func (c Config) IsAutoMention() bool {
	if c.AutoMention == nil {
		return false
	}
	return *c.AutoMention
}

func DecodeConfig(data []byte) (Config, error) {
	var cfg Config
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode github connector config: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return Config{}, fmt.Errorf("decode github connector config: trailing content")
	}
	if err := cfg.NormalizeAndValidate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	return DecodeConfig(data)
}

func (c *Config) NormalizeAndValidate() error {
	if err := connector.ValidateLoopbackAddr(c.ListenAddr); err != nil {
		return err
	}
	if err := connector.ValidateLoopbackURL(c.RelayURL); err != nil {
		return err
	}
	if strings.TrimSpace(c.StateDir) == "" {
		return fmt.Errorf("state_dir is required")
	}
	if c.DryRun == nil {
		c.DryRun = connector.BoolPtr(true)
	}
	if c.AutoMention == nil {
		c.AutoMention = connector.BoolPtr(false)
	}
	if c.AccountID == "" {
		c.AccountID = "github-gh"
	}
	if !contracts.ValidID(c.AccountID) {
		return fmt.Errorf("invalid account_id %q", c.AccountID)
	}
	if c.PollIntervalSec == 0 {
		c.PollIntervalSec = 60
	}
	if c.PollIntervalSec < 10 || c.PollIntervalSec > 3600 {
		return fmt.Errorf("poll_interval_sec must be 10..3600")
	}
	if c.MaxInitialAgeSec == 0 {
		c.MaxInitialAgeSec = 300
	}
	if c.MaxInitialAgeSec < 1 || c.MaxInitialAgeSec > 86400 {
		return fmt.Errorf("max_initial_age_sec must be 1..86400")
	}
	c.GH.BinPath = strings.TrimSpace(c.GH.BinPath)
	if c.GH.TimeoutSec == 0 {
		c.GH.TimeoutSec = 30
	}
	if c.GH.TimeoutSec < 5 || c.GH.TimeoutSec > 120 {
		return fmt.Errorf("gh.timeout_sec must be 5..120")
	}
	for i, login := range c.SelfLogins {
		trimmed := strings.TrimSpace(login)
		if !ValidGitHubLogin(trimmed) {
			return fmt.Errorf("invalid self_logins[%d]", i)
		}
		c.SelfLogins[i] = trimmed
	}

	seenTargets := make(map[string]bool)
	for i, target := range c.Targets {
		cidOwner, cidRepo, ok := ParseContainerID(target.ContainerID)
		if !ok || !contracts.ValidID(target.ContainerID) {
			return fmt.Errorf("targets[%d]: invalid github container_id %q", i, target.ContainerID)
		}
		dedupKey := strings.ToLower(target.ContainerID)
		if seenTargets[dedupKey] {
			return fmt.Errorf("duplicate target container_id %q", target.ContainerID)
		}
		seenTargets[dedupKey] = true

		target.Owner = strings.TrimSpace(target.Owner)
		target.Repo = strings.TrimSpace(target.Repo)
		if target.Owner == "" {
			target.Owner = cidOwner
		}
		if target.Repo == "" {
			target.Repo = cidRepo
		}
		if !ValidOwner(target.Owner) {
			return fmt.Errorf("targets[%d]: invalid owner %q", i, target.Owner)
		}
		if !ValidRepo(target.Repo) {
			return fmt.Errorf("targets[%d]: invalid repo %q", i, target.Repo)
		}
		if !strings.EqualFold(target.Owner, cidOwner) || !strings.EqualFold(target.Repo, cidRepo) {
			return fmt.Errorf("targets[%d]: container_id %q disagrees with %s/%s", i, target.ContainerID, target.Owner, target.Repo)
		}

		if target.PollLimit == 0 {
			target.PollLimit = 30
		}
		if target.PollLimit < 1 || target.PollLimit > 100 {
			return fmt.Errorf("targets[%d]: poll_limit must be 1..100", i)
		}

		target.URL = strings.TrimSpace(target.URL)
		if target.URL == "" {
			target.URL = "https://github.com/" + target.Owner + "/" + target.Repo
		}
		u, err := url.Parse(target.URL)
		if err != nil || u.Scheme != "https" || u.User != nil ||
			(strings.ToLower(u.Hostname()) != "github.com" && strings.ToLower(u.Hostname()) != "www.github.com") ||
			u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("targets[%d]: url must point to https://github.com/%s/%s", i, target.Owner, target.Repo)
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) != 2 || !strings.EqualFold(parts[0], target.Owner) || !strings.EqualFold(parts[1], target.Repo) {
			return fmt.Errorf("targets[%d]: url must point to https://github.com/%s/%s", i, target.Owner, target.Repo)
		}
		target.URL = "https://github.com/" + target.Owner + "/" + target.Repo
		c.Targets[i] = target
	}

	if err := connector.NormalizeRegistryClientConfig(&c.Registry); err != nil {
		return err
	}
	return nil
}
