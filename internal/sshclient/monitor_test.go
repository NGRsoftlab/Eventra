package sshclient

import (
	"math"
	"testing"
	"time"
)

const monitorFixture = `#host
test-host01
#user
testuser
#who
testuser  pts/0        2026-09-16 09:12 (10.0.0.4)
testuser  pts/1        2026-09-16 09:40 (10.0.0.4)
root     tty1         2026-09-10 08:00
#uptime
604812.33 2400000.10
#loadavg
0.52 0.61 0.70 2/613 90211
#cpu
cpu  1000 0 500 8000 500 0 0 0 0 0
#mem
MemTotal:       32901000 kB
MemFree:         1000000 kB
MemAvailable:   24000000 kB
Buffers:          100000 kB
Cached:          2000000 kB
SwapTotal:       2097148 kB
SwapFree:        1048574 kB
#net
Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 99999999     100    0    0    0     0          0         0 99999999     100    0    0    0     0       0          0
  eth0: 1000000     200    0    0    0     0          0         0  500000     150    0    0    0     0       0          0
veth12ab: 7777777    10    0    0    0     0          0         0 7777777     10    0    0    0     0       0          0
#df
Filesystem     1024-blocks      Used Available Capacity Mounted on
udev              16000000         0  16000000       0% /dev
tmpfs              3200000      2000   3198000       1% /run
/dev/sda2        100000000  34000000  66000000      34% /
/dev/sda1          1000000     50000    950000       5% /boot
/dev/sdb1        500000000   5000000 495000000       1% /mnt/hdd 1
/dev/loop3           64000     64000         0     100% /snap/core/1
overlay          100000000  34000000  66000000      34% /var/lib/docker/overlay2/abc/merged
/dev/sda2        100000000  34000000  66000000      34% /
#cwd
/var/log/nginx
#end
`

func TestParseMonitorReadsProcSections(t *testing.T) {
	at := time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC)
	monitor, sample := parseMonitor(monitorFixture, at)

	if !monitor.Supported {
		t.Fatal("monitor is not marked as supported")
	}
	if monitor.Hostname != "test-host01" || monitor.Username != "testuser" {
		t.Fatalf("host/user = %q/%q", monitor.Hostname, monitor.Username)
	}
	if monitor.Logins != 2 {
		t.Fatalf("logins = %d, want 2", monitor.Logins)
	}
	if monitor.UptimeSeconds != 604812 {
		t.Fatalf("uptime = %d", monitor.UptimeSeconds)
	}
	if len(monitor.Load) != 3 || monitor.Load[0] != 0.52 {
		t.Fatalf("load = %v", monitor.Load)
	}
	if monitor.MemoryTotal != 32901000<<10 || monitor.MemoryUsed != (32901000-24000000)<<10 {
		t.Fatalf("memory = %d/%d", monitor.MemoryUsed, monitor.MemoryTotal)
	}
	if monitor.SwapUsed != (2097148-1048574)<<10 {
		t.Fatalf("swap used = %d", monitor.SwapUsed)
	}
	if monitor.Cwd != "/var/log/nginx" {
		t.Fatalf("cwd = %q", monitor.Cwd)
	}
	if monitor.CPUPercent != nil || monitor.RxRate != nil {
		t.Fatal("a single sample must not report rates")
	}
	if !sample.hasCPU || sample.cpuTotal != 10000 || sample.cpuIdle != 8500 {
		t.Fatalf("cpu sample = %+v", sample)
	}
	if !sample.hasNet || sample.rx != 1000000 || sample.tx != 500000 {
		t.Fatalf("net sample skipped loopback/veth incorrectly: %+v", sample)
	}

	mounts := make([]string, 0, len(monitor.Disks))
	for _, disk := range monitor.Disks {
		mounts = append(mounts, disk.Mount)
	}
	want := []string{"/", "/boot", "/mnt/hdd 1"}
	if len(mounts) != len(want) {
		t.Fatalf("mounts = %q, want %q", mounts, want)
	}
	for index := range want {
		if mounts[index] != want[index] {
			t.Fatalf("mounts = %q, want %q", mounts, want)
		}
	}
	if monitor.Disks[0].Percent != 34 || monitor.Disks[0].Total != 100000000<<10 {
		t.Fatalf("root disk = %+v", monitor.Disks[0])
	}
}

func TestApplyRatesUsesDeltasBetweenSamples(t *testing.T) {
	start := time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC)
	prev := monitorSample{at: start, cpuTotal: 10000, cpuIdle: 8500, hasCPU: true, rx: 1000, tx: 2000, hasNet: true}
	cur := monitorSample{at: start.Add(2 * time.Second), cpuTotal: 10200, cpuIdle: 8650, hasCPU: true, rx: 5000, tx: 2400, hasNet: true}

	var monitor Monitor
	applyRates(&monitor, &prev, cur)

	if monitor.CPUPercent == nil || math.Abs(*monitor.CPUPercent-25) > 1e-9 {
		t.Fatalf("cpu = %v, want 25", monitor.CPUPercent)
	}
	if monitor.RxRate == nil || *monitor.RxRate != 2000 || monitor.TxRate == nil || *monitor.TxRate != 200 {
		t.Fatalf("rates = %v/%v", monitor.RxRate, monitor.TxRate)
	}
}

func TestApplyRatesIgnoresCounterReset(t *testing.T) {
	start := time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC)
	prev := monitorSample{at: start, cpuTotal: 10000, hasCPU: true, rx: 9000, tx: 9000, hasNet: true}
	cur := monitorSample{at: start.Add(time.Second), cpuTotal: 500, hasCPU: true, rx: 100, tx: 100, hasNet: true}

	var monitor Monitor
	applyRates(&monitor, &prev, cur)

	if monitor.CPUPercent != nil || monitor.RxRate != nil || monitor.TxRate != nil {
		t.Fatalf("reset counters produced rates: %+v", monitor)
	}
}

func TestParseMonitorWithoutProcIsUnsupported(t *testing.T) {
	monitor, _ := parseMonitor("#host\nmac-mini\n#user\nbob\n#cpu\n#mem\n#net\n#df\n#cwd\n#end\n", time.Now())
	if monitor.Supported {
		t.Fatal("host without /proc is reported as supported")
	}
	if monitor.Hostname != "mac-mini" {
		t.Fatalf("hostname = %q", monitor.Hostname)
	}
}
