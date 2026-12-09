//go:build !unix && !windows

package sandbox

import "os/exec"

func configureCommand(cmd *exec.Cmd) {}

func killTree(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func applyChildLimits(req Request) error { return nil }
