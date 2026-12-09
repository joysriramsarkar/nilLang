//go:build unix

package sandbox

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// configureCommand puts the child in its own process group, so a timeout can
// kill the whole tree and not only the process that happened to be the parent.
func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	// Negative pid selects the process group. If the group is already gone the
	// kill fails harmlessly; the direct kill is the fallback.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}

// applyChildLimits installs the limits that do not depend on the kernel
// sandbox. They are set before the first byte of a proposal is parsed.
func applyChildLimits(req Request) error {
	cpu := uint64(req.TimeoutMillis/1000) + 2
	limits := []struct {
		resource int
		value    uint64
	}{
		{unix.RLIMIT_CPU, cpu},
		{unix.RLIMIT_CORE, 0},
		// The suite needs to write nothing. stdout/stderr are pipes, which
		// RLIMIT_FSIZE does not cover; a proposal that tries to create a file is
		// refused by the capability gate and by this limit if it reaches the
		// syscall another way.
		{unix.RLIMIT_FSIZE, 0},
		{unix.RLIMIT_NOFILE, 64},
		// Go reserves address space eagerly enough that a very low RLIMIT_AS
		// breaks startup. This is a ceiling on a runaway allocation, not the
		// primary memory budget (the accounted and live-heap budgets are).
		{unix.RLIMIT_AS, addressSpaceLimit(req)},
	}
	for _, limit := range limits {
		value := &unix.Rlimit{Cur: limit.value, Max: limit.value}
		if err := unix.Setrlimit(limit.resource, value); err != nil {
			// RLIMIT_AS in particular is not settable in every container.
			// Refusing the whole verification would make the sandbox fail where
			// the other limits still hold; the budgets remain in force.
			continue
		}
	}
	return installPlatformFilter()
}

func addressSpaceLimit(req Request) uint64 {
	limit := req.MemoryLimit + req.LiveHeapLimit + (1 << 30)
	const floor = 2 << 30
	if limit < floor {
		return floor
	}
	return limit
}
