package backup

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/config"
	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/immich"
	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/sysgate"
)

func TestEngineScanDedupAndIncrementalRescan(t *testing.T) {
	var uploads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/server/version":
			_ = json.NewEncoder(w).Encode(immich.ServerVersion{Major: 3, Minor: 0, Patch: 1})
		case "/api/server/media-types":
			_ = json.NewEncoder(w).Encode(immich.MediaTypes{Image: []string{".jpg"}, Video: []string{".mp4"}})
		case "/api/assets/bulk-upload-check":
			var req struct {
				Assets []immich.BulkCheckItem `json:"assets"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			out := make([]immich.BulkCheckResult, len(req.Assets))
			for i, a := range req.Assets {
				out[i] = immich.BulkCheckResult{ID: a.ID, Action: "accept"}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": out})
		case "/api/assets":
			_, _ = io.Copy(io.Discard, r.Body)
			uploads.Add(1)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(immich.UploadResult{ID: "asset-1", Status: "created"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	photos := filepath.Join(dir, "Camera")
	if err := os.MkdirAll(photos, 0755); err != nil {
		t.Fatal(err)
	}
	photoPath := filepath.Join(photos, "IMG_0001.jpg")
	if err := os.WriteFile(photoPath, []byte("jpeg-bytes"), 0644); err != nil {
		t.Fatal(err)
	}
	// Backdate mtime past 5s stabilization window.
	old := time.Now().Add(-30 * time.Second)
	_ = os.Chtimes(photoPath, old, old)
	// Ignored temp file should not be uploaded.
	_ = os.WriteFile(filepath.Join(photos, ".hidden.jpg"), []byte("nope"), 0644)

	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.Config{
		ServerURL:           srv.URL,
		APIKey:              "secret-key",
		Directories:         []string{photos},
		WiFiOnly:            true,
		MinBattery:          20,
		ScanIntervalMinutes: 30,
	}
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	eng, err := NewEngine(cfgPath, filepath.Join(dir, "state"), filepath.Join(dir, "d.sock"))
	if err != nil {
		t.Fatal(err)
	}
	eng.gateFn = func() sysgate.Status {
		return sysgate.Status{WiFiConnected: true, Charging: false, BatteryLevel: 80, Known: true}
	}

	eng.RunOnce(context.Background(), false)
	st := eng.Snapshot()
	if st.State != "idle" || st.BackedUp != 1 || st.Failed != 0 || uploads.Load() != 1 {
		t.Fatalf("first sync unexpected: %+v uploads=%d", st, uploads.Load())
	}

	// Second run should skip unchanged file (0 new uploads).
	eng.RunOnce(context.Background(), false)
	if uploads.Load() != 1 {
		t.Fatalf("expected 0 new uploads on rescan, got total=%d", uploads.Load())
	}

	// Verify Wi-Fi gating pauses when Wi-Fi is off.
	eng.gateFn = func() sysgate.Status {
		return sysgate.Status{WiFiConnected: false, Charging: false, BatteryLevel: 80, Known: true}
	}
	eng.RunOnce(context.Background(), false)
	if st := eng.Snapshot(); st.State != "paused" {
		t.Fatalf("expected paused without Wi-Fi, got %+v", st)
	}
}
