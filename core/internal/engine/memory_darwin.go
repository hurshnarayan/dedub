//go:build darwin

package engine

/*
#include <sys/types.h>
#include <sys/sysctl.h>

static int dedubMemoryPressureLevel(void) {
	int level = 0;
	size_t size = sizeof(level);
	if (sysctlbyname("kern.memorystatus_vm_pressure_level", &level, &size, NULL, 0) != 0) {
		return 0;
	}
	return level;
}
*/
import "C"

import "runtime/debug"

// memoryPressureLevel returns macOS VM pressure level:
// 1 = normal, 2 = warn, 4 = critical, 0 = unknown.
func memoryPressureLevel() int {
	return int(C.dedubMemoryPressureLevel())
}

func releaseRuntimeMemoryToOS() {
	debug.FreeOSMemory()
}
