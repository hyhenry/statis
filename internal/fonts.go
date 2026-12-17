package internal

import (
	"bytes"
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

var (
	// Google Font family names are letters, digits and spaces
	// ("IBM Plex Mono", "M PLUS 1p"). Anything else is refused, so a font
	// name can never point outside FontsDir.
	validFontName     = regexp.MustCompile(`^[A-Za-z0-9 ]+$`)
	fontURLInCSS      = regexp.MustCompile(`url\((https://[^)]+)\)`)
	localFontURLInCSS = regexp.MustCompile(`url\(/fonts/([^)]+)\)`)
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
// predefined fonts or fonts already downloaded.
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
	if err == nil && !bytes.Contains(oldCSS, []byte(".ttf)")) {
		return nil // already downloaded, as woff2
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

// removeReplacedFontFiles deletes the local font files oldCSS used that
// newCSS no longer does (older versions saved large TTF files).
func removeReplacedFontFiles(oldCSS, newCSS string) {
	for _, match := range localFontURLInCSS.FindAllStringSubmatch(oldCSS, -1) {
		fileName := match[1]
		if !strings.Contains(newCSS, "/fonts/"+fileName) {
			os.Remove(filepath.Join(FontsDir, filepath.Base(fileName)))
		}
	}
}

func fetchGoogleFontCSS(fontName string) (string, error) {
	cssURL := "https://fonts.googleapis.com/css2?family=" + url.QueryEscape(fontName) + ":wght@300;400;500;600;700&display=swap"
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
		return "", fmt.Errorf("font not found: HTTP %d (check font name spelling)", resp.StatusCode)
	}

	css, err := io.ReadAll(resp.Body)
	return string(css), err
}

// downloadFontFiles downloads every font file the CSS links to and returns
// the CSS pointing at the local copies. Files that fail to download keep
// their remote URL.
func downloadFontFiles(css, stem string) string {
	for _, match := range fontURLInCSS.FindAllStringSubmatch(css, -1) {
		remoteURL := match[1]
		fileName := stem + "_" + filepath.Base(remoteURL)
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
