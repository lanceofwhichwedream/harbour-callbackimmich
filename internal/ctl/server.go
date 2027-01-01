package ctl

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/backup"
	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/config"
	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/immich"
	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/state"
	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/sysgate"
)

const ServiceUnit = "harbour-callbackimmich.service"

type Server struct {
	cfgPath   string
	stateDir  string
	sockPath  string
	idleAfter time.Duration

	mu             sync.Mutex
	cfgMu          sync.Mutex
	lastHit        time.Time
	httpUnix       *http.Client
	serviceCheckFn func(subcmd, unit string) bool
}

func NewServer(cfgPath, stateDir, sockPath string, idleAfter time.Duration) *Server {
	return &Server{
		cfgPath:   cfgPath,
		stateDir:  stateDir,
		sockPath:  sockPath,
		idleAfter: idleAfter,
		lastHit:   time.Now(),
		httpUnix: &http.Client{
			Timeout: 3 * time.Second,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", sockPath)
				},
			},
		},
		serviceCheckFn: systemctlCheck,
	}
}

func (s *Server) touch() {
	s.mu.Lock()
	s.lastHit = time.Now()
	s.mu.Unlock()
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/status", s.handleStatus)
	mux.HandleFunc("/config", s.handleConfig)
	mux.HandleFunc("/test-connection", s.handleTestConnection)
	mux.HandleFunc("/directories", s.handleDirectories)
	mux.HandleFunc("/service/start", s.handleServiceAction("start"))
	mux.HandleFunc("/service/stop", s.handleServiceAction("stop"))
	mux.HandleFunc("/service/enable", s.handleServiceAction("enable"))
	mux.HandleFunc("/service/disable", s.handleServiceAction("disable"))
	mux.HandleFunc("/sync", s.handleSync)
	mux.HandleFunc("/retry-failed", s.handleRetryFailed)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.touch()
		defer s.touch()
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) Serve(ctx context.Context, addr string) error {
	ln, err := listenOrActivated(addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	var idleTicker *time.Ticker
	var idleC <-chan time.Time
	if s.idleAfter > 0 {
		idleTicker = time.NewTicker(10 * time.Second)
		defer idleTicker.Stop()
		idleC = idleTicker.C
	}

	for {
		select {
		case <-ctx.Done():
			shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = srv.Shutdown(shutCtx)
			return nil
		case err := <-errCh:
			return err
		case <-idleC:
			s.mu.Lock()
			idle := time.Since(s.lastHit)
			s.mu.Unlock()
			if idle >= s.idleAfter {
				shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = srv.Shutdown(shutCtx)
				return nil
			}
		}
	}
}

func listenOrActivated(addr string) (net.Listener, error) {
	if fdsStr := os.Getenv("LISTEN_FDS"); fdsStr != "" {
		pidStr := os.Getenv("LISTEN_PID")
		pidOK := pidStr == ""
		if pidStr != "" {
			if pid, err := strconv.Atoi(pidStr); err == nil && pid == os.Getpid() {
				pidOK = true
			}
		}
		fds, err := strconv.Atoi(fdsStr)
		_ = os.Unsetenv("LISTEN_FDS")
		_ = os.Unsetenv("LISTEN_PID")
		if pidOK && err == nil && fds >= 1 {
			f := os.NewFile(3, "systemd-socket")
			if f != nil {
				ln, err := net.FileListener(f)
				_ = f.Close()
				if err == nil {
					return ln, nil
				}
			}
		}
	}
	return net.Listen("tcp", addr)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type StatusResponse struct {
	ServiceActive  bool          `json:"service_active"`
	ServiceEnabled bool          `json:"service_enabled"`
	DaemonRSSKB    int64         `json:"daemon_rss_kb"`
	Configured     bool          `json:"configured"`
	ServerURL      string        `json:"server_url"`
	DirectoryCount int           `json:"directory_count"`
	Backup         backup.Status `json:"backup"`
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	cfg, _ := config.Load(s.cfgPath)
	active := s.serviceCheckFn("is-active", ServiceUnit)
	enabled := s.serviceCheckFn("is-enabled", ServiceUnit)

	resp := StatusResponse{
		ServiceActive:  active,
		ServiceEnabled: enabled,
		Configured:     cfg.ServerURL != "" && cfg.APIKey != "",
		ServerURL:      cfg.ServerURL,
		DirectoryCount: len(cfg.Directories),
	}

	if active {
		if st, err := s.queryDaemonStatus(); err == nil {
			resp.Backup = st
			if st.PID > 0 {
				resp.DaemonRSSKB = readProcRSSKB(st.PID)
			}
			writeJSON(w, http.StatusOK, resp)
			return
		}
	}

	// Daemon is stopped — still report local backed-up / failed counts and Wi-Fi/battery state.
	stStore, _ := state.Open(filepath.Join(s.stateDir, "state.json"))
	var backed, failed int
	if stStore != nil {
		backed, failed = stStore.Counts()
	}
	g := sysgate.Query()
	resp.Backup = backup.Status{
		State:         "stopped",
		BackedUp:      backed,
		Failed:        failed,
		WiFiConnected: g.WiFiConnected,
		Charging:      g.Charging,
		BatteryLevel:  g.BatteryLevel,
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := config.Load(s.cfgPath)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                    true,
			"server_url":            cfg.ServerURL,
			"api_key_set":           cfg.APIKey != "",
			"api_key_masked":        maskKey(cfg.APIKey),
			"directories":           cfg.Directories,
			"wifi_only":             cfg.WiFiOnly,
			"charging_only":         cfg.ChargingOnly,
			"min_battery":           cfg.MinBattery,
			"scan_interval_minutes": cfg.ScanIntervalMinutes,
			"insecure_skip_verify":  cfg.InsecureSkipVerify,
		})

	case http.MethodPost:
		var req struct {
			ServerURL           *string   `json:"server_url"`
			APIKey              *string   `json:"api_key"`
			Directories         *[]string `json:"directories"`
			WiFiOnly            *bool     `json:"wifi_only"`
			ChargingOnly        *bool     `json:"charging_only"`
			MinBattery          *int      `json:"min_battery"`
			ScanIntervalMinutes *int      `json:"scan_interval_minutes"`
			InsecureSkipVerify  *bool     `json:"insecure_skip_verify"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		s.cfgMu.Lock()
		cur, err := config.Load(s.cfgPath)
		if err != nil {
			s.cfgMu.Unlock()
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if req.ServerURL != nil {
			cur.ServerURL = *req.ServerURL
		}
		if req.APIKey != nil && strings.TrimSpace(*req.APIKey) != "" {
			cur.APIKey = *req.APIKey
		}
		if req.Directories != nil {
			cur.Directories = *req.Directories
		}
		if req.WiFiOnly != nil {
			cur.WiFiOnly = *req.WiFiOnly
		}
		if req.ChargingOnly != nil {
			cur.ChargingOnly = *req.ChargingOnly
		}
		if req.MinBattery != nil {
			cur.MinBattery = *req.MinBattery
		}
		if req.ScanIntervalMinutes != nil {
			cur.ScanIntervalMinutes = *req.ScanIntervalMinutes
		}
		if req.InsecureSkipVerify != nil {
			cur.InsecureSkipVerify = *req.InsecureSkipVerify
		}
		if err := config.Save(s.cfgPath, cur); err != nil {
			s.cfgMu.Unlock()
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		s.cfgMu.Unlock()
		// Notify running daemon if active.
		if resp, err := s.httpUnix.Post("http://unix/reload", "application/json", nil); err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
	}
}

func (s *Server) handleTestConnection(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	cur, _ := config.Load(s.cfgPath)
	var req struct {
		ServerURL          string `json:"server_url"`
		APIKey             string `json:"api_key"`
		InsecureSkipVerify *bool  `json:"insecure_skip_verify"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
		return
	}
	url := strings.TrimSpace(req.ServerURL)
	if url == "" {
		url = cur.ServerURL
	}
	key := strings.TrimSpace(req.APIKey)
	if key == "" {
		key = cur.APIKey
	}
	insecure := cur.InsecureSkipVerify
	if req.InsecureSkipVerify != nil {
		insecure = *req.InsecureSkipVerify
	}
	if url == "" || key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Server URL and API key are required"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	client := immich.NewClient(url, key, insecure)
	defer client.Close()
	ver, user, err := client.ValidateAuth(ctx)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"server_version": ver.String(),
		"user_email":     user.Email,
		"user_name":      user.Name,
	})
}

