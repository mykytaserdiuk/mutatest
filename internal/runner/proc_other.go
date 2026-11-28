//go:build !unix

package runner

import "os/exec"

// setProcessGroup is a no-op on non-Unix systems; cancellation kills only
// the go command itself.
func setProcessGroup(cmd *exec.Cmd) {}
