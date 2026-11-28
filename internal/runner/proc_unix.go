//go:build unix

package runner

import (
	"os/exec"
	"syscall"
)

// setProcessGroup starts go test in its own process group so that a
// timeout kills the test binaries it spawned, not just the go command.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