type DirectoryItem struct {
	Label    string `json:"label"`
	Path     string `json:"path"`
	Exists   bool   `json:"exists"`
	Selected bool   `json:"selected"`
}

func (s *Server) handleDirectories(w http.ResponseWriter, r *http.Request) {
	cfg, _ := config.Load(s.cfgPath)
	home, _ := os.UserHomeDir()
	selected := make(map[string]bool, len(cfg.Directories))
	for _, d := range cfg.Directories {
		selected[filepath.Clean(d)] = true
	}

	presets := []struct{ label, path string }{
		{"Sailfish Camera", filepath.Join(home, "Pictures", "Camera")},
		{"Sailfish Screenshots", filepath.Join(home, "Pictures", "Screenshots")},
		{"Sailfish Pictures", filepath.Join(home, "Pictures")},
		{"Sailfish Videos", filepath.Join(home, "Videos")},
		{"Android DCIM", filepath.Join(home, "android_storage", "DCIM")},
		{"Android Pictures", filepath.Join(home, "android_storage", "Pictures")},
		{"Android Movies", filepath.Join(home, "android_storage", "Movies")},
		{"Android Downloads", filepath.Join(home, "android_storage", "Download")},
	}

	// Discover mounted SD card media directories under /run/media/<user>/*.
	mediaUser := filepath.Base(home)
	if mediaUser == "" || mediaUser == "." || mediaUser == "/" {
		mediaUser = "defaultuser"
	}
	sdRoot := filepath.Join("/run/media", mediaUser)
	if entries, err := os.ReadDir(sdRoot); err == nil {
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			sdDCIM := filepath.Join(sdRoot, ent.Name(), "DCIM")
			presets = append(presets, struct{ label, path string }{
				"SD Card (" + ent.Name() + ")/DCIM",
				sdDCIM,
			})
		}
	}

	seen := make(map[string]bool)
	items := make([]DirectoryItem, 0, len(presets)+len(cfg.Directories))
	for _, p := range presets {
		clean := filepath.Clean(p.path)
		seen[clean] = true
		fi, err := os.Stat(clean)
		items = append(items, DirectoryItem{
			Label:    p.label,
			Path:     clean,
			Exists:   err == nil && fi.IsDir(),
			Selected: selected[clean],
		})
	}
	// Include any custom configured directories not in presets.
	for _, d := range cfg.Directories {
		clean := filepath.Clean(d)
		if seen[clean] {
			continue
		}
		fi, err := os.Stat(clean)
		items = append(items, DirectoryItem{
			Label:    filepath.Base(clean),
			Path:     clean,
			Exists:   err == nil && fi.IsDir(),
			Selected: true,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "directories": items})
}

