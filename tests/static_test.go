package tests

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"statis/internal"
)

func buildTestBundles(t *testing.T) {
	t.Helper()
	if err := internal.BuildBundles(os.DirFS("../static")); err != nil {
		t.Fatalf("BuildBundles: %v", err)
	}
}

func TestAssetURL_IsVersioned(t *testing.T) {
	buildTestBundles(t)
	url := internal.AssetURL("dashboard.css")
	if !strings.HasPrefix(url, "/assets/dashboard.css?v=") || len(url) < len("/assets/dashboard.css?v=")+8 {
		t.Errorf("AssetURL = %q, want a versioned /assets/ URL", url)
	}
}

func TestHandleAsset_CachingAndGzip(t *testing.T) {
	buildTestBundles(t)
	url := internal.AssetURL("dashboard.js")

	req := httptest.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	internal.HandleAsset(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("got HTTP %d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("versioned URL should be cached for good, got Cache-Control %q", cc)
	}
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatal("expected a gzipped body")
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	js, _ := io.ReadAll(zr)
	// The bundle holds every dashboard script, in order.
	for _, want := range []string{"function escapeHtml", "function initWidget", "function openYamlModal"} {
		if !bytes.Contains(js, []byte(want)) {
			t.Errorf("dashboard.js is missing %q", want)
		}
	}

	// A repeat visit with the ETag gets 304.
	again := httptest.NewRequest(http.MethodGet, url, nil)
	again.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	rec2 := httptest.NewRecorder()
	internal.HandleAsset(rec2, again)
	if rec2.Code != http.StatusNotModified {
		t.Errorf("If-None-Match: got HTTP %d, want 304", rec2.Code)
	}
}

func TestHandleAsset_UnversionedIsRevalidated(t *testing.T) {
	buildTestBundles(t)
	rec := httptest.NewRecorder()
	internal.HandleAsset(rec, httptest.NewRequest(http.MethodGet, "/assets/settings.css", nil))
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", cc)
	}
	if rec.Header().Get("Content-Encoding") != "" {
		t.Error("should not gzip for clients that don't ask for it")
	}

	rec = httptest.NewRecorder()
	internal.HandleAsset(rec, httptest.NewRequest(http.MethodGet, "/assets/nope.css", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown bundle: got HTTP %d, want 404", rec.Code)
	}
}

func TestCompress_OnlyTextResponses(t *testing.T) {
	handler := internal.Compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			internal.WriteJSON(w, map[string]string{"hello": strings.Repeat("world ", 100)})
		case "/png":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("\x89PNG..."))
		case "/missing":
			http.NotFound(w, r)
		}
	}))

	cases := map[string]string{"/json": "gzip", "/png": "", "/missing": ""}
	for path, want := range cases {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if got := rec.Header().Get("Content-Encoding"); got != want {
			t.Errorf("%s: Content-Encoding = %q, want %q", path, got, want)
		}
	}
}

func TestCacheResponses_SharesSuccessfulAnswers(t *testing.T) {
	var calls atomic.Int32
	handler := internal.CacheResponses(time.Minute, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.URL.Query().Get("fail") != "" {
			http.Error(w, "upstream down", http.StatusBadGateway)
			return
		}
		internal.WriteJSON(w, map[string]int32{"call": n})
	})

	get := func(url string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodGet, url, nil))
		return rec
	}

	first, second := get("/w?url=a"), get("/w?url=a")
	if first.Body.String() != second.Body.String() || calls.Load() != 1 {
		t.Errorf("same request should be answered from cache: %q then %q, %d calls", first.Body, second.Body, calls.Load())
	}
	if second.Header().Get("Content-Type") != "application/json" {
		t.Errorf("cached Content-Type = %q", second.Header().Get("Content-Type"))
	}
	get("/w?url=b")
	if calls.Load() != 2 {
		t.Error("a different query must not share the cached answer")
	}
	get("/w?fail=1")
	if rec := get("/w?fail=1"); rec.Code != http.StatusBadGateway || calls.Load() != 4 {
		t.Errorf("errors must not be cached: HTTP %d after %d calls", rec.Code, calls.Load())
	}
}

func TestHandleIconDownload_RejectsPathTraversal(t *testing.T) {
	for _, name := range []string{"../config", "..", "a/b", `a\b`, ".hidden"} {
		body := strings.NewReader(`{"name": ` + quoteJSON(name) + `}`)
		rec := httptest.NewRecorder()
		internal.HandleIconDownload(rec, httptest.NewRequest(http.MethodPost, "/api/icons/download", body))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("name %q: got HTTP %d, want 400", name, rec.Code)
		}
	}
}

func TestDownloadGoogleFont_RejectsBadNames(t *testing.T) {
	for _, name := range []string{"../../etc/passwd", "Inter;}", "a/b"} {
		if err := internal.DownloadGoogleFont(name); err == nil {
			t.Errorf("font %q should be refused", name)
		}
	}
}

func TestDownloadFile_NoPartialFileOnFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Promise more bytes than are sent, so the body read fails.
		w.Header().Set("Content-Length", "1000")
		w.Write([]byte("partial"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	path := dir + "/icon.svg"
	if err := internal.DownloadFile(srv.URL, path); err == nil {
		t.Fatal("expected an error for a truncated download")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("a failed download must not leave a file behind")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

func quoteJSON(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
