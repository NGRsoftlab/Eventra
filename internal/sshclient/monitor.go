package sshclient

import (
	"bufio"
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	monitorMinInterval = time.Second
	monitorCommand     = "exec sh -s"
)

const monitorScript = `p=$PPID
echo '#host'; hostname 2>/dev/null || cat /proc/sys/kernel/hostname 2>/dev/null
echo '#user'; id -un 2>/dev/null
echo '#who'; who 2>/dev/null
echo '#uptime'; cat /proc/uptime 2>/dev/null
echo '#loadavg'; cat /proc/loadavg 2>/dev/null
echo '#cpu'; head -n 1 /proc/stat 2>/dev/null
echo '#mem'; cat /proc/meminfo 2>/dev/null
echo '#net'; cat /proc/net/dev 2>/dev/null
echo '#df'
t=; command -v timeout >/dev/null 2>&1 && t="timeout 3"
$t df -kPl 2>/dev/null || $t df -kP 2>/dev/null
echo '#cwd'
cat /proc/[0-9]*/stat 2>/dev/null | awk -v p="$p" '{ pid = $1; line = $0; sub(/^.*\) /, "", line); split(line, f, " "); if (f[2] == p && f[5] != 0) print pid, f[6] }' | while read -r pid fg; do
  readlink "/proc/$fg/cwd" 2>/dev/null || readlink "/proc/$pid/cwd" 2>/dev/null
done
echo '#end'
`

var skippedInterfacePrefixes = []string{"lo", "veth", "docker", "br-", "virbr", "cni", "flannel", "cali", "vxlan"}

var skippedFilesystems = map[string]bool{
	"tmpfs": true, "devtmpfs": true, "udev": true, "overlay": true, "shm": true, "none": true, "efivarfs": true,
}

var skippedMountPrefixes = []string{"/dev", "/run", "/sys", "/proc", "/snap", "/etc"}

type DiskUsage struct {
	Mount   string  `json:"mount"`
	Total   int64   `json:"total"`
	Used    int64   `json:"used"`
	Percent float64 `json:"percent"`
}

type Monitor struct {
	Supported     bool        `json:"supported"`
	Hostname      string      `json:"hostname"`
	Username      string      `json:"username"`
	Logins        int         `json:"logins"`
	UptimeSeconds int64       `json:"uptime_seconds"`
	Load          []float64   `json:"load"`
	CPUPercent    *float64    `json:"cpu_percent"`
	MemoryTotal   int64       `json:"memory_total"`
	MemoryUsed    int64       `json:"memory_used"`
	SwapTotal     int64       `json:"swap_total"`
	SwapUsed      int64       `json:"swap_used"`
	RxRate        *float64    `json:"rx_bytes_per_second"`
	TxRate        *float64    `json:"tx_bytes_per_second"`
	Disks         []DiskUsage `json:"disks"`
	Cwd           string      `json:"cwd"`
	SampledAt     time.Time   `json:"sampled_at"`
}

type monitorSample struct {
	at       time.Time
	cpuTotal uint64
	cpuIdle  uint64
	hasCPU   bool
	rx       uint64
	tx       uint64
	hasNet   bool
}

func (s *Session) Monitor(ctx context.Context) (Monitor, error) {
	s.monitorMu.Lock()
	defer s.monitorMu.Unlock()
	if s.isClosed() {
		return Monitor{}, ErrSessionClosed
	}
	now := time.Now().UTC()
	if s.monitorLast != nil && now.Sub(s.monitorLast.SampledAt) < monitorMinInterval {
		return *s.monitorLast, nil
	}

	result, err := (&Connection{Client: s.client}).Exec(ctx, CommandRequest{Command: monitorCommand, Stdin: monitorScript})
	if err != nil {
		if s.isClosed() {
			return Monitor{}, ErrSessionClosed
		}
		return Monitor{}, err
	}
	if !strings.Contains(result.Stdout, "#end") {
		return Monitor{}, errors.New("monitoring probe produced no output: " + strings.TrimSpace(result.Stderr))
	}

	monitor, sample := parseMonitor(result.Stdout, now)
	applyRates(&monitor, s.monitorPrev, sample)
	s.monitorPrev = &sample
	s.monitorLast = &monitor
	return monitor, nil
}

func applyRates(monitor *Monitor, prev *monitorSample, cur monitorSample) {
	if prev == nil {
		return
	}
	if cur.hasCPU && prev.hasCPU && cur.cpuTotal > prev.cpuTotal {
		total := float64(cur.cpuTotal - prev.cpuTotal)
		idle := float64(0)
		if cur.cpuIdle > prev.cpuIdle {
			idle = float64(cur.cpuIdle - prev.cpuIdle)
		}
		percent := clampPercent(100 * (1 - idle/total))
		monitor.CPUPercent = &percent
	}
	elapsed := cur.at.Sub(prev.at).Seconds()
	if cur.hasNet && prev.hasNet && elapsed > 0 && cur.rx >= prev.rx && cur.tx >= prev.tx {
		rx := float64(cur.rx-prev.rx) / elapsed
		tx := float64(cur.tx-prev.tx) / elapsed
		monitor.RxRate = &rx
		monitor.TxRate = &tx
	}
}

