package immich

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestClientV3AndV2UploadAndDedup(t *testing.T) {
	var sawDeviceID bool
	var sawChecksum string
	var uploadedBytes int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/server/version" && r.Header.Get("x-api-key") != "test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/server/version":
			_ = json.NewEncoder(w).Encode(ServerVersion{Major: 3, Minor: 0, Patch: 3})
		case "/api/users/me":
			_ = json.NewEncoder(w).Encode(UserInfo{ID: "u1", Email: "user@example.com", Name: "Lance"})
		case "/api/assets/bulk-upload-check":
			var req struct {
				Assets []BulkCheckItem `json:"assets"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			res := make([]BulkCheckResult, len(req.Assets))
			for i, a := range req.Assets {
				if a.Checksum == "dup-sha1" {
					res[i] = BulkCheckResult{ID: a.ID, Action: "reject", Reason: "duplicate", AssetID: "existing-1"}
				} else {
					res[i] = BulkCheckResult{ID: a.ID, Action: "accept"}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": res})
		case "/api/assets":
			sawChecksum = r.Header.Get("x-immich-checksum")
			mr, err := r.MultipartReader()
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			sawDeviceID = false
			uploadedBytes = 0
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				if p.FormName() == "deviceId" {
					sawDeviceID = true
				}
				if p.FormName() == "assetData" {
					data, _ := io.ReadAll(p)
					uploadedBytes = len(data)
				}
				_ = p.Close()
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(UploadResult{ID: "new-asset-1", Status: "created"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test-key", false)
	ver, user, err := client.ValidateAuth(context.Background())
	if err != nil {
		t.Fatalf("ValidateAuth failed: %v", err)
	}
	if ver.String() != "v3.0.3" || user.Email != "user@example.com" {
		t.Fatalf("unexpected version/user: %v %+v", ver, user)
	}

	results, err := client.BulkUploadCheck(context.Background(), []BulkCheckItem{
		{ID: "1", Checksum: "dup-sha1"},
		{ID: "2", Checksum: "new-sha1"},
	})
	if err != nil || len(results) != 2 || results[0].Reason != "duplicate" || results[1].Action != "accept" {
		t.Fatalf("unexpected bulk check: %+v err=%v", results, err)
	}

	tmp := filepath.Join(t.TempDir(), "photo.jpg")
	if err := os.WriteFile(tmp, []byte("fake-jpeg-data-12345"), 0644); err != nil {
		t.Fatal(err)
	}

	// v3 upload must NOT send deviceId.
	res, err := client.UploadAsset(context.Background(), tmp, "abc123", ServerVersion{Major: 3, Minor: 0, Patch: 3})
	if err != nil || res.ID != "new-asset-1" || sawDeviceID || sawChecksum != "abc123" || uploadedBytes != 20 {
		t.Fatalf("v3 upload mismatch: res=%+v err=%v sawDeviceID=%v checksum=%q bytes=%d", res, err, sawDeviceID, sawChecksum, uploadedBytes)
	}

	// v2 upload MUST include deviceId.
	_, err = client.UploadAsset(context.Background(), tmp, "abc123", ServerVersion{Major: 2, Minor: 3, Patch: 1})
	if err != nil || !sawDeviceID {
		t.Fatalf("v2 upload should include deviceId: err=%v sawDeviceID=%v", err, sawDeviceID)
	}
}

func TestUploadAssetEarlyRejectAndCancelNoRace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reject immediately without reading request body.
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	// Create a 512 KB file so the multipart writer goroutine blocks on io.Pipe.
	tmp := filepath.Join(t.TempDir(), "big.jpg")
	if err := os.WriteFile(tmp, make([]byte, 512*1024), 0644); err != nil {
		t.Fatal(err)
	}

	client := NewClient(srv.URL, "bad-key", false)
	defer client.Close()

	if _, err := client.UploadAsset(context.Background(), tmp, "deadbeef", ServerVersion{Major: 3}); err == nil {
		t.Fatal("expected error on 401 early reject")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.UploadAsset(ctx, tmp, "deadbeef", ServerVersion{Major: 3}); err == nil {
		t.Fatal("expected error on canceled context")
	}
}
