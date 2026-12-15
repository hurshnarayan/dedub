//go:build !darwin

package engine

import "runtime/debug"

func memoryPressureLevel() int {
	return 0
}

func releaseRuntimeMemoryToOS() {
	debug.FreeOSMemory()
}
