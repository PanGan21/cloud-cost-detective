package yamlrule

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// residentBytes returns the resident memory of a process: the second field of /proc/<pid>/statm, in pages.
func residentBytes(pid int) (int64, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/statm", pid))
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(b))
	if len(fields) < 2 {
		return 0, fmt.Errorf("read the memory of the process %d: the statm file has an unknown form", pid)
	}
	pages, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("read the memory of the process %d: %w", pid, err)
	}
	return pages * int64(os.Getpagesize()), nil
}
