//go:build unix

package runner

import (
	"os/exec"
	"syscall"
)

// SetProcessGroup starts cmd (go test, go tool test2json) in its own process
// group so that a timeout kills the test binaries it spawned, not just the
// command itself.
func SetProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
