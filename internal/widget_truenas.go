package internal

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// TrueNAS SCALE widget: talks to the TrueNAS WebSocket JSON-RPC API
// (/api/current, TrueNAS 25.04+) with an API key and returns system, pool,
// disk and backup summaries. Each section can fail on its own.

type truenasSystem struct {
	Hostname      string  `json:"hostname"`
	Version       string  `json:"version"`
	UptimeSeconds float64 `json:"uptime_seconds"`
	MemoryBytes   uint64  `json:"memory_bytes"`
	CPUModel      string  `json:"cpu_model"`
	CPUCores      int     `json:"cpu_cores"`
}

type truenasPool struct {
	Name         string  `json:"name"`
	Status       string  `json:"status"`
	StatusDetail string  `json:"status_detail,omitempty"`
	Healthy      bool    `json:"healthy"`
	SizeBytes    uint64  `json:"size_bytes"`
	AllocBytes   uint64  `json:"allocated_bytes"`
	FreeBytes    uint64  `json:"free_bytes"`
	UsedPercent  float64 `json:"used_percent"`

	// Aggregate per-vdev error counts from the pool's topology (read + write
	// + checksum errors across all data vdevs). Non-zero means ZFS has seen
	// problems even if the pool is still ONLINE.
	ReadErrors     uint64 `json:"read_errors"`
	WriteErrors    uint64 `json:"write_errors"`
	ChecksumErrors uint64 `json:"checksum_errors"`

	// Last scrub/resilver summary.
	ScanFunction string  `json:"scan_function,omitempty"`
	ScanState    string  `json:"scan_state,omitempty"`
	ScanErrors   uint64  `json:"scan_errors"`
	ScanEndTime  int64   `json:"scan_end_time,omitempty"` // unix seconds, 0 if unknown
	ScanPercent  float64 `json:"scan_percent,omitempty"`
}

type truenasDisk struct {
	Name         string             `json:"name"`
	Model        string             `json:"model"`
	Serial       string             `json:"serial"`
	SizeBytes    uint64             `json:"size_bytes"`
	Type         string             `json:"type"`
	Temperature  int                `json:"temperature,omitempty"`
	Bus          string             `json:"bus,omitempty"`
	RotationRate int                `json:"rotation_rate,omitempty"`
	SmartEnabled bool               `json:"smart_enabled"`
	TempMin      *float64           `json:"temp_min,omitempty"`
	TempMax      *float64           `json:"temp_max,omitempty"`
	TempAvg      *float64           `json:"temp_avg,omitempty"`
	TempAlerts   []truenasDiskAlert `json:"temp_alerts,omitempty"`
}

// truenasDiskAlert is a temperature alert associated with a specific disk.
type truenasDiskAlert struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

// truenasTempStats holds the aggregated temperature statistics returned by
// disk.temperature_agg. All fields are nullable (nil = no data).
type truenasTempStats struct {
	Min *float64 `json:"min"`
	Max *float64 `json:"max"`
	Avg *float64 `json:"avg"`
}

// truenasBackup is a unified view of a cloud sync or rsync task with its
// most recent job run. TrueNAS exposes these as separate endpoints but the
// UI treats them the same — a scheduled transfer with a last-run state.
type truenasBackup struct {
	ID          int     `json:"id"`
	Kind        string  `json:"kind"` // "cloudsync" | "rsync"
	Description string  `json:"description"`
	Direction   string  `json:"direction,omitempty"` // PUSH / PULL
	Enabled     bool    `json:"enabled"`
	State       string  `json:"state"` // SUCCESS / FAILED / RUNNING / WAITING / NEVER
	LastRunUnix int64   `json:"last_run_unix,omitempty"`
	ProgressPct float64 `json:"progress_percent,omitempty"`
	Error       string  `json:"error,omitempty"`
}

// WebSocket JSON-RPC 2.0 types for TrueNAS SCALE 25.04+ API.

type wsRPCRequest struct {
	JSONRPC string        `json:"jsonrpc"`
	ID      int           `json:"id"`
	Method  string        `json:"method"`
	Params  []interface{} `json:"params"`
}

type wsRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *wsRPCError     `json:"error,omitempty"`
}

type wsRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

var truenasDialer = &websocket.Dialer{
	TLSClientConfig:  insecureHTTPClient.Transport.(*http.Transport).TLSClientConfig,
	HandshakeTimeout: 10 * time.Second,
}

// truenasWSURL converts an http(s) base URL to the wss WebSocket API endpoint.
func truenasWSURL(baseURL string) string {
	switch {
	case strings.HasPrefix(baseURL, "https://"):
		return "wss://" + baseURL[len("https://"):] + "/api/current"
	case strings.HasPrefix(baseURL, "http://"):
		return "ws://" + baseURL[len("http://"):] + "/api/current"
	default:
		return "wss://" + baseURL + "/api/current"
	}
}

