package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConfigConcurrentSaveAndNormalize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	var wg sync.WaitGroup
	errCh := make(chan error, 50)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			cfg := Config{
				ServerURL:           fmt.Sprintf("  https://immich-%d.example.com/// ", n),
				APIKey:              "  key-123  ",
				Directories:         []string{"~", "~/Pictures", "~/Pictures/", ""},
				MinBattery:          200,
				ScanIntervalMinutes: 1,
			}
			if err := Save(path, cfg); err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent config.Save failed: %v", err)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load after concurrent Save failed: %v", err)
	}
	if loaded.MinBattery != 95 {
		t.Fatalf("expected MinBattery clamped to 95, got %d", loaded.MinBattery)
	}
	if loaded.ScanIntervalMinutes != 5 {
		t.Fatalf("expected ScanIntervalMinutes clamped to 5, got %d", loaded.ScanIntervalMinutes)
	}
	if loaded.APIKey != "key-123" {
		t.Fatalf("expected trimmed APIKey, got %q", loaded.APIKey)
	}
	home, _ := os.UserHomeDir()
	if home != "" {
		if len(loaded.Directories) != 2 || loaded.Directories[0] != home || loaded.Directories[1] != filepath.Join(home, "Pictures") {
			t.Fatalf("unexpected normalized directories: %+v", loaded.Directories)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".tmp") {
			t.Fatalf("stale temp file left behind: %s", ent.Name())
		}
	}
}
