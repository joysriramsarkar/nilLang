//go:build linux

package sandbox

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// installPlatformFilter installs a seccomp blacklist after the Go runtime and
// the child's own setup are complete. The filter denies the syscalls that
// implement the capabilities the verifier refuses at the language level, so a
// proposal cannot reach them through a runtime bug or an unlisted builtin:
//
//   - process creation: execve/execveat
//   - networking: socket family and the data paths
//   - privilege and kernel attack surface: ptrace, mounts, namespaces, keyrings,
//     module loading, bpf, perf, userfaultfd and io_uring
//
// Open/read/write are not denied: the Go runtime uses them lazily and the
// language's filesystem builtins are already behind a capability that is never
// granted. RLIMIT_FSIZE=0 in applyChildLimits refuses file writes regardless.
func installPlatformFilter() error {
	// A setuid helper or a privileged operation must not become reachable just
	// because the child inherited a permissive parent. Linux is the only Unix
	// with this prctl; macOS relies on rlimits and the capability gate.
	_ = unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)

	expectedArch := uint32(unix.AUDIT_ARCH_X86_64)
	switch runtime.GOARCH {
	case "arm64":
		expectedArch = uint32(unix.AUDIT_ARCH_AARCH64)
	case "amd64":
	default:
		// An architecture without a known audit token cannot be checked for an
		// ABI-confusion bypass, so refuse rather than install a weaker filter.
		return fmt.Errorf("seccomp: unsupported architecture %s", runtime.GOARCH)
	}

	denied := []uint32{
		uint32(unix.SYS_EXECVE),
		uint32(unix.SYS_EXECVEAT),
		uint32(unix.SYS_SOCKET),
		uint32(unix.SYS_CONNECT),
		uint32(unix.SYS_BIND),
		uint32(unix.SYS_LISTEN),
		uint32(unix.SYS_ACCEPT),
		uint32(unix.SYS_ACCEPT4),
		uint32(unix.SYS_SENDTO),
		uint32(unix.SYS_RECVFROM),
		uint32(unix.SYS_SENDMSG),
		uint32(unix.SYS_RECVMSG),
		uint32(unix.SYS_SHUTDOWN),
		uint32(unix.SYS_PTRACE),
		uint32(unix.SYS_MOUNT),
		uint32(unix.SYS_UMOUNT2),
		uint32(unix.SYS_PIVOT_ROOT),
		uint32(unix.SYS_CHROOT),
		uint32(unix.SYS_SETNS),
		uint32(unix.SYS_UNSHARE),
		uint32(unix.SYS_KEYCTL),
		uint32(unix.SYS_ADD_KEY),
		uint32(unix.SYS_REQUEST_KEY),
		uint32(unix.SYS_INIT_MODULE),
		uint32(unix.SYS_FINIT_MODULE),
		uint32(unix.SYS_DELETE_MODULE),
		uint32(unix.SYS_KEXEC_LOAD),
		uint32(unix.SYS_BPF),
		uint32(unix.SYS_PERF_EVENT_OPEN),
		uint32(unix.SYS_USERFAULTFD),
		uint32(unix.SYS_IO_URING_SETUP),
		uint32(unix.SYS_IO_URING_ENTER),
		uint32(unix.SYS_IO_URING_REGISTER),
	}

	filters := make([]unix.SockFilter, 0, 6+2*len(denied))
	// Load seccomp_data.arch and kill anything that is not the ABI this code
	// was compiled for. Without this an x32 or 32-bit syscall number could
	// select a path the filter below does not know.
	filters = append(filters,
		unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 4},
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: 1, Jf: 0, K: expectedArch},
		unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
	)
	// Load the syscall number.
	filters = append(filters,
		unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
	)
	// On amd64 the x32 ABI uses the high bit; refuse that whole range.
	if runtime.GOARCH == "amd64" {
		filters = append(filters,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K, Jt: 0, Jf: 1, K: 0x40000000},
			unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
		)
	}
	for _, number := range denied {
		filters = append(filters,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: 0, Jf: 1, K: number},
			unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
		)
	}
	filters = append(filters,
		unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	)

	program := unix.SockFprog{Len: uint16(len(filters)), Filter: &filters[0]}
	if err := unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER,
		uintptr(unsafe.Pointer(&program)), 0, 0); err != nil {
		return fmt.Errorf("seccomp: install filter: %w", err)
	}
	return nil
}