// dialTrueNAS opens a WebSocket connection to TrueNAS and authenticates with
// the given API key. The caller must close the returned connection.
func dialTrueNAS(baseURL, apiKey string) (*websocket.Conn, error) {
	conn, _, err := truenasDialer.Dial(truenasWSURL(baseURL), nil)
	if err != nil {
		return nil, fmt.Errorf("dial: %w", err)
	}

	req := wsRPCRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "auth.login_with_api_key",
		Params:  []interface{}{apiKey},
	}
	data, _ := json.Marshal(req)

	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		conn.Close()
		return nil, fmt.Errorf("auth send: %w", err)
	}
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("auth recv: %w", err)
	}
	var resp wsRPCResponse
	if err := json.Unmarshal(msg, &resp); err != nil {
		conn.Close()
		return nil, fmt.Errorf("auth decode: %w", err)
	}
	if resp.Error != nil {
		conn.Close()
		return nil, fmt.Errorf("auth: %s", resp.Error.Message)
	}
	var ok bool
	if err := json.Unmarshal(resp.Result, &ok); err != nil || !ok {
		conn.Close()
		return nil, fmt.Errorf("authentication rejected (invalid api_key)")
	}
	return conn, nil
}

// truenasCall sends a single JSON-RPC 2.0 request and decodes the result.
// It skips any server notifications (messages without a matching id).
func truenasCall(conn *websocket.Conn, id int, method string, params []interface{}, target interface{}) error {
	req := wsRPCRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		return fmt.Errorf("%s write: %w", method, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		conn.SetReadDeadline(deadline)
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return fmt.Errorf("%s read: %w", method, err)
		}
		var resp wsRPCResponse
		if err := json.Unmarshal(msg, &resp); err != nil || resp.ID != id {
			continue
		}
		if resp.Error != nil {
			return fmt.Errorf("%s: %s", method, resp.Error.Message)
		}
		return json.Unmarshal(resp.Result, target)
	}
}

// queryParams returns the standard empty [filters, options] pair used by
// TrueNAS query methods (pool.query, disk.query, etc.).
func queryParams() []interface{} {
	return []interface{}{[]interface{}{}, map[string]interface{}{}}
}

