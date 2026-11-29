//go:build !unix

package runner

import "os/exec"

// SetProcessGroup is a no-op on non-Unix systems; cancellation kills only
// the go command itself.
func SetProcessGroup(cmd *exec.Cmd) {}
