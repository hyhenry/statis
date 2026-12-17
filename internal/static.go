package internal

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

// Page assets. Each page loads one stylesheet and one script, joined at
// startup from the files listed here (in cascade / load order). They are
// served from /assets/ with a content hash in the URL, so browsers keep
// them for a year and download them again only after an upgrade changes
// them.
var pageBundles = map[string][]string{
	"dashboard.css": {"css/normalize.css", "css/skeleton.css", "css/base.css", "css/layout.css", "css/components.css", "css/modals.css"},
	"settings.css":  {"css/normalize.css", "css/skeleton.css", "css/base.css", "css/layout.css", "css/components.css", "css/settings.css", "css/modals.css"},
	"dashboard.js":  {"js/utils.js", "js/widgets.js", "js/yaml-editor.js"},
	"settings.js":   {"js/utils.js", "js/editor-ui.js", "js/icon-picker.js", "js/services-editor.js", "js/widgets-editor.js", "js/settings.js"},
}

type bundle struct {
	contentType string
	version     string // short content hash
	plain       []byte
	gzipped     []byte
}

var bundles = map[string]*bundle{}

// BuildBundles joins the files in pageBundles, read from static (the
// embedded static/ directory). Call it once at startup.
func BuildBundles(static fs.FS) error {
	for name, files := range pageBundles {
		var joined bytes.Buffer
		for _, file := range files {
			data, err := fs.ReadFile(static, file)
			if err != nil {
				return fmt.Errorf("bundle %s: %w", name, err)
			}
			fmt.Fprintf(&joined, "/* %s */\n", file)
			joined.Write(data)
			joined.WriteString("\n")
		}

		sum := sha256.Sum256(joined.Bytes())
		var gz bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
		zw.Write(joined.Bytes())
		zw.Close()

		bundles[name] = &bundle{
			contentType: mime.TypeByExtension(path.Ext(name)),
			version:     hex.EncodeToString(sum[:])[:12],
			plain:       joined.Bytes(),
			gzipped:     gz.Bytes(),
		}
	}
	return nil
}

// AssetURL is the versioned URL of a page bundle, for templates:
// {{asset "dashboard.css"}} → /assets/dashboard.css?v=1a2b3c4d5e6f
func AssetURL(name string) string {
	if b, ok := bundles[name]; ok {
		return "/assets/" + name + "?v=" + b.version
	}
	return "/assets/" + name
}

// HandleAsset serves page bundles.
func HandleAsset(w http.ResponseWriter, r *http.Request) {
	b, ok := bundles[strings.TrimPrefix(r.URL.Path, "/assets/")]
	if !ok {
		http.NotFound(w, r)
		return
	}

	etag := `"` + b.version + `"`
	h := w.Header()
	h.Set("Content-Type", b.contentType)
	h.Set("ETag", etag)
	h.Set("Vary", "Accept-Encoding")
	if r.URL.Query().Get("v") == b.version {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	if acceptsGzip(r) {
		h.Set("Content-Encoding", "gzip")
		w.Write(b.gzipped)
		return
	}
	w.Write(b.plain)
}

// Compress gzips text responses (pages, JSON, SVG icons) for clients that
// accept it. Responses that are already encoded, partial or not text pass
// through untouched.
func Compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !acceptsGzip(r) || r.Header.Get("Range") != "" {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w}
		defer gw.Close()
		next.ServeHTTP(gw, r)
	})
}

func acceptsGzip(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")
}

func isCompressible(contentType string) bool {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	return strings.HasPrefix(mediaType, "text/") ||
		mediaType == "application/json" ||
		mediaType == "application/javascript" ||
		mediaType == "image/svg+xml"
}

// gzipResponseWriter decides on the first WriteHeader (or Write) whether to
// compress, based on the status and the Content-Type set by then.
type gzipResponseWriter struct {
	http.ResponseWriter
	gz      *gzip.Writer
	decided bool
}

func (g *gzipResponseWriter) WriteHeader(status int) {
	if !g.decided {
		g.decided = true
		h := g.Header()
		if status == http.StatusOK && h.Get("Content-Encoding") == "" && isCompressible(h.Get("Content-Type")) {
			h.Del("Content-Length")
			h.Set("Content-Encoding", "gzip")
			h.Add("Vary", "Accept-Encoding")
			g.gz = gzip.NewWriter(g.ResponseWriter)
		}
	}
	g.ResponseWriter.WriteHeader(status)
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	if !g.decided {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(b))
		}
		g.WriteHeader(http.StatusOK)
	}
	if g.gz != nil {
		return g.gz.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

func (g *gzipResponseWriter) Close() {
	if g.gz != nil {
		g.gz.Close()
	}
}
