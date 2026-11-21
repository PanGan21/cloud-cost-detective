//go:build !unix

package program

import "os/exec"

// newGroup does nothing on Windows. The processes that a program starts can stay after the stop (section 5.11.6).
func newGroup(*exec.Cmd) {}

func killGroup(*exec.Cmd) {}
