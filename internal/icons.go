package internal

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Service and favicon icons. Library icons come from homarr-labs/dashboard-
// icons and are downloaded into IconsDir on first use; uploads are saved
// there too. Everything in IconsDir is served from /icons/.

const (
	IconsDir        = "./icons"
	IconCDNBase     = "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons"
	iconManifestURL = IconCDNBase + "@main/tree.json"
	iconCacheTTL    = 24 * time.Hour
	maxUploadSize   = 5 << 20 // 5MB
)

var (
	// Library icon names are like "portainer-dark". Anything else is
	// refused, so a name can never point outside IconsDir.
	validIconName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

	// Runs of anything but letters, digits and "_" (dashes included, so
	// "a--b" collapses to "a-b").
	filenameSeparators = regexp.MustCompile(`[^a-zA-Z0-9_]+`)

	allowedIconExts = map[string]bool{
		".svg": true, ".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
	}

	// The library's icon list, fetched once a day.
	iconManifest    []string
	iconManifestAge time.Time
	iconManifestMu  sync.Mutex
)

func isValidIconName(name string) bool {
	return validIconName.MatchString(name) && !strings.Contains(name, "..")
}

// HandleIconSearch lists library icons whose names contain ?q=.
func HandleIconSearch(w http.ResponseWriter, r *http.Request) {
	if !RequireMethod(w, r, http.MethodGet) {
		return
	}

	icons, err := getIconManifest()
	if err != nil {
		log.Printf("Failed to fetch icon manifest: %v", err)
		http.Error(w, "Failed to fetch icon list", http.StatusInternalServerError)
		return
	}

	query := strings.ToLower(r.URL.Query().Get("q"))
	matches := []string{}
	for _, icon := range icons {
		if strings.Contains(strings.ToLower(icon), query) {
			matches = append(matches, icon)
		}
	}
	WriteJSON(w, map[string]interface{}{"icons": matches, "total": len(matches)})
}

func getIconManifest() ([]string, error) {
	iconManifestMu.Lock()
	defer iconManifestMu.Unlock()
	if len(iconManifest) > 0 && time.Since(iconManifestAge) < iconCacheTTL {
		return iconManifest, nil
	}

	// tree.json lists file names per format: {"svg": ["plex.svg", ...], ...}
	var tree struct {
		SVG []string `json:"svg"`
	}
	if err := fetchJSON(iconManifestURL, &tree); err != nil {
		return nil, err
	}

	icons := make([]string, 0, len(tree.SVG))
	seen := make(map[string]bool, len(tree.SVG))
	for _, file := range tree.SVG {
		name := strings.TrimSuffix(file, ".svg")
		if !seen[name] {
			seen[name] = true
			icons = append(icons, name)
		}
	}
	iconManifest, iconManifestAge = icons, time.Now()
	return icons, nil
}

