//go:build unix

package program

import (
	"os/exec"
	"syscall"
)

// newGroup starts the program in a new process group, so that killGroup can stop the processes that it starts.
func newGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killGroup kills each process of the process group of the program. A process that left the group with setsid or
// setpgid stays (section 5.11.6).
func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		// ESRCH means that no process of the group is left.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
