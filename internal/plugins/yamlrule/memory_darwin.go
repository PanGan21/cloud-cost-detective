package yamlrule

/*
#include <libproc.h>
#include <sys/resource.h>

// footprint returns the physical footprint of a process: its resident memory and its compressed memory.
static long long footprint(int pid) {
	struct rusage_info_v2 ri;
	if (proc_pid_rusage(pid, RUSAGE_INFO_V2, (rusage_info_t *)&ri) != 0) {
		return -1;
	}
	return (long long)ri.ri_phys_footprint;
}
*/
import "C"

import "fmt"

// residentBytes returns the physical footprint of a process. macOS does not apply RLIMIT_AS, so the host reads the
// memory of the process.
func residentBytes(pid int) (int64, error) {
	n := int64(C.footprint(C.int(pid)))
	if n < 0 {
		return 0, fmt.Errorf("read the memory of the process %d", pid)
	}
	return n, nil
}
