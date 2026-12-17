package internal

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Unraid widget: queries the Unraid API (GraphQL at /graphql, built into
// Unraid 7.2+, or the Unraid Connect plugin on older releases) with an API
// key and returns a normalised summary. Each section is a separate query, so
// a key without e.g. Docker permission, or a schema difference in one area,
// only fails that section ("<section>_error"), like the TrueNAS widget.
//
// Field names follow unraid/api's generated-schema.graphql. Units to note:
// ArrayDisk size/fsSize/fsFree/fsUsed and array capacity are kilobytes;
// info.os.uptime is the boot time as an ISO string; BigInt values may arrive
// as JSON numbers or strings, so every number is parsed leniently.

type unraidSystem struct {
	Hostname         string               `json:"hostname"`
	Version          string               `json:"version,omitempty"`
	UptimeSeconds    float64              `json:"uptime_seconds,omitempty"`
	CPUModel         string               `json:"cpu_model,omitempty"`
	CPUCores         int                  `json:"cpu_cores,omitempty"`
	CPUThreads       int                  `json:"cpu_threads,omitempty"`
	MemoryTotalBytes uint64               `json:"memory_total_bytes,omitempty"`
	MemoryUsedPct    *float64             `json:"memory_used_percent,omitempty"`
	Notifications    *unraidNotifications `json:"notifications,omitempty"`
}

type unraidNotifications struct {
	Alert   int `json:"alert"`
	Warning int `json:"warning"`
	Info    int `json:"info"`
}

type unraidArray struct {
	State       string        `json:"state"`
	Started     bool          `json:"started"`
	TotalBytes  uint64        `json:"total_bytes"`
	UsedBytes   uint64        `json:"used_bytes"`
	FreeBytes   uint64        `json:"free_bytes"`
	UsedPercent float64       `json:"used_percent"`
	Parity      *unraidParity `json:"parity,omitempty"`
}

type unraidParity struct {
	Status          string `json:"status"` // NEVER_RUN RUNNING PAUSED COMPLETED CANCELLED FAILED
	Running         bool   `json:"running"`
	Paused          bool   `json:"paused"`
	Correcting      bool   `json:"correcting"`
	Progress        int    `json:"progress,omitempty"`
	Errors          int    `json:"errors"`
	DateUnix        int64  `json:"date_unix,omitempty"`
	DurationSeconds int    `json:"duration_seconds,omitempty"`
}

type unraidDisk struct {
	Name        string   `json:"name"`
	Device      string   `json:"device,omitempty"`
	Role        string   `json:"role"` // parity | data | cache
	Status      string   `json:"status"`
	OK          bool     `json:"ok"`
	Temp        *int     `json:"temp,omitempty"` // nil when spun down or unknown
	Spinning    *bool    `json:"spinning,omitempty"`
	Rotational  bool     `json:"rotational"`
	SizeBytes   uint64   `json:"size_bytes"`
	FsSizeBytes uint64   `json:"fs_size_bytes,omitempty"`
	FsUsedBytes uint64   `json:"fs_used_bytes,omitempty"`
	UsedPercent *float64 `json:"used_percent,omitempty"`
	FsType      string   `json:"fs_type,omitempty"`
	Errors      uint64   `json:"errors"`
}

type unraidContainers struct {
	Running    int               `json:"running"`
	Total      int               `json:"total"`
	Containers []unraidContainer `json:"containers"`
}

type unraidContainer struct {
	Name      string `json:"name"`
	Image     string `json:"image,omitempty"`
	State     string `json:"state"` // RUNNING PAUSED EXITED
	Status    string `json:"status,omitempty"`
	AutoStart bool   `json:"auto_start"`
}

type unraidVMs struct {
	Running int        `json:"running"`
	Total   int        `json:"total"`
	Domains []unraidVM `json:"domains"`
}

type unraidVM struct {
	Name  string `json:"name"`
	State string `json:"state"` // RUNNING PAUSED SHUTOFF ...
}

// GraphQL documents, one per section.
const (
	unraidSystemQuery = `query { info { os { hostname uptime } cpu { brand cores threads } versions { core { unraid } } } }`
	// Fallback for API versions without info.versions.core.
	unraidSystemQueryNoVersion = `query { info { os { hostname uptime } cpu { brand cores threads } } }`
	unraidMemoryQuery          = `query { metrics { memory { total percentTotal } } }`
	unraidNotificationsQuery   = `query { notifications { overview { unread { alert warning info } } } }`
	unraidArrayQuery           = `query { array { state capacity { kilobytes { free used total } }
		parities { ...D } disks { ...D } caches { ...D } } }
		fragment D on ArrayDisk { name device size status temp numErrors fsSize fsUsed fsType type isSpinning rotational }`
	// Fallback for older APIs (e.g. the Connect plugin) whose ArrayDisk
	// lacks some of the newer fields above.
	unraidArrayQueryBasic = `query { array { state capacity { kilobytes { free used total } }
		parities { ...D } disks { ...D } caches { ...D } } }
		fragment D on ArrayDisk { name device size status temp numErrors fsSize fsUsed }`
	unraidParityQuery = `query { array { parityCheckStatus { status progress errors date duration running paused correcting } } }`
	unraidDockerQuery = `query { docker { containers { names image state status autoStart } } }`
	unraidVMsQuery    = `query { vms { domains { name state } } }`
)

var unraidHTTPClient = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		// Unraid boxes commonly use self-signed or myunraid.net certificates.
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	},
	// Don't follow redirects automatically: Go turns a redirected POST into
	// a GET. unraidPost re-posts to the new location itself.
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// unraidPost sends one GraphQL query and returns its "data". GraphQL can
// return data and errors together: a disk with no temperature reading (NaN
// in Unraid) nulls that one field and adds an error. So the response only
// counts as failed when the query's root field (e.g. "array") is missing;
// then the first GraphQL error message, if any, explains why.
func unraidPost(endpoint, apiKey, query, root string) (map[string]interface{}, error) {
	body, _ := json.Marshal(map[string]string{"query": query})

	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("x-api-key", apiKey)

		resp, err := unraidHTTPClient.Do(req)
		if err != nil {
			return nil, err
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()

		// Follow redirects (typically http -> https) by re-posting.
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			loc, err := resp.Location()
			if err != nil {
				return nil, fmt.Errorf("redirect without location (HTTP %d)", resp.StatusCode)
			}
			endpoint = loc.String()
			continue
		}
		if readErr != nil {
			return nil, readErr
		}

		var envelope struct {
			Data   map[string]interface{} `json:"data"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(data, &envelope); err != nil {
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				return nil, fmt.Errorf("HTTP %d: check the API key and its permissions", resp.StatusCode)
			}
			return nil, fmt.Errorf("HTTP %d: not a GraphQL response", resp.StatusCode)
		}
		if envelope.Data == nil || envelope.Data[root] == nil {
			if len(envelope.Errors) > 0 {
				return nil, errors.New(envelope.Errors[0].Message)
			}
			if resp.StatusCode != http.StatusOK {
				return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
			}
			return nil, fmt.Errorf("%s not available on this server", root)
		}
		return envelope.Data, nil
	}
	return nil, errors.New("too many redirects")
}

// unraidGraphQLURL turns the configured base URL into the /graphql endpoint.
func unraidGraphQLURL(base string) (string, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if !strings.Contains(base, "://") {
		base = "http://" + base
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid url")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("url must be http or https")
	}
	if !strings.HasSuffix(u.Path, "/graphql") {
		u.Path = strings.TrimRight(u.Path, "/") + "/graphql"
	}
	return u.String(), nil
}

// HandleUnraidWidget fetches the sections the client opted in to, in
// parallel, and returns them with per-section errors.
func HandleUnraidWidget(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	apiKey := q.Get("api_key")
	if q.Get("url") == "" || apiKey == "" {
		http.Error(w, "Missing url or api_key parameter", http.StatusBadRequest)
		return
	}
	endpoint, err := unraidGraphQLURL(q.Get("url"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	show := func(name string) bool { return q.Get("show_"+name) != "false" }
	showArray, showDisks := show("array"), show("disks")

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		response = map[string]interface{}{}
	)
	set := func(key string, value interface{}) {
		mu.Lock()
		response[key] = value
		mu.Unlock()
	}
	run := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}

	if show("system") {
		run(func() {
			sys, err := fetchUnraidSystem(endpoint, apiKey)
			if err != nil {
				set("system_error", err.Error())
				return
			}
			set("system", sys)
		})
	}

	if showArray || showDisks {
		run(func() {
			raw, err := unraidPost(endpoint, apiKey, unraidArrayQuery, "array")
			if err != nil {
				if fallback, err2 := unraidPost(endpoint, apiKey, unraidArrayQueryBasic, "array"); err2 == nil {
					raw, err = fallback, nil
				}
			}
			if err != nil {
				if showArray {
					set("array_error", err.Error())
				}
				if showDisks {
					set("disks_error", err.Error())
				}
				return
			}
			arr, _ := raw["array"].(map[string]interface{})
			if showArray {
				summary := parseUnraidArray(arr)
				// Parity status is its own query: older APIs lack it, and a
				// failure there shouldn't hide the array.
				if p, err := unraidPost(endpoint, apiKey, unraidParityQuery, "array"); err == nil {
					summary.Parity = parseUnraidParity(p)
				}
				set("array", summary)
			}
			if showDisks {
				set("disks", parseUnraidDisks(arr))
			}
		})
	}

	if show("docker") {
		run(func() {
			raw, err := unraidPost(endpoint, apiKey, unraidDockerQuery, "docker")
			if err != nil {
				set("docker_error", err.Error())
				return
			}
			set("docker", parseUnraidDocker(raw))
		})
	}

	if show("vms") {
		run(func() {
			raw, err := unraidPost(endpoint, apiKey, unraidVMsQuery, "vms")
			if err != nil {
				set("vms_error", err.Error())
				return
			}
			set("vms", parseUnraidVMs(raw))
		})
	}

	wg.Wait()
	WriteJSON(w, response)
}

func fetchUnraidSystem(endpoint, apiKey string) (unraidSystem, error) {
	raw, err := unraidPost(endpoint, apiKey, unraidSystemQuery, "info")
	if err != nil {
		// Retry without the version field before giving up.
		fallback, err2 := unraidPost(endpoint, apiKey, unraidSystemQueryNoVersion, "info")
		if err2 != nil {
			return unraidSystem{}, err
		}
		raw = fallback
	}
	sys := parseUnraidSystem(raw, time.Now())

	// Optional extras: memory and notifications need their own permissions.
	if mem, err := unraidPost(endpoint, apiKey, unraidMemoryQuery, "metrics"); err == nil {
		m := nestedMap(mem, "metrics", "memory")
		sys.MemoryTotalBytes = uint64(numberOr(m["total"], 0))
		if pct, ok := number(m["percentTotal"]); ok {
			sys.MemoryUsedPct = &pct
		}
	}
	if notes, err := unraidPost(endpoint, apiKey, unraidNotificationsQuery, "notifications"); err == nil {
		u := nestedMap(notes, "notifications", "overview", "unread")
		if u != nil {
			sys.Notifications = &unraidNotifications{
				Alert:   int(numberOr(u["alert"], 0)),
				Warning: int(numberOr(u["warning"], 0)),
				Info:    int(numberOr(u["info"], 0)),
			}
		}
	}
	return sys, nil
}

// ParseUnraidSystem is exported for tests.
func ParseUnraidSystem(raw map[string]interface{}, now time.Time) unraidSystem {
	return parseUnraidSystem(raw, now)
}

func parseUnraidSystem(raw map[string]interface{}, now time.Time) unraidSystem {
	osInfo := nestedMap(raw, "info", "os")
	cpu := nestedMap(raw, "info", "cpu")
	sys := unraidSystem{
		Hostname:   str(osInfo["hostname"]),
		Version:    str(nestedMap(raw, "info", "versions", "core")["unraid"]),
		CPUModel:   cleanCPUBrand(str(cpu["brand"])),
		CPUCores:   int(numberOr(cpu["cores"], 0)),
		CPUThreads: int(numberOr(cpu["threads"], 0)),
	}
	// uptime is the boot time ("Boot time ISO string").
	if boot := str(osInfo["uptime"]); boot != "" {
		if t, err := time.Parse(time.RFC3339, boot); err == nil && t.Before(now) {
			sys.UptimeSeconds = now.Sub(t).Seconds()
		}
	}
	return sys
}

// cleanCPUBrand tidies the CPU brand. For Intel 12th gen and later, Unraid
// reports "12th Gen Intel(R) Core(TM) i3-12100" as "Gen Intel® Core™
// i3-12100", dropping the generation number; drop the stray "Gen" too.
func cleanCPUBrand(brand string) string {
	brand = strings.TrimSpace(brand)
	return strings.TrimSpace(strings.TrimPrefix(brand, "Gen "))
}

// ParseUnraidArray is exported for tests.
func ParseUnraidArray(arr map[string]interface{}) unraidArray { return parseUnraidArray(arr) }

func parseUnraidArray(arr map[string]interface{}) unraidArray {
	kb := nestedMap(arr, "capacity", "kilobytes")
	a := unraidArray{
		State:      str(arr["state"]),
		TotalBytes: kbToBytes(kb["total"]),
		UsedBytes:  kbToBytes(kb["used"]),
		FreeBytes:  kbToBytes(kb["free"]),
	}
	a.Started = strings.EqualFold(a.State, "STARTED")
	if a.TotalBytes > 0 {
		a.UsedPercent = float64(a.UsedBytes) / float64(a.TotalBytes) * 100
	}
	return a
}

func parseUnraidParity(raw map[string]interface{}) *unraidParity {
	p := nestedMap(raw, "array", "parityCheckStatus")
	if p == nil {
		return nil
	}
	out := &unraidParity{
		Status:          str(p["status"]),
		Running:         boolean(p["running"]),
		Paused:          boolean(p["paused"]),
		Correcting:      boolean(p["correcting"]),
		Progress:        int(numberOr(p["progress"], 0)),
		Errors:          int(numberOr(p["errors"], 0)),
		DurationSeconds: int(numberOr(p["duration"], 0)),
	}
	if d := str(p["date"]); d != "" {
		if t, err := time.Parse(time.RFC3339, d); err == nil {
			out.DateUnix = t.Unix()
		}
	}
	return out
}

// ParseUnraidDisks is exported for tests.
func ParseUnraidDisks(arr map[string]interface{}) []unraidDisk { return parseUnraidDisks(arr) }

func parseUnraidDisks(arr map[string]interface{}) []unraidDisk {
	disks := []unraidDisk{}
	for _, group := range []struct{ key, role string }{
		{"parities", "parity"}, {"disks", "data"}, {"caches", "cache"},
	} {
		list, _ := arr[group.key].([]interface{})
		for _, item := range list {
			d, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			status := str(d["status"])
			// Empty slots (no disk present) aren't worth a row.
			if status == "DISK_NP" {
				continue
			}
			disk := unraidDisk{
				Name:        str(d["name"]),
				Device:      str(d["device"]),
				Role:        group.role,
				Status:      status,
				OK:          status == "DISK_OK" || status == "",
				Rotational:  boolean(d["rotational"]),
				SizeBytes:   kbToBytes(d["size"]),
				FsSizeBytes: kbToBytes(d["fsSize"]),
				FsUsedBytes: kbToBytes(d["fsUsed"]),
				FsType:      str(d["fsType"]),
				Errors:      uint64(numberOr(d["numErrors"], 0)),
			}
			if t, ok := number(d["temp"]); ok && t > 0 {
				ti := int(t)
				disk.Temp = &ti
			}
			if s, ok := d["isSpinning"].(bool); ok {
				disk.Spinning = &s
			}
			if disk.FsSizeBytes > 0 {
				pct := float64(disk.FsUsedBytes) / float64(disk.FsSizeBytes) * 100
				disk.UsedPercent = &pct
			}
			disks = append(disks, disk)
		}
	}
	return disks
}

func parseUnraidDocker(raw map[string]interface{}) unraidContainers {
	out := unraidContainers{Containers: []unraidContainer{}}
	list, _ := nestedMap(raw, "docker")["containers"].([]interface{})
	for _, item := range list {
		c, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		name := ""
		if names, ok := c["names"].([]interface{}); ok && len(names) > 0 {
			name = strings.TrimPrefix(str(names[0]), "/")
		}
		ct := unraidContainer{
			Name:      name,
			Image:     str(c["image"]),
			State:     str(c["state"]),
			Status:    str(c["status"]),
			AutoStart: boolean(c["autoStart"]),
		}
		if strings.EqualFold(ct.State, "RUNNING") {
			out.Running++
		}
		out.Containers = append(out.Containers, ct)
	}
	out.Total = len(out.Containers)
	sortByRunningThenName(out.Containers, func(c unraidContainer) (bool, string) {
		return strings.EqualFold(c.State, "RUNNING"), c.Name
	})
	return out
}

func parseUnraidVMs(raw map[string]interface{}) unraidVMs {
	out := unraidVMs{Domains: []unraidVM{}}
	list, _ := nestedMap(raw, "vms")["domains"].([]interface{})
	for _, item := range list {
		d, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		vm := unraidVM{Name: str(d["name"]), State: str(d["state"])}
		if strings.EqualFold(vm.State, "RUNNING") {
			out.Running++
		}
		out.Domains = append(out.Domains, vm)
	}
	out.Total = len(out.Domains)
	sortByRunningThenName(out.Domains, func(v unraidVM) (bool, string) {
		return strings.EqualFold(v.State, "RUNNING"), v.Name
	})
	return out
}

// sortByRunningThenName puts running items first, then sorts by name.
func sortByRunningThenName[T any](items []T, key func(T) (bool, string)) {
	sort.SliceStable(items, func(i, j int) bool {
		ri, ni := key(items[i])
		rj, nj := key(items[j])
		if ri != rj {
			return ri
		}
		return strings.ToLower(ni) < strings.ToLower(nj)
	})
}

// ---------- lenient JSON accessors ----------

func nestedMap(m map[string]interface{}, keys ...string) map[string]interface{} {
	cur := m
	for _, k := range keys {
		next, ok := cur[k].(map[string]interface{})
		if !ok {
			return nil
		}
		cur = next
	}
	return cur
}

func str(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func boolean(v interface{}) bool {
	b, _ := v.(bool)
	return b
}

// number reads a JSON number, or a numeric string (BigInt may be either).
func number(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	}
	return 0, false
}

func numberOr(v interface{}, fallback float64) float64 {
	if n, ok := number(v); ok {
		return n
	}
	return fallback
}

func kbToBytes(v interface{}) uint64 {
	n, ok := number(v)
	if !ok || n <= 0 {
		return 0
	}
	return uint64(n * 1024)
}
