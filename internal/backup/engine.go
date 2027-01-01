package backup

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/config"
	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/immich"
	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/state"
	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/sysgate"
)

type Status struct {
	State         string    `json:"state"` // idle, scanning, uploading, paused, unconfigured, error
	PauseReason   string    `json:"pause_reason,omitempty"`
	ServerVersion string    `json:"server_version,omitempty"`
	BackedUp      int       `json:"backed_up"`
	Pending       int       `json:"pending"`
	Failed        int       `json:"failed"`
	CurrentFile   string    `json:"current_file,omitempty"`
	UploadedThis  int       `json:"uploaded_this_run"`
	LastSyncAt    time.Time `json:"last_sync_at,omitempty"`
	LastError     string    `json:"last_error,omitempty"`
	WiFiConnected bool      `json:"wifi_connected"`
	Charging      bool      `json:"charging"`
	BatteryLevel  int       `json:"battery_level"`
	PID           int       `json:"pid"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type Engine struct {
	cfgPath   string
	statePath string
	sockPath  string

	mu        sync.RWMutex
	cfg       config.Config
	store     *state.Store
	status    Status
	syncForce bool

	syncCh   chan struct{}
	reloadCh chan struct{}
	gateFn   func() sysgate.Status
}

func NewEngine(cfgPath, stateDir, sockPath string) (*Engine, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	stPath := filepath.Join(stateDir, "state.json")
	st, err := state.Open(stPath)
	if err != nil {
		return nil, fmt.Errorf("open state: %w", err)
	}
	backed, failed := st.Counts()
	e := &Engine{
		cfgPath:   cfgPath,
		statePath: stPath,
		sockPath:  sockPath,
		cfg:       cfg,
		store:     st,
		status: Status{
			State:     "idle",
			BackedUp:  backed,
			Failed:    failed,
			PID:       os.Getpid(),
			UpdatedAt: time.Now(),
		},
		syncCh:   make(chan struct{}, 1),
		reloadCh: make(chan struct{}, 1),
		gateFn:   sysgate.Query,
	}
	return e, nil
}

func (e *Engine) Snapshot() Status {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.status
}

func (e *Engine) updateStatus(fn func(*Status)) {
	e.mu.Lock()
	fn(&e.status)
	e.status.PID = os.Getpid()
	e.status.UpdatedAt = time.Now()
	e.mu.Unlock()
}

func (e *Engine) TriggerSync(force bool) {
	if force {
		e.mu.Lock()
		e.syncForce = true
		e.mu.Unlock()
	}
	select {
	case e.syncCh <- struct{}{}:
	default:
	}
}

func (e *Engine) takeSyncForce() bool {
	e.mu.Lock()
	force := e.syncForce
	e.syncForce = false
	e.mu.Unlock()
	return force
}

func (e *Engine) TriggerReload() {
	select {
	case e.reloadCh <- struct{}{}:
	default:
	}
}

func (e *Engine) RetryFailed() int {
	n := e.store.ClearFailed()
	_ = e.store.Save()
	backed, failed := e.store.Counts()
	e.updateStatus(func(s *Status) {
		s.BackedUp = backed
		s.Failed = failed
		s.LastError = ""
	})
	e.TriggerSync(false)
	return n
}

func (e *Engine) Run(ctx context.Context) error {
	srv, err := e.startUnixAPI()
	if err != nil {
		return err
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		_ = os.Remove(e.sockPath)
	}()

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("fsnotify: %w", err)
	}
	defer watcher.Close()

	e.syncWatches(watcher)

	// Trigger an initial scan shortly after start.
	e.TriggerSync(false)

	e.mu.RLock()
	interval := time.Duration(e.cfg.ScanIntervalMinutes) * time.Minute
	e.mu.RUnlock()
	if interval < 5*time.Minute {
		interval = 5 * time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var debounce *time.Timer
	var debounceC <-chan time.Time
	scheduleDebounce := func(d time.Duration) {
		if debounce == nil {
			debounce = time.NewTimer(d)
			debounceC = debounce.C
			return
		}
		if !debounce.Stop() {
			select {
			case <-debounce.C:
			default:
			}
		}
		debounce.Reset(d)
		debounceC = debounce.C
	}

	for {
		select {
		case <-ctx.Done():
			if debounce != nil {
				debounce.Stop()
			}
			_ = e.store.Save()
			return nil

		case ev, ok := <-watcher.Events:
			if !ok {
				continue
			}
			if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Rename) != 0 {
				if isIgnoredPath(ev.Name) {
					continue
				}
				if fi, err := os.Stat(ev.Name); err == nil && fi.IsDir() {
					addWatchTree(watcher, ev.Name)
				}
				scheduleDebounce(6 * time.Second)
			}

		case err, ok := <-watcher.Errors:
			if ok && err != nil {
				log.Printf("fsnotify error: %v", err)
			}

		case <-debounceC:
			debounceC = nil
			debounce = nil
			if e.runOnce(ctx, false) {
				scheduleDebounce(6 * time.Second)
			}

		case <-ticker.C:
			if e.runOnce(ctx, false) {
				scheduleDebounce(6 * time.Second)
			}

		case <-e.syncCh:
			force := e.takeSyncForce()
			if e.runOnce(ctx, force) {
				scheduleDebounce(6 * time.Second)
			}

		case <-e.reloadCh:
			cfg, err := config.Load(e.cfgPath)
			if err != nil {
				log.Printf("reload config error: %v", err)
				continue
			}
			e.mu.Lock()
			e.cfg = cfg
			e.mu.Unlock()
			iv := time.Duration(cfg.ScanIntervalMinutes) * time.Minute
			if iv < 5*time.Minute {
				iv = 5 * time.Minute
			}
			ticker.Reset(iv)
			e.syncWatches(watcher)
			e.TriggerSync(false)
		}
	}
}

func addWatchTree(w *fsnotify.Watcher, root string) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if p != root && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		_ = w.Add(p)
		return nil
	})
}

func (e *Engine) syncWatches(w *fsnotify.Watcher) {
	for _, old := range w.WatchList() {
		_ = w.Remove(old)
	}
	e.mu.RLock()
	dirs := append([]string(nil), e.cfg.Directories...)
	e.mu.RUnlock()

	for _, root := range dirs {
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		addWatchTree(w, root)
	}
}

func (e *Engine) RunOnce(ctx context.Context, force bool) {
	e.runOnce(ctx, force)
}

func (e *Engine) runOnce(ctx context.Context, force bool) (hasRecent bool) {
	e.mu.RLock()
	cfg := e.cfg
	e.mu.RUnlock()

	gate := e.gateFn()
	backed, failed := e.store.Counts()

	if cfg.ServerURL == "" || cfg.APIKey == "" {
		e.updateStatus(func(s *Status) {
			s.State = "unconfigured"
			s.PauseReason = "Set Immich server URL and API key"
			s.BackedUp = backed
			s.Failed = failed
			s.Pending = 0
			s.CurrentFile = ""
			s.WiFiConnected = gate.WiFiConnected
			s.Charging = gate.Charging
			s.BatteryLevel = gate.BatteryLevel
		})
		return
	}

	if !force && gate.Known {
		if cfg.WiFiOnly && !gate.WiFiConnected {
			e.updateStatus(func(s *Status) {
				s.State = "paused"
				s.PauseReason = "Waiting for Wi-Fi"
				s.WiFiConnected = gate.WiFiConnected
				s.Charging = gate.Charging
				s.BatteryLevel = gate.BatteryLevel
				s.BackedUp = backed
				s.Failed = failed
			})
			return
		}
		if cfg.ChargingOnly && !gate.Charging {
			e.updateStatus(func(s *Status) {
				s.State = "paused"
				s.PauseReason = "Waiting for charger"
				s.WiFiConnected = gate.WiFiConnected
				s.Charging = gate.Charging
				s.BatteryLevel = gate.BatteryLevel
				s.BackedUp = backed
				s.Failed = failed
			})
			return
		}
		if !gate.Charging && gate.BatteryLevel < cfg.MinBattery {
			e.updateStatus(func(s *Status) {
				s.State = "paused"
				s.PauseReason = fmt.Sprintf("Battery %d%% below %d%%", gate.BatteryLevel, cfg.MinBattery)
				s.WiFiConnected = gate.WiFiConnected
				s.Charging = gate.Charging
				s.BatteryLevel = gate.BatteryLevel
				s.BackedUp = backed
				s.Failed = failed
			})
			return
		}
	}

	e.updateStatus(func(s *Status) {
		s.State = "scanning"
		s.PauseReason = ""
		s.LastError = ""
		s.UploadedThis = 0
		s.WiFiConnected = gate.WiFiConnected
		s.Charging = gate.Charging
		s.BatteryLevel = gate.BatteryLevel
	})

	client := immich.NewClient(cfg.ServerURL, cfg.APIKey, cfg.InsecureSkipVerify)
	defer client.Close()

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	ver, err := client.ServerVersion(reqCtx)
	cancel()
	if err != nil {
		e.updateStatus(func(s *Status) {
			s.State = "error"
			s.LastError = err.Error()
			s.CurrentFile = ""
		})
		return
	}

	mtCtx, mtCancel := context.WithTimeout(ctx, 15*time.Second)
	exts, err := client.SupportedMediaTypes(mtCtx)
	mtCancel()
	if err != nil || len(exts) == 0 {
		exts = immich.DefaultMediaExtensions()
	}

	e.updateStatus(func(s *Status) {
		s.ServerVersion = ver.String()
	})

	type candidate struct {
		path    string
		size    int64
		mtimeNs int64
		sha1Hex string
	}

	var candidates []candidate
	seenPaths := make(map[string]bool)
	for _, dir := range cfg.Directories {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || ctx.Err() != nil {
				return nil
			}
			if d.IsDir() {
				if p != dir && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if isIgnoredPath(p) {
				return nil
			}
			cleanPath := filepath.Clean(p)
			if seenPaths[cleanPath] {
				return nil
			}
			seenPaths[cleanPath] = true
			ext := strings.ToLower(filepath.Ext(d.Name()))
			if !exts[ext] {
				return nil
			}
			fi, err := d.Info()
			if err != nil || fi.Size() <= 0 {
				return nil
			}
			// Skip files still being written (modified within last 5s, including writes
			// timestamped slightly after scan start) unless forced. Files with mtime far
			// in the future (clock skew) are not permanently skipped.
			age := time.Since(fi.ModTime())
			if !force && age > -5*time.Second && age < 5*time.Second {
				hasRecent = true
				return nil
			}
			mtimeNs := fi.ModTime().UnixNano()
			if prev, ok := e.store.Get(cleanPath); ok {
				if prev.Size == fi.Size() && prev.ModTimeUnixNs == mtimeNs {
					if prev.Status == state.StatusUploaded || prev.Status == state.StatusDuplicate {
						return nil
					}
					if !force && prev.Status == state.StatusFailed {
						return nil
					}
				}
			}
			candidates = append(candidates, candidate{
				path:    cleanPath,
				size:    fi.Size(),
				mtimeNs: mtimeNs,
			})
			return nil
		})
	}

	if ctx.Err() != nil {
		return false
	}

	if len(candidates) == 0 {
		backed, failed = e.store.Counts()
		e.updateStatus(func(s *Status) {
			s.State = "idle"
			s.Pending = 0
			s.BackedUp = backed
			s.Failed = failed
			s.CurrentFile = ""
			s.LastSyncAt = time.Now()
		})
		return hasRecent
	}

	e.updateStatus(func(s *Status) {
		s.State = "uploading"
		s.Pending = len(candidates)
	})

	// Hash candidates sequentially with a single 64 KB buffer.
	hashBuf := make([]byte, 64*1024)
	valid := make([]candidate, 0, len(candidates))
	for i := range candidates {
		if ctx.Err() != nil {
			break
		}
		c := candidates[i]
		e.updateStatus(func(s *Status) {
			s.CurrentFile = "Hashing " + filepath.Base(c.path)
		})
		sum, err := hashFileSHA1(c.path, hashBuf)
		if err != nil {
			continue
		}
		c.sha1Hex = sum
		valid = append(valid, c)
	}

	if ctx.Err() != nil {
		return false
	}

	// Deduplicate against Immich server in batches of 100 via POST /api/assets/bulk-upload-check.
	toUpload := make([]candidate, 0, len(valid))
	for start := 0; start < len(valid); start += 100 {
		if ctx.Err() != nil {
			break
		}
		end := start + 100
		if end > len(valid) {
			end = len(valid)
		}
		batch := valid[start:end]
		items := make([]immich.BulkCheckItem, len(batch))
		byID := make(map[string]candidate, len(batch))
		for i, c := range batch {
			id := fmt.Sprintf("%d", start+i)
			items[i] = immich.BulkCheckItem{ID: id, Checksum: c.sha1Hex}
			byID[id] = c
		}
		chkCtx, chkCancel := context.WithTimeout(ctx, 30*time.Second)
		results, err := client.BulkUploadCheck(chkCtx, items)
		chkCancel()
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			// Fall back to uploading directly with x-immich-checksum header.
			toUpload = append(toUpload, batch...)
			continue
		}
		seen := make(map[string]bool, len(results))
		for _, r := range results {
			seen[r.ID] = true
			c, ok := byID[r.ID]
			if !ok {
				continue
			}
			if r.Action == "reject" && r.Reason == "duplicate" {
				e.store.Put(state.Entry{
					Path:          c.path,
					Size:          c.size,
					ModTimeUnixNs: c.mtimeNs,
					SHA1Hex:       c.sha1Hex,
					AssetID:       r.AssetID,
					Status:        state.StatusDuplicate,
					UploadedAt:    time.Now(),
				})
			} else if r.Action == "reject" {
				reason := r.Reason
				if reason == "" {
					reason = "unknown reason"
				}
				e.store.Put(state.Entry{
					Path:          c.path,
					Size:          c.size,
					ModTimeUnixNs: c.mtimeNs,
					SHA1Hex:       c.sha1Hex,
					Status:        state.StatusFailed,
					LastError:     "rejected by server: " + reason,
				})
			} else if r.Action == "accept" {
				toUpload = append(toUpload, c)
			}
		}
		for i, c := range batch {
			id := fmt.Sprintf("%d", start+i)
			if !seen[id] {
				toUpload = append(toUpload, c)
			}
		}
	}
	_ = e.store.Save()
	backed, failed = e.store.Counts()
	e.updateStatus(func(s *Status) {
		s.BackedUp = backed
		s.Failed = failed
		s.Pending = len(toUpload)
	})

	if ctx.Err() != nil {
		return false
	}

	uploadedNow := 0
	for i, c := range toUpload {
		if ctx.Err() != nil {
			break
		}
		// Re-check Wi-Fi/battery between uploads.
		if !force {
			g := e.gateFn()
			if g.Known && ((cfg.WiFiOnly && !g.WiFiConnected) || (cfg.ChargingOnly && !g.Charging) || (!g.Charging && g.BatteryLevel < cfg.MinBattery)) {
				backed, failed = e.store.Counts()
				e.updateStatus(func(s *Status) {
					s.State = "paused"
					s.PauseReason = "Conditions changed mid-sync"
					s.WiFiConnected = g.WiFiConnected
					s.Charging = g.Charging
					s.BatteryLevel = g.BatteryLevel
					s.BackedUp = backed
					s.Failed = failed
					s.Pending = len(toUpload) - i
					s.CurrentFile = ""
				})
				_ = e.store.Save()
				return false
			}
		}

		e.updateStatus(func(s *Status) {
			s.CurrentFile = filepath.Base(c.path)
			s.Pending = len(toUpload) - i
		})

		upCtx, upCancel := context.WithTimeout(ctx, 15*time.Minute)
		res, err := client.UploadAsset(upCtx, c.path, c.sha1Hex, ver)
		upCancel()
		if err != nil {
			if ctx.Err() != nil {
				// Parent context cancelled (e.g. daemon shutdown): leave file pending for next run.
				_ = e.store.Save()
				return false
			}
			e.store.Put(state.Entry{
				Path:          c.path,
				Size:          c.size,
				ModTimeUnixNs: c.mtimeNs,
				SHA1Hex:       c.sha1Hex,
				Status:        state.StatusFailed,
				LastError:     err.Error(),
			})
			e.updateStatus(func(s *Status) {
				s.LastError = fmt.Sprintf("%s: %v", filepath.Base(c.path), err)
			})
		} else {
			st := state.StatusUploaded
			if res.Status == "duplicate" {
				st = state.StatusDuplicate
			}
			e.store.Put(state.Entry{
				Path:          c.path,
				Size:          c.size,
				ModTimeUnixNs: c.mtimeNs,
				SHA1Hex:       c.sha1Hex,
				AssetID:       res.ID,
				Status:        st,
				UploadedAt:    time.Now(),
			})
			uploadedNow++
		}

		backed, failed = e.store.Counts()
		e.updateStatus(func(s *Status) {
			s.BackedUp = backed
			s.Failed = failed
			s.UploadedThis = uploadedNow
		})
		_ = e.store.Save()
	}

	if ctx.Err() != nil {
		return false
	}

	backed, failed = e.store.Counts()
	e.updateStatus(func(s *Status) {
		s.State = "idle"
		s.Pending = 0
		s.BackedUp = backed
		s.Failed = failed
		s.CurrentFile = ""
		s.LastSyncAt = time.Now()
	})
	debug.FreeOSMemory()
	return hasRecent
}

func (e *Engine) startUnixAPI() (*http.Server, error) {
	if err := os.MkdirAll(filepath.Dir(e.sockPath), 0700); err != nil {
		return nil, err
	}
	_ = os.Remove(e.sockPath)
	ln, err := net.Listen("unix", e.sockPath)
	if err != nil {
		return nil, fmt.Errorf("listen unix %s: %w", e.sockPath, err)
	}
	_ = os.Chmod(e.sockPath, 0600)

	mux := http.NewServeMux()
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(e.Snapshot())
	})
	mux.HandleFunc("/sync", func(w http.ResponseWriter, r *http.Request) {
		force := r.URL.Query().Get("force") == "1"
		e.TriggerSync(force)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("/retry-failed", func(w http.ResponseWriter, r *http.Request) {
		n := e.RetryFailed()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "cleared": n})
	})
	mux.HandleFunc("/reload", func(w http.ResponseWriter, r *http.Request) {
		e.TriggerReload()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("daemon unix api error: %v", err)
		}
	}()
	return srv, nil
}

func hashFileSHA1(path string, buf []byte) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.CopyBuffer(h, f, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func isIgnoredPath(path string) bool {
	base := filepath.Base(path)
	if strings.HasPrefix(base, ".") {
		return true
	}
	lower := strings.ToLower(base)
	for _, suf := range []string{".tmp", ".part", ".partial", ".crdownload", ".trashed"} {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}
