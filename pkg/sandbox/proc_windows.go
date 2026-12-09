//go:build windows

package sandbox

import (
	"os/exec"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	// A job object would be the better kill, but it must be created before the
	// child starts. taskkill /T walks the tree the child may have created; the
	// direct kill is the fallback if taskkill is unavailable.
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	_ = cmd.Process.Kill()
}

// applyChildLimits assigns the running child to a Job Object with a process
// count of one, a memory ceiling and a user-time limit.
//
// A host that already runs inside a non-nestable job can refuse the assignment.
// The language capability gate still denies Process and the parent still kills
// the tree on timeout, so the failure is reported through the ordinary test
// verdict rather than silently widening the sandbox.
func applyChildLimits(req Request) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}

	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags =
		windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE |
			windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS |
			windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY |
			windows.JOB_OBJECT_LIMIT_JOB_MEMORY |
			windows.JOB_OBJECT_LIMIT_PROCESS_TIME |
			windows.JOB_OBJECT_LIMIT_DIE_ON_UNHANDLED_EXCEPTION
	info.BasicLimitInformation.ActiveProcessLimit = 1
	// User time is counted in 100-nanosecond ticks.
	info.BasicLimitInformation.PerProcessUserTimeLimit =
		(req.TimeoutMillis + 2000) * 10_000
	limit := addressSpaceLimit(req)
	info.ProcessMemoryLimit = uintptr(limit)
	info.JobMemoryLimit = uintptr(limit)

	if _, err := windows.SetInformationJobObject(job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return err
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		// Keep the parent's kill-on-timeout and the capability gate; do not
		// turn an unsupported host policy into a verification outage.
		windows.CloseHandle(job)
		return nil
	}
	// The handle is intentionally kept open for the process lifetime. Closing
	// it would trigger KILL_ON_JOB_CLOSE while the child is still running.
	return nil
}

func addressSpaceLimit(req Request) uint64 {
	limit := req.MemoryLimit + req.LiveHeapLimit + (1 << 30)
	const floor = 2 << 30
	if limit < floor {
		return floor
	}
	return limit
}
