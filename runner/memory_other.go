//go:build !linux && !windows

package runner

import "time"

// ResidentMemory is not measured on this system.
func ResidentMemory() uint64 { return 0 }

// CPUTime is not measured on this system.
func CPUTime() time.Duration { return 0 }
