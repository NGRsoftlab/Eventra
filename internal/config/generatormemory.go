package config

import (
	"os"
	"strconv"
	"strings"
)

const (
	cgroupV2MemoryMax   = "/sys/fs/cgroup/memory.max"
	cgroupV1MemoryLimit = "/sys/fs/cgroup/memory/memory.limit_in_bytes"

	containerMemoryReservePercent = 20
)

type GeneratorMemory struct {
	ContainerLimit int64
	MemoryLimit    int64
	GCPercent      int
	Reason         string
}

func PlanGeneratorMemory(gcPercent int, gcExplicit bool, envMemoryLimit string, containerLimit int64) GeneratorMemory {
	plan := GeneratorMemory{ContainerLimit: containerLimit}
	switch {
	case strings.TrimSpace(envMemoryLimit) != "":
		plan.GCPercent = gcPercent
		plan.Reason = "GOMEMLIMIT is set explicitly, leaving the runtime limit to it"
	case containerLimit > 0:
		plan.MemoryLimit = containerLimit * int64(100-containerMemoryReservePercent) / 100
		plan.GCPercent = gcPercent
		plan.Reason = "derived a memory limit from the container cgroup"
	case gcExplicit:
		plan.GCPercent = gcPercent
		plan.Reason = "go gc was requested explicitly without a memory ceiling"
	default:
		plan.Reason = "no memory ceiling is known, keeping the Go default gc target"
	}
	return plan
}

func ContainerMemoryLimit() int64 {
	if raw, err := os.ReadFile(cgroupV2MemoryMax); err == nil {
		if limit := parseCgroupMemoryLimit(string(raw), true); limit > 0 {
			return limit
		}
	}
	if raw, err := os.ReadFile(cgroupV1MemoryLimit); err == nil {
		if limit := parseCgroupMemoryLimit(string(raw), false); limit > 0 {
			return limit
		}
	}
	return 0
}

func parseCgroupMemoryLimit(raw string, cgroupV2 bool) int64 {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0
	}
	if strings.EqualFold(value, "max") {
		return 0
	}
	limit, err := strconv.ParseInt(value, 10, 64)
	if err != nil || limit <= 0 {
		return 0
	}
	if !cgroupV2 && limit > 1<<60 {
		return 0
	}
	return limit
}
