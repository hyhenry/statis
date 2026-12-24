package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"statis/internal"
)

// mockGoogleFonts serves "Test Mono", linking its files the two ways Google
// does, and answers 400 for any other family. It also moves the test into
// an empty directory, since fonts are saved relative to the current one.
func mockGoogleFonts(t *testing.T) {
	t.Helper()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/css2":
			// Not Query(): Go rejects the unescaped ";" between font weights.
			if !strings.HasPrefix(r.URL.RawQuery, "family=Test+Mono:") {
				http.Error(w, "unknown family", http.StatusBadRequest)
				return
			}
			fmt.Fprintf(w, "@font-face { src: url(%[1]s/s/plain.woff2) format('woff2'); }\n"+
				"@font-face { src: url(%[1]s/l/font?kit=abc&skey=1&v=v24) format('woff2'); }\n"+
				"@font-face { src: url(%[1]s/l/font?kit=def&skey=1&v=v24) format('woff2'); }\n", server.URL)
		case "/s/plain.woff2":
			fmt.Fprint(w, "plain")
		case "/l/font":
			fmt.Fprint(w, r.URL.Query().Get("kit"))
		default:
			http.NotFound(w, r)
		}
	}))

	origURL := internal.GoogleFontsCSSURL
	internal.GoogleFontsCSSURL = server.URL + "/css2"
	origDir, _ := os.Getwd()
	os.Chdir(t.TempDir())
	t.Cleanup(func() {
		os.Chdir(origDir)
		internal.GoogleFontsCSSURL = origURL
		server.Close()
	})
}

// loadFontFiles requests every file the font's CSS links to, the way a
// browser would, and returns their contents in order.
func loadFontFiles(t *testing.T, cssFile string) []string {
	t.Helper()
	css, err := os.ReadFile(filepath.Join(internal.FontsDir, cssFile))
	if err != nil {
		t.Fatal(err)
	}
	handler := http.StripPrefix("/fonts/", http.FileServer(http.Dir(internal.FontsDir)))

	var bodies []string
	for _, match := range regexp.MustCompile(`url\(([^)]+)\)`).FindAllStringSubmatch(string(css), -1) {
		if !strings.HasPrefix(match[1], "/fonts/") {
			t.Errorf("CSS still links to %s", match[1])
			continue
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, match[1], nil))
		if recorder.Code != http.StatusOK {
			t.Errorf("GET %s = %d, expected 200", match[1], recorder.Code)
		}
		bodies = append(bodies, recorder.Body.String())
	}
	return bodies
}

func TestDownloadGoogleFont_FilesLoadInBrowser(t *testing.T) {
	mockGoogleFonts(t)
	if err := internal.DownloadGoogleFont("Test Mono"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(loadFontFiles(t, "Test-Mono.css"), ","); got != "plain,abc,def" {
		t.Errorf("Font files = %q, expected %q", got, "plain,abc,def")
	}
}

func TestDownloadGoogleFont_RepairsBrokenCopy(t *testing.T) {
	mockGoogleFonts(t)
	os.MkdirAll(internal.FontsDir, 0755)
	broken := "Test-Mono_font?kit=abc&skey=1&v=v24"
	os.WriteFile(filepath.Join(internal.FontsDir, broken), []byte("abc"), 0644)
	os.WriteFile(filepath.Join(internal.FontsDir, "Test-Mono.css"), []byte("src: url(/fonts/"+broken+")"), 0644)

	if err := internal.DownloadGoogleFont("Test Mono"); err != nil {
		t.Fatal(err)
	}
	if got := len(loadFontFiles(t, "Test-Mono.css")); got != 3 {
		t.Errorf("CSS links to %d files, expected 3", got)
	}
	if _, err := os.Stat(filepath.Join(internal.FontsDir, broken)); !os.IsNotExist(err) {
		t.Error("The broken file should have been removed")
	}
}

func TestDownloadGoogleFont_KeepsUsableCopy(t *testing.T) {
	mockGoogleFonts(t)
	if err := internal.DownloadGoogleFont("Test Mono"); err != nil {
		t.Fatal(err)
	}
	internal.GoogleFontsCSSURL = "http://127.0.0.1:0" // offline
	if err := internal.DownloadGoogleFont("Test Mono"); err != nil {
		t.Errorf("A downloaded font should not need the network: %v", err)
	}
}

func TestHandleAPIConfig_WarnsAboutFont(t *testing.T) {
	mockGoogleFonts(t)
	origConfig, origPath := internal.AppConfig, internal.ConfigPath
	internal.ConfigPath = filepath.Join(t.TempDir(), "config.yaml")
	defer func() { internal.AppConfig, internal.ConfigPath = origConfig, origPath }()

	for font, wantWarning := range map[string]bool{"test mono": true, "Test Mono": false, "system": false} {
		body := fmt.Sprintf(`{"title":"T","theme":{"font_family":%q}}`, font)
		recorder := httptest.NewRecorder()
		internal.HandleAPIConfig(recorder, httptest.NewRequest(http.MethodPut, "/api/config", strings.NewReader(body)))

		var result map[string]string
		if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result["status"] != "ok" || (result["warning"] != "") != wantWarning {
			t.Errorf("Saving font %q answered %v, expected a warning: %v", font, result, wantWarning)
		}
	}
}