// HandleIconDownload saves a library icon locally and returns its path.
func HandleIconDownload(w http.ResponseWriter, r *http.Request) {
	if !RequireMethod(w, r, http.MethodPost) {
		return
	}

	var req struct {
		Name   string `json:"name"`
		Format string `json:"format"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if req.Name == "" {
		http.Error(w, "Missing icon name", http.StatusBadRequest)
		return
	}
	if req.Format == "" {
		req.Format = "svg"
	}
	if req.Format != "svg" && req.Format != "png" {
		http.Error(w, "Invalid format (must be svg or png)", http.StatusBadRequest)
		return
	}
	if !isValidIconName(req.Name) {
		http.Error(w, "Invalid icon name", http.StatusBadRequest)
		return
	}

	path, _, err := downloadLibraryIcon(req.Name, req.Format)
	if err != nil {
		log.Printf("Failed to download icon '%s': %v", req.Name, err)
		http.Error(w, "Failed to download icon", http.StatusBadGateway)
		return
	}
	WriteJSONStatusPath(w, "ok", path)
}

// downloadLibraryIcon makes sure a library icon is in IconsDir and returns
// its /icons/ path. downloaded is false if it was already there.
func downloadLibraryIcon(name, format string) (path string, downloaded bool, err error) {
	if !isValidIconName(name) {
		return "", false, fmt.Errorf("invalid icon name %q", name)
	}
	if err := EnsureDir(IconsDir); err != nil {
		return "", false, err
	}

	fileName := name + "." + format
	localPath := filepath.Join(IconsDir, fileName)
	path = "/icons/" + fileName
	if _, err := os.Stat(localPath); err == nil {
		return path, false, nil
	}

	remoteURL := fmt.Sprintf("%s/%s/%s", IconCDNBase, format, fileName)
	if err := DownloadFile(remoteURL, localPath); err != nil {
		return "", false, err
	}
	log.Printf("✓ Downloaded icon: %s", fileName)
	return path, true, nil
}

// ProcessIconNames downloads the library icon named by every icon_name (and
// the theme's favicon_name) and points icon / favicon at the local copy.
// It returns true if it changed any path.
func ProcessIconNames(cfg *Config) bool {
	changed := false
	resolve := func(iconName string, iconPath *string, label string) {
		if iconName == "" {
			return
		}
		path, _, err := downloadLibraryIcon(iconName, "svg")
		if err != nil {
			log.Printf("Warning: Failed to download icon '%s' for %s: %v", iconName, label, err)
			return
		}
		if *iconPath != path {
			*iconPath = path
			changed = true
		}
	}

	for i := range cfg.Services {
		for j := range cfg.Services[i].Items {
			item := &cfg.Services[i].Items[j]
			resolve(item.IconName, &item.Icon, "'"+item.Name+"'")
		}
	}
	resolve(cfg.Theme.FaviconName, &cfg.Theme.Favicon, "favicon")
	return changed
}

// HandleIconUpload saves an uploaded image into IconsDir under a safe,
// unique name and returns its path.
func HandleIconUpload(w http.ResponseWriter, r *http.Request) {
	if !RequireMethod(w, r, http.MethodPost) {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize)
	if err := r.ParseMultipartForm(maxUploadSize); err != nil {
		http.Error(w, "File too large (max 5MB)", http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("icon")
	if err != nil {
		http.Error(w, "Missing icon file", http.StatusBadRequest)
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	if !allowedIconExts[ext] {
		http.Error(w, "Invalid file type (allowed: svg, png, jpg, jpeg, gif, webp)", http.StatusBadRequest)
		return
	}
	if err := EnsureDir(IconsDir); err != nil {
		http.Error(w, "Failed to create icons directory", http.StatusInternalServerError)
		return
	}

	baseName := SanitizeFilename(strings.TrimSuffix(filepath.Base(header.Filename), filepath.Ext(header.Filename)))
	if baseName == "" {
		baseName = "icon"
	}
	fileName, localPath := UniqueFilename(IconsDir, baseName, ext)

	dst, err := os.Create(localPath)
	if err != nil {
		http.Error(w, "Failed to save icon", http.StatusInternalServerError)
		return
	}
	_, copyErr := io.Copy(dst, file)
	closeErr := dst.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(localPath)
		http.Error(w, "Failed to save icon", http.StatusInternalServerError)
		return
	}

	log.Printf("✓ Uploaded icon: %s", fileName)
	WriteJSONStatusPath(w, "ok", "/icons/"+fileName)
}

// SanitizeFilename keeps letters, digits and "_", turning every other run
// of characters into a single "-", trimmed from the ends.
func SanitizeFilename(name string) string {
	return strings.Trim(filenameSeparators.ReplaceAllString(name, "-"), "-")
}

// UniqueFilename returns a file name in dir that isn't taken yet, adding
// "-1", "-2", ... to baseName as needed, and its full path.
func UniqueFilename(dir, baseName, ext string) (string, string) {
	fileName := baseName + ext
	for n := 1; ; n++ {
		path := filepath.Join(dir, fileName)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return fileName, path
		}
		fileName = fmt.Sprintf("%s-%d%s", baseName, n, ext)
	}
}
