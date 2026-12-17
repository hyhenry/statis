package internal

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Asset cleanup: removes downloaded fonts and icons the config no longer
// uses.

type cleanupResult struct {
	FontsRemoved int      `json:"fonts_removed"`
	IconsRemoved int      `json:"icons_removed"`
	FilesRemoved []string `json:"files_removed"`
}

func HandleCleanUnusedAssets(w http.ResponseWriter, r *http.Request) {
	if !RequireMethod(w, r, http.MethodDelete) {
		return
	}

	ConfigMu.RLock()
	font := AppConfig.Theme.FontFamily
	usedIcons := GetUsedIcons()
	ConfigMu.RUnlock()

	// The active Google Font's files all start with its stem ("Inter.css",
	// "Inter_xyz.woff2").
	fontStem := ""
	if font != "" && !IsPredefinedFont(font) {
		fontStem = NormalizeFont(font)
	}

	result := cleanupResult{FilesRemoved: []string{}}
	result.FontsRemoved = removeFiles(FontsDir, "fonts", &result.FilesRemoved, func(name string) bool {
		return fontStem != "" && strings.HasPrefix(name, fontStem)
	})
	result.IconsRemoved = removeFiles(IconsDir, "icons", &result.FilesRemoved, func(name string) bool {
		return usedIcons["/icons/"+name]
	})

	log.Printf("✓ Cleaned up %d fonts and %d icons", result.FontsRemoved, result.IconsRemoved)
	WriteJSON(w, result)
}

// removeFiles deletes every file in dir that keep() rejects, records each
// as "<label>/<name>" in removed, and returns how many it deleted.
func removeFiles(dir, label string, removed *[]string, keep func(name string) bool) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || keep(name) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err == nil {
			count++
			*removed = append(*removed, label+"/"+name)
			log.Printf("Removed unused %s file: %s", label, name)
		}
	}
	return count
}

// GetUsedIcons returns the /icons/ paths the live config refers to. Call it
// with ConfigMu held.
func GetUsedIcons() map[string]bool {
	used := make(map[string]bool)
	use := func(path, iconName string) {
		if strings.HasPrefix(path, "/icons/") {
			used[path] = true
		}
		if iconName != "" {
			used["/icons/"+iconName+".svg"] = true
		}
	}
	for _, section := range AppConfig.Services {
		for _, item := range section.Items {
			use(item.Icon, item.IconName)
		}
	}
	use(AppConfig.Theme.Favicon, AppConfig.Theme.FaviconName)
	return used
}