func clampPercent(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

func parseMonitor(output string, at time.Time) (Monitor, monitorSample) {
	sections := splitSections(output)
	monitor := Monitor{SampledAt: at, Load: []float64{}, Disks: []DiskUsage{}}
	sample := monitorSample{at: at}

	monitor.Hostname = firstLine(sections["host"])
	monitor.Username = firstLine(sections["user"])
	for _, line := range sections["who"] {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == monitor.Username {
			monitor.Logins++
		}
	}
	if fields := strings.Fields(firstLine(sections["uptime"])); len(fields) > 0 {
		if seconds, err := strconv.ParseFloat(fields[0], 64); err == nil {
			monitor.UptimeSeconds = int64(seconds)
		}
	}
	if fields := strings.Fields(firstLine(sections["loadavg"])); len(fields) >= 3 {
		for _, field := range fields[:3] {
			if value, err := strconv.ParseFloat(field, 64); err == nil {
				monitor.Load = append(monitor.Load, value)
			}
		}
	}

	sample.cpuTotal, sample.cpuIdle, sample.hasCPU = parseCPU(firstLine(sections["cpu"]))
	monitor.MemoryTotal, monitor.MemoryUsed, monitor.SwapTotal, monitor.SwapUsed = parseMemory(sections["mem"])
	sample.rx, sample.tx, sample.hasNet = parseNetwork(sections["net"])
	monitor.Disks = parseDisks(sections["df"])
	monitor.Cwd = firstLine(sections["cwd"])
	monitor.Supported = sample.hasCPU && monitor.MemoryTotal > 0
	return monitor, sample
}

func splitSections(output string) map[string][]string {
	sections := map[string][]string{}
	current := ""
	scanner := bufio.NewScanner(strings.NewReader(output))
	scanner.Buffer(make([]byte, 64<<10), MaxCommandOutputBytes)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if strings.HasPrefix(line, "#") && !strings.Contains(line, " ") {
			current = strings.TrimPrefix(line, "#")
			sections[current] = sections[current][:0:0]
			continue
		}
		if current == "" || strings.TrimSpace(line) == "" {
			continue
		}
		sections[current] = append(sections[current], line)
	}
	return sections
}

func firstLine(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSpace(lines[0])
}

func parseCPU(line string) (uint64, uint64, bool) {
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	var total, idle uint64
	for index, field := range fields[1:] {
		if index >= 8 {
			break
		}
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		total += value
		if index == 3 || index == 4 {
			idle += value
		}
	}
	return total, idle, true
}

func parseMemory(lines []string) (int64, int64, int64, int64) {
	values := map[string]int64{}
	for _, line := range lines {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		value, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			continue
		}
		values[strings.TrimSpace(name)] = value << 10
	}
	total := values["MemTotal"]
	available, ok := values["MemAvailable"]
	if !ok {
		available = values["MemFree"] + values["Buffers"] + values["Cached"]
	}
	used := max(total-available, 0)
	swapUsed := max(values["SwapTotal"]-values["SwapFree"], 0)
	return total, used, values["SwapTotal"], swapUsed
}

func parseNetwork(lines []string) (uint64, uint64, bool) {
	var rx, tx uint64
	found := false
	for _, line := range lines {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if skippedInterface(name) {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 9 {
			continue
		}
		received, errRx := strconv.ParseUint(fields[0], 10, 64)
		sent, errTx := strconv.ParseUint(fields[8], 10, 64)
		if errRx != nil || errTx != nil {
			continue
		}
		rx += received
		tx += sent
		found = true
	}
	return rx, tx, found
}

func skippedInterface(name string) bool {
	for _, prefix := range skippedInterfacePrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func parseDisks(lines []string) []DiskUsage {
	seen := map[string]bool{}
	disks := []DiskUsage{}
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[0] == "Filesystem" {
			continue
		}
		source := fields[0]
		mount := strings.Join(fields[5:], " ")
		if seen[mount] || skippedFilesystems[source] || strings.HasPrefix(source, "/dev/loop") || skippedMount(mount) {
			continue
		}
		total, errTotal := strconv.ParseInt(fields[1], 10, 64)
		used, errUsed := strconv.ParseInt(fields[2], 10, 64)
		available, errAvailable := strconv.ParseInt(fields[3], 10, 64)
		if errTotal != nil || errUsed != nil || errAvailable != nil || total == 0 {
			continue
		}
		seen[mount] = true
		percent := 0.0
		if used+available > 0 {
			percent = clampPercent(100 * float64(used) / float64(used+available))
		}
		disks = append(disks, DiskUsage{Mount: mount, Total: total << 10, Used: used << 10, Percent: percent})
	}
	sort.SliceStable(disks, func(i, j int) bool {
		if disks[i].Mount == "/" || disks[j].Mount == "/" {
			return disks[i].Mount == "/"
		}
		return disks[i].Mount < disks[j].Mount
	})
	return disks
}

func skippedMount(mount string) bool {
	for _, prefix := range skippedMountPrefixes {
		if mount == prefix || strings.HasPrefix(mount, prefix+"/") {
			return true
		}
	}
	return false
}