// HandleTrueNASSCALEWidget connects to TrueNAS SCALE via WebSocket JSON-RPC 2.0
// and fetches only the sections the client opted in to. Any single failing
// section is returned as a "<section>_error" field so the rest still render.
func HandleTrueNASSCALEWidget(w http.ResponseWriter, r *http.Request) {
	baseURL := strings.TrimRight(r.URL.Query().Get("url"), "/")
	apiKey := r.URL.Query().Get("api_key")
	if baseURL == "" || apiKey == "" {
		http.Error(w, "Missing url or api_key parameter", http.StatusBadRequest)
		return
	}

	showSystem := r.URL.Query().Get("show_system") != "false"
	showPools := r.URL.Query().Get("show_pools") != "false"
	showDisks := r.URL.Query().Get("show_disks") != "false"
	showBackups := r.URL.Query().Get("show_backups") != "false"

	conn, err := dialTrueNAS(baseURL, apiKey)
	if err != nil {
		http.Error(w, "TrueNAS connect: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer conn.Close()

	response := map[string]interface{}{}
	id := 2

	if showSystem {
		var raw map[string]interface{}
		if err := truenasCall(conn, id, "system.info", []interface{}{}, &raw); err != nil {
			response["system_error"] = err.Error()
		} else {
			response["system"] = parseTrueNASSystem(raw)
		}
		id++
	}

	if showPools {
		var raw []map[string]interface{}
		if err := truenasCall(conn, id, "pool.query", queryParams(), &raw); err != nil {
			response["pools_error"] = err.Error()
		} else {
			response["pools"] = parseTrueNASPools(raw)
		}
		id++
	}

	if showDisks {
		var rawDisks []map[string]interface{}
		diskErr := truenasCall(conn, id, "disk.query", queryParams(), &rawDisks)
		id++

		var tempAgg map[string]truenasTempStats
		var rawAlerts []map[string]interface{}

		if diskErr == nil && len(rawDisks) > 0 {
			// Collect disk names for the batch temperature calls.
			names := make([]string, 0, len(rawDisks))
			for _, d := range rawDisks {
				if n := jsonString(d["name"]); n != "" {
					names = append(names, n)
				}
			}
			if len(names) > 0 {
				// Non-fatal: if these fail we just omit the extra data.
				_ = truenasCall(conn, id, "disk.temperature_agg", []interface{}{names, 7}, &tempAgg)
				id++
				_ = truenasCall(conn, id, "disk.temperature_alerts", []interface{}{names}, &rawAlerts)
				id++
			}
		}

		if diskErr != nil {
			response["disks_error"] = diskErr.Error()
		} else {
			response["disks"] = parseTrueNASDisks(rawDisks, tempAgg, rawAlerts)
		}
	}

	if showBackups {
		var cloudsync, rsync []map[string]interface{}
		cloudErr := truenasCall(conn, id, "cloudsync.query", queryParams(), &cloudsync)
		id++
		rsyncErr := truenasCall(conn, id, "rsynctask.query", queryParams(), &rsync)

		if cloudErr != nil && rsyncErr != nil {
			response["backups_error"] = fmt.Sprintf("cloudsync: %v; rsync: %v", cloudErr, rsyncErr)
		} else {
			response["backups"] = parseTrueNASBackups(cloudsync, rsync)
		}
	}

	WriteJSON(w, response)
}

func parseTrueNASSystem(raw map[string]interface{}) truenasSystem {
	sys := truenasSystem{
		Hostname:      jsonString(raw["hostname"]),
		Version:       jsonString(raw["version"]),
		UptimeSeconds: jsonFloat(raw["uptime_seconds"]),
		MemoryBytes:   jsonUint(raw["physmem"]),
		CPUModel:      jsonString(raw["model"]),
		CPUCores:      jsonInt(raw["cores"]),
	}
	return sys
}

func parseTrueNASPools(raw []map[string]interface{}) []truenasPool {
	pools := make([]truenasPool, 0, len(raw))
	for _, p := range raw {
		size := jsonUint(p["size"])
		alloc := jsonUint(p["allocated"])
		if alloc == 0 {
			alloc = jsonUint(p["used"])
		}
		free := jsonUint(p["free"])
		if size == 0 && alloc > 0 && free > 0 {
			size = alloc + free
		}
		var usedPct float64
		if size > 0 {
			usedPct = float64(alloc) / float64(size) * 100
		}
		status := jsonString(p["status"])
		read, write, cksum := sumVdevErrors(p["topology"])
		scanFn, scanState, scanErrors, scanEnd, scanPct := parseScan(p["scan"])
		pools = append(pools, truenasPool{
			Name:           jsonString(p["name"]),
			Status:         status,
			StatusDetail:   jsonString(p["status_detail"]),
			Healthy:        jsonBool(p["healthy"]) || strings.EqualFold(status, "ONLINE"),
			SizeBytes:      size,
			AllocBytes:     alloc,
			FreeBytes:      free,
			UsedPercent:    usedPct,
			ReadErrors:     read,
			WriteErrors:    write,
			ChecksumErrors: cksum,
			ScanFunction:   scanFn,
			ScanState:      scanState,
			ScanErrors:     scanErrors,
			ScanEndTime:    scanEnd,
			ScanPercent:    scanPct,
		})
	}
	return pools
}

// sumVdevErrors walks a pool's "topology" object and sums read_errors,
// write_errors, and checksum_errors across every vdev in every group
// (data, log, cache, spare). ZFS reports these at each vdev level, so a
// healthy-looking ONLINE pool can still have accumulated errors worth
// surfacing.
func sumVdevErrors(topology interface{}) (read, write, cksum uint64) {
	topo, ok := topology.(map[string]interface{})
	if !ok {
		return
	}
	for _, groupVal := range topo {
		group, ok := groupVal.([]interface{})
		if !ok {
			continue
		}
		for _, vdevVal := range group {
			r, w, c := walkVdevErrors(vdevVal)
			read += r
			write += w
			cksum += c
		}
	}
	return
}

func walkVdevErrors(vdev interface{}) (read, write, cksum uint64) {
	v, ok := vdev.(map[string]interface{})
	if !ok {
		return
	}
	if stats, ok := v["stats"].(map[string]interface{}); ok {
		read += jsonUint(stats["read_errors"])
		write += jsonUint(stats["write_errors"])
		cksum += jsonUint(stats["checksum_errors"])
	}
	if children, ok := v["children"].([]interface{}); ok {
		for _, child := range children {
			r, w, c := walkVdevErrors(child)
			read += r
			write += w
			cksum += c
		}
	}
	return
}

// parseScan extracts fields from pool.scan. TrueNAS wraps timestamps as
// {"$date": <epoch-ms>}, so we unwrap that shape for end_time.
func parseScan(scan interface{}) (function, state string, errors uint64, endUnix int64, percent float64) {
	s, ok := scan.(map[string]interface{})
	if !ok {
		return
	}
	function = jsonString(s["function"])
	state = jsonString(s["state"])
	errors = jsonUint(s["errors"])
	percent = jsonFloat(s["percentage"])
	if end, ok := s["end_time"].(map[string]interface{}); ok {
		if ms, ok := end["$date"].(float64); ok {
			endUnix = int64(ms / 1000)
		}
	} else if ts := jsonString(s["end_time"]); ts != "" {
		if t, err := time.Parse(time.RFC3339, ts); err == nil {
			endUnix = t.Unix()
		}
	}
	return
}

func parseTrueNASDisks(raw []map[string]interface{}, tempAgg map[string]truenasTempStats, rawAlerts []map[string]interface{}) []truenasDisk {
	disks := make([]truenasDisk, 0, len(raw))
	for _, d := range raw {
		name := jsonString(d["name"])
		disk := truenasDisk{
			Name:         name,
			Model:        jsonString(d["model"]),
			Serial:       jsonString(d["serial"]),
			SizeBytes:    jsonUint(d["size"]),
			Type:         jsonString(d["type"]),
			Temperature:  jsonInt(d["temperature"]),
			Bus:          jsonString(d["bus"]),
			RotationRate: jsonInt(d["rotationrate"]),
			SmartEnabled: jsonBool(d["togglesmart"]),
		}

		// Merge 7-day temperature aggregates (nil when not available).
		if stats, ok := tempAgg[name]; ok {
			disk.TempMin = stats.Min
			disk.TempMax = stats.Max
			disk.TempAvg = stats.Avg
		}

		// Attach any temperature alerts for this disk. TrueNAS encodes the
		// disk name in either args["disk"] or the deduplication key string.
		for _, a := range rawAlerts {
			level := jsonString(a["level"])
			text := jsonString(a["text"])
			if level == "" || text == "" {
				continue
			}
			matched := false
			if args, ok := a["args"].(map[string]interface{}); ok {
				if jsonString(args["disk"]) == name {
					matched = true
				}
			}
			if !matched {
				if key := jsonString(a["key"]); key != "" && strings.Contains(key, name) {
					matched = true
				}
			}
			if matched {
				disk.TempAlerts = append(disk.TempAlerts, truenasDiskAlert{Level: level, Text: text})
			}
		}

		disks = append(disks, disk)
	}
	return disks
}

func parseTrueNASBackups(cloudsync, rsync []map[string]interface{}) []truenasBackup {
	backups := make([]truenasBackup, 0, len(cloudsync)+len(rsync))
	for _, task := range cloudsync {
		desc := jsonString(task["description"])
		if desc == "" {
			// Cloud sync tasks fall back to "<path> → <remote>".
			desc = strings.TrimSpace(jsonString(task["path"]))
		}
		backups = append(backups, parseBackupTask(task, "cloudsync", desc))
	}
	for _, task := range rsync {
		// rsync tasks use "desc" field (not "description") in some versions;
		// also fall back to path.
		desc := jsonString(task["description"])
		if desc == "" {
			desc = jsonString(task["desc"])
		}
		if desc == "" {
			path := jsonString(task["path"])
			remote := jsonString(task["remotepath"])
			desc = strings.TrimSpace(path + " → " + remote)
			if desc == "→" {
				desc = "rsync task"
			}
		}
		backups = append(backups, parseBackupTask(task, "rsync", desc))
	}
	return backups
}

func parseBackupTask(task map[string]interface{}, kind, desc string) truenasBackup {
	b := truenasBackup{
		ID:          jsonInt(task["id"]),
		Kind:        kind,
		Description: desc,
		Direction:   jsonString(task["direction"]),
		Enabled:     jsonBool(task["enabled"]),
		State:       "NEVER",
	}

	job, ok := task["job"].(map[string]interface{})
	if !ok || job == nil {
		return b
	}

	b.State = strings.ToUpper(jsonString(job["state"]))
	if b.State == "" {
		b.State = "NEVER"
	}
	b.Error = jsonString(job["error"])

	if prog, ok := job["progress"].(map[string]interface{}); ok {
		b.ProgressPct = jsonFloat(prog["percent"])
	}

	// TrueNAS hands time_finished / time_started in the "$date": epoch-ms
	// wrapper. We prefer finished for completed jobs, fall back to started
	// for running ones so the UI can still show "started X ago".
	if finished := unwrapDateField(job["time_finished"]); finished != 0 {
		b.LastRunUnix = finished
	} else if started := unwrapDateField(job["time_started"]); started != 0 {
		b.LastRunUnix = started
	}
	return b
}

func unwrapDateField(v interface{}) int64 {
	switch x := v.(type) {
	case map[string]interface{}:
		if ms, ok := x["$date"].(float64); ok {
			return int64(ms / 1000)
		}
	case string:
		if t, err := time.Parse(time.RFC3339, x); err == nil {
			return t.Unix()
		}
	case float64:
		return int64(x / 1000)
	}
	return 0
}
