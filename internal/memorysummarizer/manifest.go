package memorysummarizer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	DayStatusSummarized = "summarized"
	DayStatusQuiet      = "no_high_value_items"
	DayStatusFailed     = "failed"
)

// DayManifest tracks idempotency hash, status, and retry state for one container-day.
type DayManifest struct {
	Date          string `json:"date"`
	Hash          string `json:"hash"`
	Status        string `json:"status"` // summarized | no_high_value_items | failed
	MsgCount      int    `json:"msg_count"`
	LastMsgID     string `json:"last_msg_id"`
	ItemCount     int    `json:"item_count,omitempty"`
	Attempts      int    `json:"attempts"`
	LastAttemptAt string `json:"last_attempt_at"`
	LastError     string `json:"last_error,omitempty"`
}

// Manifest is stored at <memory_dir>/<sanitized>/manifest.json (0600, atomic write).
type Manifest struct {
	SchemaVersion        int                    `json:"schema_version"`
	ContainerID          string                 `json:"container_id"`
	SanitizedID          string                 `json:"sanitized_id"`
	UpdatedAt            string                 `json:"updated_at"`
	LastLayer1At         string                 `json:"last_layer1_at,omitempty"`
	Layer1HumanMsgsSince int                    `json:"layer1_human_msgs_since,omitempty"`
	Layer1Attempts       int                    `json:"layer1_attempts,omitempty"`
	Layer1LastError      string                 `json:"layer1_last_error,omitempty"`
	Days                 map[string]DayManifest `json:"days"`
}

// ComputeDayHash returns sha256(container_id|date|last_msg_id|msg_count|schema_ver) as lowercase hex.
func ComputeDayHash(containerID, date, lastMsgID string, msgCount, schemaVer int) string {
	raw := fmt.Sprintf("%s|%s|%s|%d|%d", containerID, date, lastMsgID, msgCount, schemaVer)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// LoadManifest reads <containerDir>/manifest.json, returning a freshly initialized Manifest if absent.
func LoadManifest(containerDir, containerID, sanitizedID string) (*Manifest, error) {
	path := filepath.Join(containerDir, "manifest.json")
	data, err := ReadRegularFile(path, 4<<20)
	if err != nil {
		if os.IsNotExist(err) {
			return &Manifest{
				SchemaVersion: SchemaVersion,
				ContainerID:   containerID,
				SanitizedID:   sanitizedID,
				Days:          map[string]DayManifest{},
			}, nil
		}
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse manifest %s: %w", path, err)
	}
	if m.Days == nil {
		m.Days = map[string]DayManifest{}
	}
	if m.ContainerID == "" {
		m.ContainerID = containerID
	}
	if m.SanitizedID == "" {
		m.SanitizedID = sanitizedID
	}
	if m.SchemaVersion == 0 {
		m.SchemaVersion = SchemaVersion
	}
	return &m, nil
}

// SaveManifest atomically persists manifest.json with 0600 permissions.
func SaveManifest(containerDir string, m *Manifest, now time.Time) error {
	m.SchemaVersion = SchemaVersion
	m.UpdatedAt = now.UTC().Format(time.RFC3339)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return WriteFileAtomic(filepath.Join(containerDir, "manifest.json"), data)
}

// LastLayer1Time parses m.LastLayer1At if set.
func (m *Manifest) LastLayer1Time() (time.Time, bool) {
	if m == nil || m.LastLayer1At == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, m.LastLayer1At)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
