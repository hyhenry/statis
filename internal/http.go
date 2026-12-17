package internal

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Outbound HTTP. Every request to another server goes through one of these
// two clients, so none of them can hang forever on an unresponsive host.
var (
	httpClient = &http.Client{Timeout: 15 * time.Second}

	// insecureHTTPClient skips certificate checks. Homelab boxes such as
	// TrueNAS and Unraid usually serve self-signed certificates.
	insecureHTTPClient = &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
)

// fetchJSON GETs url and decodes the JSON body into target.
func fetchJSON(url string, target interface{}) error {
	resp, err := httpClient.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	return json.NewDecoder(resp.Body).Decode(target)
}

// DownloadFile saves the body of url to path. It writes to a temporary file
// first, so a failed download never leaves a half-written file that later
// looks like a finished one.
func DownloadFile(url, path string) error {
	resp, err := httpClient.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bad status: %s", resp.Status)
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed

	if _, err := io.Copy(tmp, resp.Body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// EnsureDir creates path and any missing parents.
func EnsureDir(path string) error {
	return os.MkdirAll(path, 0755)
}

// Responses

func WriteJSON(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func WriteJSONStatus(w http.ResponseWriter, status string) {
	WriteJSON(w, map[string]string{"status": status})
}

func WriteJSONStatusPath(w http.ResponseWriter, status, path string) {
	WriteJSON(w, map[string]string{"status": status, "path": path})
}

// maxJSONBodySize caps request bodies; a full config is a few KB.
const maxJSONBodySize = 5 << 20

// decodeJSONBody decodes a JSON request body into target.
func decodeJSONBody(r *http.Request, target interface{}) error {
	return json.NewDecoder(io.LimitReader(r.Body, maxJSONBodySize)).Decode(target)
}

// RequireMethod answers 405 and returns false unless r uses method.
func RequireMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	return true
}
