//go:build windows

package storage

// privateUmask does nothing, because Windows has no umask.
func privateUmask() {}
