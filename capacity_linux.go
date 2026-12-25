package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type memoryCgroup struct {
	directory string
	limit     uint64
}

type machineCapacity struct {
	descriptors int
	memoryMiB   int
	hostMemory  uint64
	cgroups     []memoryCgroup
}

func readMachineCapacity() machineCapacity {
	total, _ := hostMemory()
	resources := machineCapacity{descriptors: 512, hostMemory: total}
	var files syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &files) == nil {
		resources.descriptors = int(min(files.Cur, 1<<20))
	}
	const root = "/sys/fs/cgroup"
	processGroup, _ := os.ReadFile("/proc/self/cgroup")
	for _, line := range strings.Split(string(processGroup), "\n") {
		path, ok := strings.CutPrefix(line, "0::/")
		if !ok {
			continue
		}
		// Clean relative to the cgroup root so the path cannot escape it.
		directory := filepath.Join(root, filepath.Clean("/"+path))
		for {
			if limit := readMemoryCounter(directory, "memory.max"); limit > 0 {
				resources.cgroups = append(resources.cgroups, memoryCgroup{directory, limit})
				if total == 0 || limit < total {
					total = limit
				}
			}
			if directory == root {
				break
			}
			directory = filepath.Dir(directory)
		}
		break
	}
	// Work in MiB before converting to int so large hosts on 32-bit systems
	// still get a useful ceiling.
	resources.memoryMiB = int(min(total/(1<<20), 1<<20))
	return resources
}

func hostMemory() (total, available uint64) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		name, rest, _ := strings.Cut(line, ":")
		if name != "MemTotal" && name != "MemAvailable" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 1 {
			continue
		}
		value, _ := strconv.ParseUint(fields[0], 10, 64)
		if name == "MemTotal" {
			total = value * 1024
		} else {
			available = value * 1024
		}
	}
	return total, available
}

func readMemoryCounter(directory, name string) uint64 {
	data, err := os.ReadFile(filepath.Join(directory, name))
	if err != nil {
		return 0
	}
	value, _ := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	return value
}

func (m machineCapacity) memoryPressure() bool {
	if total, available := hostMemory(); total > 0 && available < m.hostMemory/20 {
		return true
	}
	for _, group := range m.cgroups {
		if readMemoryCounter(group.directory, "memory.current") >= group.limit-group.limit/10 {
			return true
		}
	}
	return false
}

func processCPUTime() time.Duration {
	var usage syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &usage) != nil {
		return 0
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}
