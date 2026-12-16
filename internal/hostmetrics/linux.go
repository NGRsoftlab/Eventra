//go:build linux

package hostmetrics

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const clockTicks = 100.0

var diskProbePath = "/"

func (c *Collector) fill(s *Snapshot, now time.Time) {
	c.readCPU(s)
	readMemory(s)
	readLoad(s)
	readUptime(s)
	readRelease(s)
	readDisk(s)
	c.readProcess(s, now)
}

func (c *Collector) readCPU(s *Snapshot) {
	sample, ok := readCPUSample()
	if !ok {
		s.Partial = true
		return
	}
	previous := c.prevCPU
	c.prevCPU = sample
	if !previous.taken {
		return
	}
	total := sample.total - previous.total
	if total <= 0 {
		return
	}
	idle := sample.idle - previous.idle
	s.CPUPercent = percent(total-idle, total)
	s.CPUUserPercent = percent(sample.user-previous.user, total)
	s.CPUSystemPercent = percent(sample.system-previous.system, total)
	s.CPUIOWaitPercent = percent(sample.iowait-previous.iowait, total)
	s.CPUStealPercent = percent(sample.steal-previous.steal, total)
}

func readCPUSample() (cpuSample, bool) {
	file, err := os.Open("/proc/stat")
	if err != nil {
		return cpuSample{}, false
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 5 || fields[0] != "cpu" {
			continue
		}
		sample := cpuSample{taken: true}
		for index, raw := range fields[1:] {
			value, err := strconv.ParseFloat(raw, 64)
			if err != nil {
				continue
			}
			sample.total += value
			switch index {
			case 0:
				sample.user = value
			case 1:
				sample.user += value
			case 2:
				sample.system = value
			case 3:
				sample.idle = value
			case 4:
				sample.iowait = value
				sample.idle += value
			case 7:
				sample.steal = value
			}
		}
		return sample, true
	}
	return cpuSample{}, false
}

func readMemory(s *Snapshot) {
	values, ok := readKeyValues("/proc/meminfo")
	if !ok {
		s.Partial = true
		return
	}
	s.MemTotalBytes = values["MemTotal"]
	s.MemAvailableBytes = values["MemAvailable"]
	s.MemCachedBytes = values["Cached"] + values["Buffers"]
	if s.MemAvailableBytes == 0 {
		s.MemAvailableBytes = values["MemFree"] + s.MemCachedBytes
	}
	if s.MemTotalBytes >= s.MemAvailableBytes {
		s.MemUsedBytes = s.MemTotalBytes - s.MemAvailableBytes
	}
	s.SwapTotalBytes = values["SwapTotal"]
	if s.SwapTotalBytes >= values["SwapFree"] {
		s.SwapUsedBytes = s.SwapTotalBytes - values["SwapFree"]
	}
}

func readKeyValues(path string) (map[string]uint64, bool) {
	file, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = file.Close() }()

	values := map[string]uint64{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		key, rest, found := strings.Cut(scanner.Text(), ":")
		if !found {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		amount, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		if len(fields) > 1 && strings.EqualFold(fields[1], "kB") {
			amount *= 1024
		}
		values[key] = amount
	}
	return values, len(values) > 0
}

func readLoad(s *Snapshot) {
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 3 {
		return
	}
	s.Load1, _ = strconv.ParseFloat(fields[0], 64)
	s.Load5, _ = strconv.ParseFloat(fields[1], 64)
	s.Load15, _ = strconv.ParseFloat(fields[2], 64)
}

func readUptime(s *Snapshot) {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return
	}
	s.UptimeSeconds, _ = strconv.ParseFloat(fields[0], 64)
}

func readRelease(s *Snapshot) {
	if raw, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		s.Kernel = strings.TrimSpace(string(raw))
	}
	file, err := os.Open("/etc/os-release")
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		key, value, found := strings.Cut(scanner.Text(), "=")
		if !found || key != "PRETTY_NAME" {
			continue
		}
		s.Distribution = strings.Trim(strings.TrimSpace(value), `"`)
		return
	}
}

func readDisk(s *Snapshot) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(diskProbePath, &stat); err != nil {
		return
	}
	size := uint64(stat.Bsize)
	s.DiskPath = diskProbePath
	s.DiskTotalBytes = stat.Blocks * size
	s.DiskFreeBytes = stat.Bavail * size
}

func (c *Collector) readProcess(s *Snapshot, now time.Time) {
	if raw, err := os.ReadFile("/proc/self/statm"); err == nil {
		fields := strings.Fields(string(raw))
		if len(fields) > 1 {
			if pages, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
				s.Process.RSSBytes = pages * uint64(os.Getpagesize())
			}
		}
	}

	raw, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return
	}
	_, rest, found := strings.Cut(string(raw), ") ")
	if !found {
		return
	}
	fields := strings.Fields(rest)
	if len(fields) < 18 {
		return
	}
	if threads, err := strconv.Atoi(fields[17]); err == nil {
		s.Process.Threads = threads
	}
	utime, errUser := strconv.ParseFloat(fields[11], 64)
	stime, errSystem := strconv.ParseFloat(fields[12], 64)
	if errUser != nil || errSystem != nil {
		return
	}
	sample := procSample{taken: true, at: now, seconds: (utime + stime) / clockTicks}
	previous := c.prevProc
	c.prevProc = sample
	if !previous.taken {
		return
	}
	elapsed := sample.at.Sub(previous.at).Seconds()
	if elapsed <= 0 {
		return
	}
	used := (sample.seconds - previous.seconds) / elapsed * 100
	if used < 0 {
		used = 0
	}
	s.Process.CPUPercent = used
}
