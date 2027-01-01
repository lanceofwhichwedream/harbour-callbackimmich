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

func newTestImmichServer(t *testing.T, onBulk func([]immich.BulkCheckItem) []immich.BulkCheckResult, onUpload func(http.ResponseWriter, *http.Request)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/server/version":
			_ = json.NewEncoder(w).Encode(immich.ServerVersion{Major: 3, Minor: 0, Patch: 1})
		case "/api/server/media-types":
			_ = json.NewEncoder(w).Encode(immich.MediaTypes{Image: []string{".jpg"}})
		case "/api/assets/bulk-upload-check":
			var req struct {
				Assets []immich.BulkCheckItem `json:"assets"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			var out []immich.BulkCheckResult
			if onBulk != nil {
				out = onBulk(req.Assets)
			} else {
				for _, a := range req.Assets {
					out = append(out, immich.BulkCheckResult{ID: a.ID, Action: "accept"})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": out})
		case "/api/assets":
			if onUpload != nil {
				onUpload(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(immich.UploadResult{ID: "asset-ok", Status: "created"})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestEngineOverlappingDirectoriesUploadedOnce(t *testing.T) {
	var uploads atomic.Int32
	srv := newTestImmichServer(t, nil, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		uploads.Add(1)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(immich.UploadResult{ID: "asset-1", Status: "created"})
	})
	defer srv.Close()

	dir := t.TempDir()
	pictures := filepath.Join(dir, "Pictures")
	camera := filepath.Join(pictures, "Camera")
	if err := os.MkdirAll(camera, 0755); err != nil {
		t.Fatal(err)
	}
	photo := filepath.Join(camera, "IMG_1.jpg")
	if err := os.WriteFile(photo, []byte("photo-data"), 0644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * time.Second)
	_ = os.Chtimes(photo, old, old)

	cfgPath := filepath.Join(dir, "config.json")
	if err := config.Save(cfgPath, config.Config{
		ServerURL:           srv.URL,
		APIKey:              "key",
		Directories:         []string{camera, pictures},
		ScanIntervalMinutes: 30,
	}); err != nil {
		t.Fatal(err)
	}

	eng, err := NewEngine(cfgPath, filepath.Join(dir, "state"), filepath.Join(dir, "d.sock"))
	if err != nil {
		t.Fatal(err)
	}
	eng.gateFn = func() sysgate.Status { return sysgate.Status{WiFiConnected: true, BatteryLevel: 90, Known: true} }

	eng.RunOnce(context.Background(), false)
	if uploads.Load() != 1 {
		t.Fatalf("expected overlapping dirs to upload file once, got %d", uploads.Load())
	}
}

func TestEngineFutureMtimeUploadedAndRecentDeferred(t *testing.T) {
	var uploads atomic.Int32
	srv := newTestImmichServer(t, nil, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		uploads.Add(1)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(immich.UploadResult{ID: "asset-future", Status: "created"})
	})
	defer srv.Close()

	dir := t.TempDir()
	photos := filepath.Join(dir, "Photos")
	if err := os.MkdirAll(photos, 0755); err != nil {
		t.Fatal(err)
	}
	futureFile := filepath.Join(photos, "future.jpg")
	if err := os.WriteFile(futureFile, []byte("future-data"), 0644); err != nil {
		t.Fatal(err)
	}
	futureTime := time.Now().Add(2 * time.Hour)
	_ = os.Chtimes(futureFile, futureTime, futureTime)

	recentFile := filepath.Join(photos, "recent.jpg")
	if err := os.WriteFile(recentFile, []byte("recent-data"), 0644); err != nil {
		t.Fatal(err)
	}
	// Simulate a file written slightly after scan start (small negative age).
	inProgressFile := filepath.Join(photos, "inprogress.jpg")
	if err := os.WriteFile(inProgressFile, []byte("partial-data"), 0644); err != nil {
		t.Fatal(err)
	}
	justAhead := time.Now().Add(1 * time.Second)
	_ = os.Chtimes(inProgressFile, justAhead, justAhead)

	cfgPath := filepath.Join(dir, "config.json")
	if err := config.Save(cfgPath, config.Config{
		ServerURL:           srv.URL,
		APIKey:              "key",
		Directories:         []string{photos},
		ScanIntervalMinutes: 30,
	}); err != nil {
		t.Fatal(err)
	}

	eng, err := NewEngine(cfgPath, filepath.Join(dir, "state"), filepath.Join(dir, "d.sock"))
	if err != nil {
		t.Fatal(err)
	}
	eng.gateFn = func() sysgate.Status { return sysgate.Status{WiFiConnected: true, BatteryLevel: 90, Known: true} }

	hasRecent := eng.runOnce(context.Background(), false)
	if !hasRecent {
		t.Fatal("expected hasRecent=true for newly created file")
	}
	if uploads.Load() != 1 {
		t.Fatalf("expected future-mtime file to upload and recent file to defer, got uploads=%d", uploads.Load())
	}
}

func TestEngineCancelMidUploadNotMarkedFailed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var attempts atomic.Int32
	srv := newTestImmichServer(t, nil, func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			cancel()
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case <-r.Context().Done():
			case <-time.After(500 * time.Millisecond):
			}
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(immich.UploadResult{ID: "asset-retry", Status: "created"})
	})
	defer srv.Close()

	dir := t.TempDir()
	photos := filepath.Join(dir, "Photos")
	if err := os.MkdirAll(photos, 0755); err != nil {
		t.Fatal(err)
	}
	photo := filepath.Join(photos, "IMG_1.jpg")
	if err := os.WriteFile(photo, []byte("photo-bytes"), 0644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * time.Second)
	_ = os.Chtimes(photo, old, old)

	cfgPath := filepath.Join(dir, "config.json")
	if err := config.Save(cfgPath, config.Config{
		ServerURL:           srv.URL,
		APIKey:              "key",
		Directories:         []string{photos},
		ScanIntervalMinutes: 30,
	}); err != nil {
		t.Fatal(err)
	}

	eng, err := NewEngine(cfgPath, filepath.Join(dir, "state"), filepath.Join(dir, "d.sock"))
	if err != nil {
		t.Fatal(err)
	}
	eng.gateFn = func() sysgate.Status { return sysgate.Status{WiFiConnected: true, BatteryLevel: 90, Known: true} }

	eng.RunOnce(ctx, false)
	st := eng.Snapshot()
	if st.Failed != 0 {
		t.Fatalf("canceled upload must not be marked failed, got %+v", st)
	}

	// Subsequent normal (non-forced) sync should pick up and upload the file.
	eng.RunOnce(context.Background(), false)
	st = eng.Snapshot()
	if st.BackedUp != 1 || st.Failed != 0 {
		t.Fatalf("expected file to upload on next normal sync, got %+v", st)
	}
}

func TestEngineBulkCheckRejectionRecordedAsFailed(t *testing.T) {
	var bulkCalls atomic.Int32
	srv := newTestImmichServer(t, func(items []immich.BulkCheckItem) []immich.BulkCheckResult {
		bulkCalls.Add(1)
		out := make([]immich.BulkCheckResult, len(items))
		for i, it := range items {
			out[i] = immich.BulkCheckResult{ID: it.ID, Action: "reject", Reason: "unsupported-format"}
		}
		return out
	}, nil)
	defer srv.Close()

	dir := t.TempDir()
	photos := filepath.Join(dir, "Photos")
	if err := os.MkdirAll(photos, 0755); err != nil {
		t.Fatal(err)
	}
	photo := filepath.Join(photos, "bad.jpg")
	if err := os.WriteFile(photo, []byte("not-a-jpg"), 0644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * time.Second)
	_ = os.Chtimes(photo, old, old)

	cfgPath := filepath.Join(dir, "config.json")
	if err := config.Save(cfgPath, config.Config{
		ServerURL:           srv.URL,
		APIKey:              "key",
		Directories:         []string{photos},
		ScanIntervalMinutes: 30,
	}); err != nil {
		t.Fatal(err)
	}

	eng, err := NewEngine(cfgPath, filepath.Join(dir, "state"), filepath.Join(dir, "d.sock"))
	if err != nil {
		t.Fatal(err)
	}
	eng.gateFn = func() sysgate.Status { return sysgate.Status{WiFiConnected: true, BatteryLevel: 90, Known: true} }

	eng.RunOnce(context.Background(), false)
	if st := eng.Snapshot(); st.Failed != 1 {
		t.Fatalf("expected rejected file recorded as failed, got %+v", st)
	}
	// Second non-forced sync must NOT re-hash and re-query bulk-upload-check.
	eng.RunOnce(context.Background(), false)
	if bulkCalls.Load() != 1 {
		t.Fatalf("expected rejected file not to re-query bulk-upload-check, got %d calls", bulkCalls.Load())
	}
}

func TestEngineTriggerSyncCoalescesForce(t *testing.T) {
	dir := t.TempDir()
	eng, err := NewEngine(filepath.Join(dir, "config.json"), filepath.Join(dir, "state"), filepath.Join(dir, "d.sock"))
	if err != nil {
		t.Fatal(err)
	}
	eng.TriggerSync(false)
	eng.TriggerSync(false)
	eng.TriggerSync(true)
	eng.TriggerSync(false)

	select {
	case <-eng.syncCh:
	default:
		t.Fatal("expected signal on syncCh")
	}
	if !eng.takeSyncForce() {
		t.Fatal("expected force=true to be preserved across coalesced TriggerSync calls")
	}
	if eng.takeSyncForce() {
		t.Fatal("expected force flag to be cleared after takeSyncForce")
	}
}
