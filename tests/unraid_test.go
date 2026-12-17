package tests

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"statis/internal"
)

// mockUnraid answers the widget's GraphQL queries by matching on the query
// text. Responses mix BigInt-as-string and BigInt-as-number on purpose,
// since the schema doesn't say which the API sends.
type mockUnraid struct {
	t          *testing.T
	apiKey     string
	failDocker bool // respond to the docker query with a permission error
	noVersions bool // reject queries that ask for info.versions
	oldAPI     bool // reject the newer ArrayDisk fields (isSpinning etc.)
	partial    bool // array data with a nulled field and an error alongside
	noDocker   bool // docker: null, as when Docker is disabled

	mu      sync.Mutex
	methods []string // HTTP method of every request; the widget queries in parallel
}

func (m *mockUnraid) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	m.methods = append(m.methods, r.Method)
	m.mu.Unlock()
	if r.URL.Path != "/graphql" {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("x-api-key") != m.apiKey {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, "Unauthorized")
		return
	}
	var body struct {
		Query string `json:"query"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	q := body.Query
	reply := func(data string) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":`+data+`}`)
	}
	fail := func(msg string) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":null,"errors":[{"message":"`+msg+`"}]}`)
	}

	switch {
	case strings.Contains(q, "info {"):
		if m.noVersions && strings.Contains(q, "versions") {
			fail(`Cannot query field \"versions\" on type \"Info\".`)
			return
		}
		versions := ""
		if strings.Contains(q, "versions") {
			versions = `,"versions":{"core":{"unraid":"7.2.1"}}`
		}
		reply(`{"info":{"os":{"hostname":"tower","uptime":"2026-12-15T12:00:00Z"},
			"cpu":{"brand":" AMD Ryzen 7 5700G ","cores":8,"threads":16}` + versions + `}}`)
	case strings.Contains(q, "metrics"):
		reply(`{"metrics":{"memory":{"total":"34359738368","percentTotal":41.5}}}`)
	case strings.Contains(q, "notifications"):
		reply(`{"notifications":{"overview":{"unread":{"alert":1,"warning":2,"info":5}}}}`)
	case strings.Contains(q, "parityCheckStatus"):
		reply(`{"array":{"parityCheckStatus":{"status":"COMPLETED","progress":100,"errors":0,
			"date":"2026-12-01T03:00:00Z","duration":36000,"running":false,"paused":false,"correcting":false}}}`)
	case strings.Contains(q, "array {") && m.oldAPI && strings.Contains(q, "isSpinning"):
		fail(`Cannot query field \"isSpinning\" on type \"ArrayDisk\".`)
	case strings.Contains(q, "array {") && m.partial:
		// An empty slot's temp is NaN, which GraphQL can't send as Int: the
		// field comes back null and an error is listed next to the data.
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":{"array":{"state":"STARTED",
			"capacity":{"kilobytes":{"free":"1","used":"1","total":"2"}},
			"parities":[],"caches":[],
			"disks":[{"name":"disk1","status":"DISK_OK","temp":30,"size":"100"},
				{"name":"disk2","status":"DISK_NP","temp":null}]}},
			"errors":[{"message":"Int cannot represent non-integer value: NaN","path":["array","disks",1,"temp"]}]}`)
	case strings.Contains(q, "array {"):
		reply(`{"array":{"state":"STARTED",
			"capacity":{"kilobytes":{"free":"6000000000","used":"2000000000","total":"8000000000"}},
			"parities":[{"name":"parity","device":"sdb","size":"8000000000","status":"DISK_OK","temp":34,"numErrors":"0","type":"PARITY","isSpinning":true,"rotational":true}],
			"disks":[
				{"name":"disk1","device":"sdc","size":8000000000,"status":"DISK_OK","temp":null,"numErrors":0,"fsSize":"7800000000","fsUsed":"3900000000","fsType":"xfs","type":"DATA","isSpinning":false,"rotational":true},
				{"name":"disk2","device":"sdd","size":"4000000000","status":"DISK_DSBL","temp":41,"numErrors":"12","fsSize":"3900000000","fsUsed":"100000","fsType":"xfs","type":"DATA","isSpinning":true,"rotational":true},
				{"name":"disk3","status":"DISK_NP","type":"DATA"}],
			"caches":[{"name":"cache","device":"nvme0n1","size":"1000000000","status":"DISK_OK","temp":"48","numErrors":0,"fsSize":"990000000","fsUsed":"500000000","fsType":"btrfs","type":"CACHE","isSpinning":true,"rotational":false}]}}`)
	case strings.Contains(q, "docker"):
		if m.noDocker {
			reply(`{"docker":null}`)
			return
		}
		if m.failDocker {
			fail("Forbidden resource")
			return
		}
		reply(`{"docker":{"containers":[
			{"names":["/zigbee"],"image":"koenkk/zigbee2mqtt","state":"EXITED","status":"Exited (1) 2 hours ago","autoStart":true},
			{"names":["/plex"],"image":"plexinc/pms-docker","state":"RUNNING","status":"Up 3 days","autoStart":true},
			{"names":["/Adminer"],"image":"adminer","state":"RUNNING","status":"Up 3 days","autoStart":false}]}}`)
	case strings.Contains(q, "vms"):
		reply(`{"vms":{"domains":[{"name":"Windows 11","state":"SHUTOFF"},{"name":"HomeAssistant","state":"RUNNING"}]}}`)
	default:
		m.t.Errorf("unexpected query: %s", q)
		fail("unexpected query")
	}
}

func callUnraid(t *testing.T, params url.Values) (int, map[string]json.RawMessage) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/widget/unraid?"+params.Encode(), nil)
	rec := httptest.NewRecorder()
	internal.HandleUnraidWidget(rec, req)
	var out map[string]json.RawMessage
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("response is not JSON: %v\n%s", err, rec.Body.String())
		}
	}
	return rec.Code, out
}

func decode[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}

func TestHandleUnraidWidget_MissingParams(t *testing.T) {
	for _, params := range []url.Values{
		{},
		{"url": {"http://tower"}},
		{"api_key": {"k"}},
	} {
		code, _ := callUnraid(t, params)
		if code != http.StatusBadRequest {
			t.Errorf("params %v: got HTTP %d, want 400", params, code)
		}
	}
}

func TestHandleUnraidWidget_AllSections(t *testing.T) {
	mock := &mockUnraid{t: t, apiKey: "secret"}
	srv := httptest.NewServer(mock)
	defer srv.Close()

	code, out := callUnraid(t, url.Values{"url": {srv.URL + "/"}, "api_key": {"secret"}})
	if code != http.StatusOK {
		t.Fatalf("got HTTP %d", code)
	}
	for _, key := range []string{"system_error", "array_error", "disks_error", "docker_error", "vms_error"} {
		if _, ok := out[key]; ok {
			t.Errorf("unexpected %s: %s", key, out[key])
		}
	}

	sys := decode[struct {
		Hostname      string  `json:"hostname"`
		Version       string  `json:"version"`
		Uptime        float64 `json:"uptime_seconds"`
		CPU           string  `json:"cpu_model"`
		Cores         int     `json:"cpu_cores"`
		Threads       int     `json:"cpu_threads"`
		Memory        uint64  `json:"memory_total_bytes"`
		MemPct        float64 `json:"memory_used_percent"`
		Notifications struct {
			Alert, Warning, Info int
		} `json:"notifications"`
	}](t, out["system"])
	if sys.Hostname != "tower" || sys.Version != "7.2.1" || sys.CPU != "AMD Ryzen 7 5700G" || sys.Cores != 8 || sys.Threads != 16 {
		t.Errorf("system = %+v", sys)
	}
	if sys.Memory != 34359738368 || sys.MemPct != 41.5 {
		t.Errorf("memory = %d bytes, %.1f%%", sys.Memory, sys.MemPct)
	}
	if sys.Uptime <= 0 {
		t.Errorf("uptime should be derived from the boot time, got %v", sys.Uptime)
	}
	if sys.Notifications.Alert != 1 || sys.Notifications.Warning != 2 {
		t.Errorf("notifications = %+v", sys.Notifications)
	}

	arr := decode[struct {
		State   string  `json:"state"`
		Started bool    `json:"started"`
		Total   uint64  `json:"total_bytes"`
		Used    uint64  `json:"used_bytes"`
		Pct     float64 `json:"used_percent"`
		Parity  struct {
			Status   string `json:"status"`
			Errors   int    `json:"errors"`
			DateUnix int64  `json:"date_unix"`
		} `json:"parity"`
	}](t, out["array"])
	// Capacity is reported in kilobytes; the widget returns bytes.
	if !arr.Started || arr.Total != 8000000000*1024 || arr.Used != 2000000000*1024 || arr.Pct != 25 {
		t.Errorf("array = %+v", arr)
	}
	if arr.Parity.Status != "COMPLETED" || arr.Parity.DateUnix != time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("parity = %+v", arr.Parity)
	}

	disks := decode[[]struct {
		Name     string   `json:"name"`
		Role     string   `json:"role"`
		OK       bool     `json:"ok"`
		Temp     *int     `json:"temp"`
		Spinning *bool    `json:"spinning"`
		Size     uint64   `json:"size_bytes"`
		UsedPct  *float64 `json:"used_percent"`
		Errors   uint64   `json:"errors"`
	}](t, out["disks"])
	if len(disks) != 4 {
		t.Fatalf("want parity, disk1, disk2, cache (empty slot dropped), got %d: %+v", len(disks), disks)
	}
	names := []string{disks[0].Name, disks[1].Name, disks[2].Name, disks[3].Name}
	if strings.Join(names, ",") != "parity,disk1,disk2,cache" {
		t.Errorf("disk order = %v", names)
	}
	if disks[0].Role != "parity" || disks[3].Role != "cache" || disks[1].Role != "data" {
		t.Errorf("roles = %s %s %s", disks[0].Role, disks[1].Role, disks[3].Role)
	}
	if disks[1].Temp != nil || disks[1].Spinning == nil || *disks[1].Spinning {
		t.Errorf("disk1 is spun down: temp should be absent, spinning false; got %+v", disks[1])
	}
	if disks[1].Size != 8000000000*1024 || disks[1].UsedPct == nil || *disks[1].UsedPct != 50 {
		t.Errorf("disk1 size/usage = %d, %v", disks[1].Size, disks[1].UsedPct)
	}
	if disks[2].OK || disks[2].Errors != 12 {
		t.Errorf("disk2 is disabled with errors: %+v", disks[2])
	}
	if disks[3].Temp == nil || *disks[3].Temp != 48 {
		t.Errorf("cache temp given as a string should parse: %+v", disks[3].Temp)
	}

	docker := decode[struct {
		Running    int `json:"running"`
		Total      int `json:"total"`
		Containers []struct {
			Name      string `json:"name"`
			AutoStart bool   `json:"auto_start"`
		} `json:"containers"`
	}](t, out["docker"])
	if docker.Running != 2 || docker.Total != 3 {
		t.Errorf("docker counts = %d/%d", docker.Running, docker.Total)
	}
	// Running first, then by name, with the leading slash stripped.
	got := []string{docker.Containers[0].Name, docker.Containers[1].Name, docker.Containers[2].Name}
	if strings.Join(got, ",") != "Adminer,plex,zigbee" {
		t.Errorf("container order = %v", got)
	}

	vms := decode[struct {
		Running int `json:"running"`
		Total   int `json:"total"`
	}](t, out["vms"])
	if vms.Running != 1 || vms.Total != 2 {
		t.Errorf("vms = %+v", vms)
	}

	for _, m := range mock.methods {
		if m != http.MethodPost {
			t.Errorf("GraphQL requests must be POST, saw %s", m)
		}
	}
}

func TestHandleUnraidWidget_SectionErrorIsIsolated(t *testing.T) {
	srv := httptest.NewServer(&mockUnraid{t: t, apiKey: "k", failDocker: true})
	defer srv.Close()

	_, out := callUnraid(t, url.Values{"url": {srv.URL}, "api_key": {"k"}})
	if _, ok := out["docker"]; ok {
		t.Error("docker should be missing when its query fails")
	}
	if msg := decode[string](t, out["docker_error"]); msg != "Forbidden resource" {
		t.Errorf("docker_error = %q", msg)
	}
	for _, key := range []string{"system", "array", "disks", "vms"} {
		if _, ok := out[key]; !ok {
			t.Errorf("%s should still be present", key)
		}
	}
}

func TestHandleUnraidWidget_SectionToggles(t *testing.T) {
	srv := httptest.NewServer(&mockUnraid{t: t, apiKey: "k"})
	defer srv.Close()

	_, out := callUnraid(t, url.Values{
		"url": {srv.URL}, "api_key": {"k"},
		"show_system": {"false"}, "show_array": {"false"}, "show_docker": {"false"}, "show_vms": {"false"},
	})
	if len(out) != 1 || out["disks"] == nil {
		t.Errorf("only disks should be returned, got keys %v", keysOf(out))
	}
}

func TestHandleUnraidWidget_SystemWithoutVersionField(t *testing.T) {
	srv := httptest.NewServer(&mockUnraid{t: t, apiKey: "k", noVersions: true})
	defer srv.Close()

	_, out := callUnraid(t, url.Values{"url": {srv.URL}, "api_key": {"k"}, "show_array": {"false"},
		"show_disks": {"false"}, "show_docker": {"false"}, "show_vms": {"false"}})
	sys := decode[struct {
		Hostname string `json:"hostname"`
		Version  string `json:"version"`
	}](t, out["system"])
	if sys.Hostname != "tower" || sys.Version != "" {
		t.Errorf("older APIs without versions should still give system info, got %+v", sys)
	}
}

func TestHandleUnraidWidget_BadAPIKey(t *testing.T) {
	srv := httptest.NewServer(&mockUnraid{t: t, apiKey: "right"})
	defer srv.Close()

	_, out := callUnraid(t, url.Values{"url": {srv.URL}, "api_key": {"wrong"}, "show_disks": {"false"}})
	msg := decode[string](t, out["array_error"])
	if !strings.Contains(msg, "401") || !strings.Contains(msg, "API key") {
		t.Errorf("array_error should explain the 401, got %q", msg)
	}
}

// Unraid often redirects http to https. Go's client would turn the POST into
// a GET on a 302, so the widget must re-POST to the new location itself.
func TestHandleUnraidWidget_FollowsRedirectWithPost(t *testing.T) {
	mock := &mockUnraid{t: t, apiKey: "k"}
	target := httptest.NewServer(mock)
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer redirector.Close()

	_, out := callUnraid(t, url.Values{"url": {redirector.URL}, "api_key": {"k"},
		"show_system": {"false"}, "show_disks": {"false"}, "show_docker": {"false"}, "show_vms": {"false"}})
	if _, ok := out["array"]; !ok {
		t.Fatalf("array missing after redirect: %v", keysOf(out))
	}
	for _, m := range mock.methods {
		if m != http.MethodPost {
			t.Errorf("redirected request arrived as %s, want POST", m)
		}
	}
}

// A GraphQL error on one field must not throw away the rest of the data.
func TestHandleUnraidWidget_PartialDataStillRenders(t *testing.T) {
	srv := httptest.NewServer(&mockUnraid{t: t, apiKey: "k", partial: true})
	defer srv.Close()

	_, out := callUnraid(t, url.Values{"url": {srv.URL}, "api_key": {"k"},
		"show_system": {"false"}, "show_docker": {"false"}, "show_vms": {"false"}})
	if _, ok := out["array_error"]; ok {
		t.Errorf("array_error = %s, want the partial data used", out["array_error"])
	}
	disks := decode[[]struct{ Name string }](t, out["disks"])
	if len(disks) != 1 || disks[0].Name != "disk1" {
		t.Errorf("disks = %+v, want disk1 (empty slot dropped)", disks)
	}
}

func TestHandleUnraidWidget_OlderAPIFallback(t *testing.T) {
	srv := httptest.NewServer(&mockUnraid{t: t, apiKey: "k", oldAPI: true})
	defer srv.Close()

	_, out := callUnraid(t, url.Values{"url": {srv.URL}, "api_key": {"k"},
		"show_system": {"false"}, "show_docker": {"false"}, "show_vms": {"false"}})
	if _, ok := out["disks_error"]; ok {
		t.Fatalf("disks_error = %s, want the basic query used instead", out["disks_error"])
	}
	if disks := decode[[]struct{ Name string }](t, out["disks"]); len(disks) != 4 {
		t.Errorf("disks = %+v", disks)
	}
}

func TestHandleUnraidWidget_DockerDisabled(t *testing.T) {
	srv := httptest.NewServer(&mockUnraid{t: t, apiKey: "k", noDocker: true})
	defer srv.Close()

	_, out := callUnraid(t, url.Values{"url": {srv.URL}, "api_key": {"k"},
		"show_system": {"false"}, "show_array": {"false"}, "show_disks": {"false"}, "show_vms": {"false"}})
	if msg := decode[string](t, out["docker_error"]); msg != "docker not available on this server" {
		t.Errorf("docker_error = %q", msg)
	}
}

func TestParseUnraidSystem_UptimeFromBootTime(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	sys := internal.ParseUnraidSystem(map[string]interface{}{
		"info": map[string]interface{}{
			"os": map[string]interface{}{"hostname": "tower", "uptime": "2026-12-15T12:00:00Z"},
		},
	}, now)
	if sys.UptimeSeconds != 2*24*3600 {
		t.Errorf("uptime = %v, want two days", sys.UptimeSeconds)
	}
}

func keysOf(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func TestParseUnraidSystem_CPUBrandCleanup(t *testing.T) {
	for in, want := range map[string]string{
		"Gen Intel® Core™ i3-12100": "Intel® Core™ i3-12100",
		" AMD Ryzen 7 5700G ":       "AMD Ryzen 7 5700G",
		"Intel® Xeon® E-2236":       "Intel® Xeon® E-2236",
	} {
		sys := internal.ParseUnraidSystem(map[string]interface{}{
			"info": map[string]interface{}{"cpu": map[string]interface{}{"brand": in}},
		}, time.Now())
		if sys.CPUModel != want {
			t.Errorf("brand %q -> %q, want %q", in, sys.CPUModel, want)
		}
	}
}
