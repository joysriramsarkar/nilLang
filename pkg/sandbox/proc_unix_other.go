//go:build unix && !linux

package sandbox

// installPlatformFilter is a no-op outside Linux. macOS has no seccomp in the
// base system; the child still gets rlimits, its own process group, a minimal
// environment and the language-level capability gate.
func installPlatformFilter() error { return nil }
