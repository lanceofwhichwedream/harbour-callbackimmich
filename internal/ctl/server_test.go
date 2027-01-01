package ctl

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/config"
	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/state"
)

func TestHandleConfigConcurrentPostAndCorruptLoad(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	srv := NewServer(cfgPath, filepath.Join(dir, "state"), filepath.Join(dir, "missing.sock"), 0)
	srv.serviceCheckFn = func(subcmd, unit string) bool { return false }
	h := srv.Handler()

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			body := []byte(`{"server_url":"https://immich.example.com","min_battery":25}`)
			req := httptest.NewRequest(http.MethodPost, "/config", bytes.NewReader(body))
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Code != http.StatusOK {
				t.Errorf("POST /config status=%d body=%s", rr.Code, rr.Body.String())
			}
		}(i)
	}
	wg.Wait()

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load config after concurrent POSTs: %v", err)
	}
	if cfg.ServerURL != "https://immich.example.com" || cfg.MinBattery != 25 {
		t.Fatalf("unexpected saved config: %+v", cfg)
	}

	// Corrupt config.json must return 500 instead of silently overwriting with defaults.
	if err := os.WriteFile(cfgPath, []byte("{corrupt-json"), 0600); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/config", bytes.NewReader([]byte(`{"wifi_only":false}`)))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on corrupt config.json, got %d (%s)", rr.Code, rr.Body.String())
	}
}

func TestHandleRetryFailedActiveDaemonDoesNotTouchStateFile(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	statePath := filepath.Join(stateDir, "state.json")
	st, err := state.Open(statePath)
	if err != nil {
		t.Fatal(err)
	}
	st.Put(state.Entry{Path: "/photos/fail.jpg", Size: 10, Status: state.StatusFailed, LastError: "boom"})
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(filepath.Join(dir, "config.json"), stateDir, filepath.Join(dir, "missing.sock"), 0)
	srv.serviceCheckFn = func(subcmd, unit string) bool { return true }
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodPost, "/retry-failed", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 when daemon is active but unix socket fails, got %d (%s)", rr.Code, rr.Body.String())
	}

	reopened, err := state.Open(statePath)
	if err != nil {
		t.Fatal(err)
	}
	_, failed := reopened.Counts()
	if failed != 1 {
		t.Fatalf("expected state.json untouched when daemon is active, got failed=%d", failed)
	}

	// When daemon is stopped, /retry-failed clears state.json directly.
	srv.serviceCheckFn = func(subcmd, unit string) bool { return false }
	req2 := httptest.NewRequest(http.MethodPost, "/retry-failed", nil)
	rr2 := httptest.NewRecorder()
	h.ServeHTTP(rr2, req2)
	if rr2.Code != http.StatusOK {
		t.Fatalf("expected 200 when daemon is stopped, got %d (%s)", rr2.Code, rr2.Body.String())
	}
	var out struct {
		OK      bool `json:"ok"`
		Cleared int  `json:"cleared"`
	}
	if err := json.Unmarshal(rr2.Body.Bytes(), &out); err != nil || !out.OK || out.Cleared != 1 {
		t.Fatalf("unexpected retry-failed response: %s", rr2.Body.String())
	}
}
