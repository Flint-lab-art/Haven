package host

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Metrics struct {
	SampledAt   int64     `json:"sampled_at"`
	CPUPercent  float64   `json:"cpu_percent"`
	CPUCount    int       `json:"cpu_count"`
	Memory      Memory    `json:"memory"`
	DiskRoot    Disk      `json:"disk_root"`
	LoadAverage []float64 `json:"load_average"`
	Uptime      int64     `json:"uptime_seconds"`
}

type Memory struct {
	TotalBytes     uint64  `json:"total_bytes"`
	UsedBytes      uint64  `json:"used_bytes"`
	AvailableBytes uint64  `json:"available_bytes"`
	Percent        float64 `json:"percent"`
}

type Disk struct {
	TotalBytes uint64  `json:"total_bytes"`
	UsedBytes  uint64  `json:"used_bytes"`
	FreeBytes  uint64  `json:"free_bytes"`
	Percent    float64 `json:"percent"`
}

type Sampler struct {
	lastTotal uint64
	lastIdle  uint64
}

func (s *Sampler) Read() (Metrics, error) {
	now := time.Now()
	metrics := Metrics{SampledAt: now.Unix(), CPUCount: runtime.NumCPU()}
	total, idle, err := cpuCounters()
	if err != nil {
		return metrics, err
	}
	if s.lastTotal != 0 && total > s.lastTotal {
		busy := (total - s.lastTotal) - (idle - s.lastIdle)
		metrics.CPUPercent = float64(busy) * 100 / float64(total-s.lastTotal)
	}
	s.lastTotal, s.lastIdle = total, idle
	metrics.Memory, err = readMemory()
	if err != nil {
		return metrics, err
	}
	metrics.DiskRoot, err = readDisk("/")
	if err != nil {
		return metrics, err
	}
	metrics.LoadAverage = readLoadAverage()
	metrics.Uptime = readUptime()
	return metrics, nil
}

func cpuCounters() (total, idle uint64, err error) {
	file, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		return 0, 0, scanner.Err()
	}
	fields := strings.Fields(scanner.Text())
	for i, field := range fields[1:] {
		value, parseErr := strconv.ParseUint(field, 10, 64)
		if parseErr != nil {
			continue
		}
		total += value
		if i == 3 || i == 4 {
			idle += value
		}
	}
	return total, idle, nil
}

func readMemory() (Memory, error) {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return Memory{}, err
	}
	defer file.Close()
	values := make(map[string]uint64)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		value, parseErr := strconv.ParseUint(fields[1], 10, 64)
		if parseErr == nil {
			values[strings.TrimSuffix(fields[0], ":")] = value * 1024
		}
	}
	if err := scanner.Err(); err != nil {
		return Memory{}, err
	}
	total := values["MemTotal"]
	available := values["MemAvailable"]
	used := total - available
	percent := 0.0
	if total > 0 {
		percent = float64(used) * 100 / float64(total)
	}
	return Memory{TotalBytes: total, UsedBytes: used, AvailableBytes: available, Percent: percent}, nil
}

func readDisk(path string) (Disk, error) {
	var stats syscall.Statfs_t
	if err := syscall.Statfs(path, &stats); err != nil {
		return Disk{}, err
	}
	total := stats.Blocks * uint64(stats.Bsize)
	free := stats.Bavail * uint64(stats.Bsize)
	used := total - stats.Bfree*uint64(stats.Bsize)
	percent := 0.0
	if total > 0 {
		percent = float64(used) * 100 / float64(total)
	}
	return Disk{TotalBytes: total, UsedBytes: used, FreeBytes: free, Percent: percent}, nil
}

func readLoadAverage() []float64 {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return nil
	}
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return nil
	}
	values := make([]float64, 3)
	for i := range values {
		values[i], _ = strconv.ParseFloat(fields[i], 64)
	}
	return values
}

func readUptime() int64 {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0
	}
	seconds, _ := strconv.ParseFloat(fields[0], 64)
	return int64(seconds)
}
