package internal

import (
	"bytes"
	"net/http"
	"sync"
	"time"
)

// CacheResponses wraps a widget proxy so identical requests made within ttl
// share one upstream fetch. Every open dashboard polls every widget, so
// without this several open tabs multiply the load on Uptime Kuma, TrueNAS,
// Unraid and feed servers. Only successful responses are kept.
func CacheResponses(ttl time.Duration, next http.HandlerFunc) http.HandlerFunc {
	var (
		mu      sync.Mutex
		entries = map[string]cachedResponse{}
	)

	return func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.RequestURI()

		mu.Lock()
		entry, ok := entries[key]
		mu.Unlock()
		if ok && time.Now().Before(entry.expires) {
			entry.writeTo(w)
			return
		}

		rec := &responseRecorder{header: http.Header{}, status: http.StatusOK}
		next(rec, r)
		entry = cachedResponse{
			status:      rec.status,
			contentType: rec.header.Get("Content-Type"),
			body:        rec.body.Bytes(),
			expires:     time.Now().Add(ttl),
		}
		if entry.status == http.StatusOK {
			mu.Lock()
			pruneExpired(entries)
			entries[key] = entry
			mu.Unlock()
		}
		entry.writeTo(w)
	}
}

type cachedResponse struct {
	status      int
	contentType string
	body        []byte
	expires     time.Time
}

func (c cachedResponse) writeTo(w http.ResponseWriter) {
	if c.contentType != "" {
		w.Header().Set("Content-Type", c.contentType)
	}
	w.WriteHeader(c.status)
	w.Write(c.body)
}

func pruneExpired(entries map[string]cachedResponse) {
	now := time.Now()
	for key, entry := range entries {
		if now.After(entry.expires) {
			delete(entries, key)
		}
	}
}

// responseRecorder captures a handler's response so it can be cached.
type responseRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *responseRecorder) Header() http.Header         { return r.header }
func (r *responseRecorder) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *responseRecorder) WriteHeader(status int)      { r.status = status }