func (s *Server) handleServiceAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
			return
		}
		out, err := exec.Command("systemctl", "--user", action, ServiceUnit).CombinedOutput()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"ok":    false,
				"error": fmt.Sprintf("systemctl --user %s: %v (%s)", action, err, strings.TrimSpace(string(out))),
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"service_active":  systemctlCheck("is-active", ServiceUnit),
			"service_enabled": systemctlCheck("is-enabled", ServiceUnit),
		})
	}
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	if !s.serviceCheckFn("is-active", ServiceUnit) {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "Backup service is stopped — start it first"})
		return
	}
	url := "http://unix/sync"
	if r.URL.Query().Get("force") == "1" {
		url += "?force=1"
	}
	resp, err := s.httpUnix.Post(url, "application/json", nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRetryFailed(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST required"})
		return
	}
	if s.serviceCheckFn("is-active", ServiceUnit) {
		resp, err := s.httpUnix.Post("http://unix/retry-failed", "application/json", nil)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		var out map[string]any
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out)
		_ = resp.Body.Close()
		if out == nil {
			out = map[string]any{"ok": true}
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	st, err := state.Open(filepath.Join(s.stateDir, "state.json"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	n := st.ClearFailed()
	if err := st.Save(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleared": n})
}

func (s *Server) queryDaemonStatus() (backup.Status, error) {
	var st backup.Status
	resp, err := s.httpUnix.Get("http://unix/status")
	if err != nil {
		return st, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return st, err
	}
	return st, nil
}

func systemctlCheck(subcmd, unit string) bool {
	err := exec.Command("systemctl", "--user", "--quiet", subcmd, unit).Run()
	return err == nil
}

func readProcRSSKB(pid int) int64 {
	f, err := os.Open(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				v, _ := strconv.ParseInt(fields[1], 10, 64)
				return v
			}
		}
	}
	return 0
}

func maskKey(k string) string {
	if k == "" {
		return ""
	}
	if len(k) <= 8 {
		return strings.Repeat("*", len(k))
	}
	return k[:4] + "…" + k[len(k)-4:]
}
