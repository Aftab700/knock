//go:build !linux

package main

import "time"

type machineCapacity struct {
	descriptors int
	memoryMiB   int
}

func readMachineCapacity() machineCapacity {
	return machineCapacity{descriptors: 256}
}

func (machineCapacity) memoryPressure() bool { return false }

func processCPUTime() time.Duration { return 0 }
