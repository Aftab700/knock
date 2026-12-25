package main

import (
	"runtime"
	"sync"
	"time"

	"github.com/Aftab700/knock/internal/netlimit"
)

type serverCapacity struct {
	callbackTCP, dashboardTCP, smtpTCP, dnsTCP *netlimit.Limit
	dnsUDP, siteFiles, dashboardAPI            *netlimit.Limit
	pressure                                   func() bool
}

func planServerCapacity(captureCeiling, processors int, resources machineCapacity) serverCapacity {
	scale := 1 + (min(32, processors)-1)/4
	apiMax := 8 * min(4, scale)
	pressure := newCapacityMonitor(resources)
	// Share the socket/file budget across listeners and account for the
	// PostgreSQL pool, listener sockets, logs and transient opens separately.
	fileBudget := max(0, resources.descriptors-max(128, captureCeiling+apiMax+32))
	// Budget about one MiB per weighted admission slot when RAM is known.
	memoryBudget := resources.memoryMiB
	const fileWeight = 256 + 64 + 128 + 128 + 3*32
	const memoryWeight = fileWeight + 128
	ceiling := func(base int, needsFile bool) int {
		limit := base * scale
		if needsFile {
			limit = min(limit, fileBudget*base/fileWeight)
		}
		if memoryBudget > 0 {
			limit = min(limit, memoryBudget*base/memoryWeight)
		}
		return max(1, limit)
	}
	adaptive := func(base, maximum int) *netlimit.Limit {
		return netlimit.NewAdaptive(max(1, min(base, maximum)/2), maximum, pressure)
	}
	apiMax = min(apiMax, ceiling(8, false))
	return serverCapacity{
		callbackTCP: adaptive(256, ceiling(256, true)), dashboardTCP: adaptive(64, ceiling(64, true)),
		smtpTCP: adaptive(128, ceiling(128, true)), dnsTCP: adaptive(128, ceiling(128, true)),
		dnsUDP: adaptive(128, ceiling(128, false)), siteFiles: adaptive(32, ceiling(32, true)),
		dashboardAPI: adaptive(8, apiMax),
		pressure:     pressure,
	}
}

// Share a resource sample across all admission limits. It is refreshed only
// when traffic reaches a limit's next adjustment window.
func newCapacityMonitor(resources machineCapacity) func() bool {
	var mu sync.Mutex
	var sampled time.Time
	var previousCPU time.Duration
	var pressured bool
	return func() bool {
		mu.Lock()
		defer mu.Unlock()

		now := time.Now()
		elapsed := now.Sub(sampled)
		if elapsed < time.Second {
			return pressured
		}
		cpu := processCPUTime()
		busy := !sampled.IsZero() && float64(cpu-previousCPU) >=
			0.9*float64(elapsed)*float64(runtime.GOMAXPROCS(0))
		pressured = busy || resources.memoryPressure()
		previousCPU = cpu
		sampled = now
		return pressured
	}
}
