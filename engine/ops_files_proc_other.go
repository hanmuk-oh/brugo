//go:build !linux && !windows

package engine

import "time"

func statsProcess() (uint64, time.Duration) { return 0, 0 }
