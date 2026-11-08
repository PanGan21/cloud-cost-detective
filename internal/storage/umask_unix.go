//go:build unix

package storage

import "syscall"

// privateUmask makes the files that the process creates private. DuckDB creates the write-ahead log again after
// each checkpoint, so a change of the permission after the open is not sufficient (section 5.2).
func privateUmask() {
	old := syscall.Umask(0o077)
	syscall.Umask(old | 0o077)
}
