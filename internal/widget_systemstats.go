package internal

import (
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// System stats: CPU and memory use of the machine Statis runs on, read from
// /proc, so Linux only.

type systemStatsResponse struct {
	CPU    cpuStats    `json:"cpu"`
	Memory memoryStats `json:"memory"`
}

type cpuStats struct {
	UsagePercent float64 `json:"usage_percent"`
}

type memoryStats struct {
	TotalBytes     uint64  `json:"total_bytes"`
	AvailableBytes uint64  `json:"available_bytes"`
	UsedBytes      uint64  `json:"used_bytes"`
	UsedPercent    float64 `json:"used_percent"`
}

func HandleSystemStats(w http.ResponseWriter, r *http.Request) {
	if runtime.GOOS != "linux" {
		http.Error(w, "system stats supported on linux only", http.StatusNotImplemented)
		return
	}

	cpuUsage, err := cpuUsagePercent()
	if err != nil {
		http.Error(w, "failed to read cpu usage", http.StatusInternalServerError)
		return
	}
	total, available, err := memoryTotals()
	if err != nil {
		http.Error(w, "failed to read memory stats", http.StatusInternalServerError)
		return
	}

	used := total - available
	WriteJSON(w, systemStatsResponse{
		CPU: cpuStats{UsagePercent: cpuUsage},
		Memory: memoryStats{
			TotalBytes:     total,
			AvailableBytes: available,
			UsedBytes:      used,
			UsedPercent:    percent(used, total),
		},
	})
}

// cpuUsagePercent samples /proc/stat twice, 200ms apart, and returns the
// share of that time the CPUs were busy.
func cpuUsagePercent() (float64, error) {
	busy1, total1, err := readCPUTimes()
	if err != nil {
		return 0, err
	}
	time.Sleep(200 * time.Millisecond)
	busy2, total2, err := readCPUTimes()
	if err != nil {
		return 0, err
	}
	return percent(busy2-busy1, total2-total1), nil
}

// readCPUTimes reads the aggregate "cpu" line of /proc/stat: total jiffies,
// and the busy part (everything except idle and iowait).
func readCPUTimes() (busy, total uint64, err error) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, err
	}
	firstLine, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(firstLine)
	if len(fields) < 5 {
		return 0, 0, fmt.Errorf("unexpected /proc/stat format")
	}

	var idle uint64
	for i, field := range fields[1:] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return 0, 0, err
		}
		total += value
		if i == 3 || i == 4 { // idle, iowait
			idle += value
		}
	}
	return total - idle, total, nil
}

// memoryTotals returns MemTotal and MemAvailable from /proc/meminfo, in bytes.
func memoryTotals() (total, available uint64, err error) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		kb, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total = kb * 1024
		case "MemAvailable:":
			available = kb * 1024
		}
	}
	if total == 0 || available == 0 {
		return 0, 0, fmt.Errorf("MemTotal or MemAvailable missing from /proc/meminfo")
	}
	return total, available, nil
}

// percent returns part/whole as a percentage, or 0 when whole is 0.
func percent(part, whole uint64) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole) * 100
}
