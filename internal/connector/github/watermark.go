package github

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"jinx/internal/connector"
)

const watermarkSchemaVersion = 1

type containerWatermark struct {
	LastUpdatedAt string `json:"last_updated_at"`
}

type watermarkFile struct {
	Version    int                            `json:"version"`
	Containers map[string]*containerWatermark `json:"containers"`
}

// WatermarkStore persists per-container last_updated_at RFC3339 watermarks
// atomically to watermarks.json (0600).
type WatermarkStore struct {
	mu         sync.Mutex
	path       string
	containers map[string]*containerWatermark
}

func OpenWatermarkStore(path string) (*WatermarkStore, error) {
	s := &WatermarkStore{
		path:       path,
		containers: make(map[string]*containerWatermark),
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	var file watermarkFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("decode watermark store: %w", err)
	}
	if file.Version != watermarkSchemaVersion {
		return nil, fmt.Errorf("unsupported watermark store version %d", file.Version)
	}
	if file.Containers != nil {
		s.containers = file.Containers
	}
	return s, nil
}

func (s *WatermarkStore) Get(containerID string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.containers[containerID]
	if w == nil || w.LastUpdatedAt == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, w.LastUpdatedAt)
	if err != nil {
		t, err = time.Parse(time.RFC3339Nano, w.LastUpdatedAt)
		if err != nil {
			return time.Time{}, false
		}
	}
	return t.UTC(), true
}

// SinceWithOverlap returns the saved watermark minus overlap (or nil if no
// watermark has been persisted for containerID).
func (s *WatermarkStore) SinceWithOverlap(containerID string, overlap time.Duration) *time.Time {
	t, ok := s.Get(containerID)
	if !ok {
		return nil
	}
	since := t.Add(-overlap).UTC()
	return &since
}

// Advance monotonically advances containerID's last_updated_at watermark and
// persists atomically with 0600 permissions.
func (s *WatermarkStore) Advance(containerID string, ts time.Time) error {
	if containerID == "" || ts.IsZero() {
		return nil
	}
	utc := ts.UTC().Truncate(time.Second)
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur := s.containers[containerID]; cur != nil && cur.LastUpdatedAt != "" {
		if existing, err := time.Parse(time.RFC3339, cur.LastUpdatedAt); err == nil {
			if !utc.After(existing.UTC()) {
				return nil
			}
		}
	}
	s.containers[containerID] = &containerWatermark{
		LastUpdatedAt: utc.Format(time.RFC3339),
	}
	return s.saveLocked()
}

func (s *WatermarkStore) saveLocked() error {
	payload := watermarkFile{
		Version:    watermarkSchemaVersion,
		Containers: s.containers,
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return connector.AtomicWriteFile(s.path, data, 0600)
}
