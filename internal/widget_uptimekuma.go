package internal

import (
	"net/http"
	"strings"
	"sync"
)

// HandleUptimeKumaProxy merges an Uptime Kuma status page's monitor list
// (/api/status-page/<slug>) with its heartbeats and uptimes
// (/api/status-page/heartbeat/<slug>). Both are fetched at the same time.
func HandleUptimeKumaProxy(w http.ResponseWriter, r *http.Request) {
	baseURL := strings.TrimRight(r.URL.Query().Get("url"), "/")
	slug := r.URL.Query().Get("slug")
	if baseURL == "" || slug == "" {
		http.Error(w, "Missing url or slug parameter", http.StatusBadRequest)
		return
	}

	var (
		statusPage, heartbeats  map[string]interface{}
		statusErr, heartbeatErr error
		wg                      sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		statusErr = fetchJSON(baseURL+"/api/status-page/"+slug, &statusPage)
	}()
	go func() {
		defer wg.Done()
		heartbeatErr = fetchJSON(baseURL+"/api/status-page/heartbeat/"+slug, &heartbeats)
	}()
	wg.Wait()

	if statusErr != nil {
		http.Error(w, "Failed to fetch status page: "+statusErr.Error(), http.StatusBadGateway)
		return
	}
	if heartbeatErr != nil {
		http.Error(w, "Failed to fetch heartbeat data: "+heartbeatErr.Error(), http.StatusBadGateway)
		return
	}

	statusPage["heartbeatList"] = heartbeats["heartbeatList"]
	statusPage["uptimeList"] = heartbeats["uptimeList"]
	WriteJSON(w, statusPage)
}
