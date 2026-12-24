package internal

import (
	"crypto/sha256"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Google Fonts are downloaded once into FontsDir and served from /fonts/,
// so the dashboard works offline and never calls Google from the browser.

const FontsDir = "./fonts"

// GoogleFontsCSSURL is the Google Fonts stylesheet API. Tests replace it.
var GoogleFontsCSSURL = "https://fonts.googleapis.com/css2"

var (
	// Google Font family names are letters, digits and spaces
	// ("IBM Plex Mono", "M PLUS 1p"). Anything else is refused, so a font
	// name can never point outside FontsDir.
	validFontName     = regexp.MustCompile(`^[A-Za-z0-9 ]+$`)
	fontURLInCSS      = regexp.MustCompile(`url\((https?://[^)]+)\)`)
	localFontURLInCSS = regexp.MustCompile(`url\(/fonts/([^)]+)\)`)
	// File names that mean the same thing in a URL as they do on disk.
	urlSafeFileName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

func IsPredefinedFont(fontName string) bool {
	return PredefinedFonts[fontName]
}

// NormalizeFont turns a font name into its file name stem ("Fira Code" →
// "Fira-Code").
func NormalizeFont(fontName string) string {
	return strings.ReplaceAll(fontName, " ", "-")
}

// DownloadGoogleFont saves a Google Font's CSS and font files locally, with
// the CSS rewritten to point at the local copies. It does nothing for
// predefined fonts or fonts already downloaded and usable.
func DownloadGoogleFont(fontName string) error {
	if fontName == "" || IsPredefinedFont(fontName) {
		return nil
	}
	if !validFontName.MatchString(fontName) {
		return fmt.Errorf("invalid font name %q", fontName)
	}
	if err := EnsureDir(FontsDir); err != nil {
		return err
	}

	stem := NormalizeFont(fontName)
	cssPath := filepath.Join(FontsDir, stem+".css")
	oldCSS, err := os.ReadFile(cssPath)
	if err == nil && fontFilesUsable(string(oldCSS)) {
		return nil
	}

	css, err := fetchGoogleFontCSS(fontName)
	if err != nil {
		return err
	}
	css = downloadFontFiles(css, stem)

	if err := os.WriteFile(cssPath, []byte(css), 0644); err != nil {
		return err
	}
	removeReplacedFontFiles(string(oldCSS), css)
	log.Printf("✓ Downloaded Google Font: %s", fontName)
	return nil
}

// fontFilesUsable reports whether every local file css links to can be
// loaded. Older versions saved large TTF files, and could save files with a
// "?" in the name, which browsers read as the start of a query string; both
// need downloading again.
func fontFilesUsable(css string) bool {
	for _, match := range localFontURLInCSS.FindAllStringSubmatch(css, -1) {
		fileName := match[1]
		if !urlSafeFileName.MatchString(fileName) || strings.HasSuffix(fileName, ".ttf") {
			return false
		}
		if _, err := os.Stat(filepath.Join(FontsDir, fileName)); err != nil {
			return false
		}
	}
	return true
}

// removeReplacedFontFiles deletes the local font files oldCSS used that
// newCSS no longer does.
func removeReplacedFontFiles(oldCSS, newCSS string) {
	for _, match := range localFontURLInCSS.FindAllStringSubmatch(oldCSS, -1) {
		fileName := match[1]
		if !strings.Contains(newCSS, "/fonts/"+fileName) {
			os.Remove(filepath.Join(FontsDir, filepath.Base(fileName)))
		}
	}
}

func fetchGoogleFontCSS(fontName string) (string, error) {
	cssURL := GoogleFontsCSSURL + "?family=" + url.QueryEscape(fontName) + ":wght@300;400;500;600;700&display=swap"
	req, err := http.NewRequest(http.MethodGet, cssURL, nil)
	if err != nil {
		return "", err
	}
	// Google picks the font format from the User-Agent; a current Chrome
	// gets woff2, about a third the size of the TTF older agents get.
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Google Fonts answered HTTP %d (check the spelling and capital letters)", resp.StatusCode)
	}

	css, err := io.ReadAll(resp.Body)
	return string(css), err
}

// fontFileName names the local copy of a font file. Google links some files
// as ".../abc.woff2" and others as ".../font?kit=abc&skey=..."; the second
// kind is named after a hash of its URL instead.
func fontFileName(stem, remoteURL string) string {
	base := filepath.Base(remoteURL)
	if !urlSafeFileName.MatchString(base) {
		base = fmt.Sprintf("%x.woff2", sha256.Sum256([]byte(remoteURL)))
	}
	return stem + "_" + base
}

// downloadFontFiles downloads every font file the CSS links to and returns
// the CSS pointing at the local copies. Files that fail to download keep
// their remote URL.
func downloadFontFiles(css, stem string) string {
	for _, match := range fontURLInCSS.FindAllStringSubmatch(css, -1) {
		remoteURL := match[1]
		fileName := fontFileName(stem, remoteURL)
		localPath := filepath.Join(FontsDir, fileName)

		if _, err := os.Stat(localPath); os.IsNotExist(err) {
			if err := DownloadFile(remoteURL, localPath); err != nil {
				log.Printf("Warning: Failed to download font file %s: %v", remoteURL, err)
				continue
			}
		}
		css = strings.Replace(css, remoteURL, "/fonts/"+fileName, 1)
	}
	return css
}
