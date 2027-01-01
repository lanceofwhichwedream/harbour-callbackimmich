package immich

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Client struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

type ServerVersion struct {
	Major int `json:"major"`
	Minor int `json:"minor"`
	Patch int `json:"patch"`
}

func (v ServerVersion) String() string {
	return fmt.Sprintf("v%d.%d.%d", v.Major, v.Minor, v.Patch)
}

type UserInfo struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

type MediaTypes struct {
	Image   []string `json:"image"`
	Video   []string `json:"video"`
	Sidecar []string `json:"sidecar"`
}

type BulkCheckItem struct {
	ID       string `json:"id"`
	Checksum string `json:"checksum"`
}

type BulkCheckResult struct {
	ID        string `json:"id"`
	Action    string `json:"action"` // "accept" or "reject"
	Reason    string `json:"reason"` // "duplicate" or "unsupported-format"
	AssetID   string `json:"assetId"`
	IsTrashed bool   `json:"isTrashed"`
}

type UploadResult struct {
	ID     string `json:"id"`
	Status string `json:"status"` // "created" or "duplicate"
}

func NewClient(serverURL, apiKey string, insecureSkipVerify bool) *Client {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: insecureSkipVerify, //nolint:gosec // user-configurable for self-signed homelab certs
		},
		MaxIdleConns:        4,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: 15 * time.Second,
	}
	base := strings.TrimRight(strings.TrimSpace(serverURL), "/")
	if !strings.HasSuffix(base, "/api") {
		base += "/api"
	}
	return &Client{
		baseURL: base,
		apiKey:  strings.TrimSpace(apiKey),
		httpClient: &http.Client{
			Transport: tr,
		},
	}
}

func (c *Client) Close() {
	if c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
}

func (c *Client) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if c.apiKey != "" {
		req.Header.Set("x-api-key", c.apiKey)
	}
	return req, nil
}

func (c *Client) ServerVersion(ctx context.Context) (ServerVersion, error) {
	var ver ServerVersion
	req, err := c.newRequest(ctx, http.MethodGet, "/server/version", nil)
	if err != nil {
		return ver, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ver, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return ver, fmt.Errorf("server/version HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if err := json.NewDecoder(resp.Body).Decode(&ver); err != nil {
		return ver, err
	}
	return ver, nil
}

func (c *Client) ValidateAuth(ctx context.Context) (ServerVersion, UserInfo, error) {
	ver, err := c.ServerVersion(ctx)
	if err != nil {
		return ver, UserInfo{}, err
	}
	req, err := c.newRequest(ctx, http.MethodGet, "/users/me", nil)
	if err != nil {
		return ver, UserInfo{}, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ver, UserInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ver, UserInfo{}, fmt.Errorf("authentication failed (HTTP %d): check your API key", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return ver, UserInfo{}, fmt.Errorf("users/me HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var user UserInfo
	if err := json.NewDecoder(resp.Body).Decode(&user); err != nil {
		return ver, user, err
	}
	return ver, user, nil
}

func (c *Client) SupportedMediaTypes(ctx context.Context) (map[string]bool, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/server/media-types", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("media-types HTTP %d", resp.StatusCode)
	}
	var mt MediaTypes
	if err := json.NewDecoder(resp.Body).Decode(&mt); err != nil {
		return nil, err
	}
	exts := make(map[string]bool, len(mt.Image)+len(mt.Video))
	for _, e := range mt.Image {
		exts[strings.ToLower(e)] = true
	}
	for _, e := range mt.Video {
		exts[strings.ToLower(e)] = true
	}
	return exts, nil
}

func DefaultMediaExtensions() map[string]bool {
	exts := []string{
		".jpg", ".jpeg", ".png", ".heic", ".heif", ".webp", ".gif", ".dng", ".tif", ".tiff", ".avif",
		".mp4", ".mov", ".m4v", ".3gp", ".mkv", ".webm", ".avi",
	}
	out := make(map[string]bool, len(exts))
	for _, e := range exts {
		out[e] = true
	}
	return out
}

func (c *Client) BulkUploadCheck(ctx context.Context, items []BulkCheckItem) ([]BulkCheckResult, error) {
	payload, err := json.Marshal(struct {
		Assets []BulkCheckItem `json:"assets"`
	}{Assets: items})
	if err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, "/assets/bulk-upload-check", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("bulk-upload-check HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var out struct {
		Results []BulkCheckResult `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out.Results, nil
}

// UploadAsset streams filePath directly to POST /api/assets via io.Pipe with a 64 KB buffer
// so large videos never blow up RSS. Supports both Immich v2 (deviceId/deviceAssetId) and v3+.
func (c *Client) UploadAsset(ctx context.Context, filePath string, sha1Hex string, ver ServerVersion) (UploadResult, error) {
	var result UploadResult
	f, err := os.Open(filePath)
	if err != nil {
		return result, err
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return result, err
	}
	modUTC := fi.ModTime().UTC().Format(time.RFC3339)
	filename := filepath.Base(filePath)

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	contentType := mw.FormDataContentType()
	done := make(chan struct{})

	go func() {
		defer close(done)
		var writeErr error
		defer func() {
			if closeErr := mw.Close(); closeErr != nil && writeErr == nil {
				writeErr = closeErr
			}
			_ = pw.CloseWithError(writeErr)
		}()

		writeField := func(k, v string) error {
			return mw.WriteField(k, v)
		}
		if ver.Major > 0 && ver.Major < 3 {
			deviceAssetID := fmt.Sprintf("%s-%d-%d", filename, fi.Size(), fi.ModTime().Unix())
			if writeErr = writeField("deviceAssetId", deviceAssetID); writeErr != nil {
				return
			}
			if writeErr = writeField("deviceId", "callback-8020"); writeErr != nil {
				return
			}
		}
		if writeErr = writeField("fileCreatedAt", modUTC); writeErr != nil {
			return
		}
		if writeErr = writeField("fileModifiedAt", modUTC); writeErr != nil {
			return
		}
		if writeErr = writeField("filename", filename); writeErr != nil {
			return
		}

		part, err := mw.CreateFormFile("assetData", filename)
		if err != nil {
			writeErr = err
			return
		}
		buf := make([]byte, 64*1024)
		if _, err := io.CopyBuffer(part, f, buf); err != nil {
			writeErr = err
			return
		}
	}()
	// Ensure the reader pipe is closed and the writer goroutine exits before f.Close() runs.
	defer func() {
		_ = pr.Close()
		<-done
	}()

	req, err := c.newRequest(ctx, http.MethodPost, "/assets", pr)
	if err != nil {
		return result, err
	}
	req.Header.Set("Content-Type", contentType)
	if sha1Hex != "" {
		req.Header.Set("x-immich-checksum", sha1Hex)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return result, fmt.Errorf("upload HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return result, err
	}
	if result.Status == "" {
		if resp.StatusCode == http.StatusOK {
			result.Status = "duplicate"
		} else {
			result.Status = "created"
		}
	}
	return result, nil
}
