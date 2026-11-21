//go:build !linux && !darwin

package yamlrule

import "errors"

// residentBytes is not available on this system. The rule process then has only the memory limit of DuckDB and the
// time limit (section 5.11.4).
func residentBytes(int) (int64, error) {
	return 0, errors.New("the memory of a process cannot be read on this system")
}
