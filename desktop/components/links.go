package components

import (
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"unicode"
)

var openURLCommand = func(cleanURL string) error {
	return exec.Command("open", cleanURL).Start()
}

// ValidateExternalURL validates that raw is a clean https:// URL with a
// non-empty host and no whitespace or control characters.
func ValidateExternalURL(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("external URL is empty")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return "", errors.New("external URL must not contain whitespace or control characters")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid external URL: %w", err)
	}
	if u.Scheme != "https" {
		return "", fmt.Errorf("external URL must use https:// scheme (got %q)", u.Scheme)
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return "", errors.New("external URL must include a host")
	}
	if u.User != nil {
		return "", errors.New("external URL must not include userinfo")
	}
	return u.String(), nil
}

// OpenExternalURL validates raw as a safe https:// URL and launches the macOS
// default handler via `open`.
func OpenExternalURL(raw string) error {
	cleanURL, err := ValidateExternalURL(raw)
	if err != nil {
		return err
	}
	return openURLCommand(cleanURL)
}
