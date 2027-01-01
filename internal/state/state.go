package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	StatusUploaded  = "uploaded"
	StatusDuplicate = "duplicate"
	StatusFailed    = "failed"
)

type Entry struct {
	Path          string    `json:"path"`
	Size          int64     `json:"size"`
	ModTimeUnixNs int64     `json:"mtime_ns"`
	SHA1Hex       string    `json:"sha1"`
	AssetID       string    `json:"asset_id,omitempty"`
	Status        string    `json:"status"`
	UploadedAt    time.Time `json:"uploaded_at,omitempty"`
	LastError     string    `json:"last_error,omitempty"`
}

type Store struct {
	mu      sync.RWMutex
	saveMu  sync.Mutex
	path    string
	entries map[string]Entry
}

func Open(path string) (*Store, error) {
	s := &Store{
		path:    path,
		entries: make(map[string]Entry),
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, err
	}
	var list []Entry
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	for _, e := range list {
		if e.Path != "" {
			s.entries[e.Path] = e
		}
	}
	return s, nil
}

func (s *Store) Get(path string) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[path]
	return e, ok
}

func (s *Store) Put(e Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[e.Path] = e
}

func (s *Store) ClearFailed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for k, e := range s.entries {
		if e.Status == StatusFailed {
			delete(s.entries, k)
			n++
		}
	}
	return n
}

func (s *Store) Counts() (backedUp, failed int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, e := range s.entries {
		switch e.Status {
		case StatusUploaded, StatusDuplicate:
			backedUp++
		case StatusFailed:
			failed++
		}
	}
	return backedUp, failed
}

func (s *Store) Save() error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.RLock()
	list := make([]Entry, 0, len(s.entries))
	for _, e := range s.entries {
		list = append(list, e)
	}
	s.mu.RUnlock()

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
