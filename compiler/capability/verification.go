package capability

// VerificationAllowed reports whether an untrusted proposal may run with this
// capability inside the verifier's sandbox. The list is deliberately short: an
// in-process evaluation cannot enforce a boundary it does not own, and the
// sandbox still does not grant filesystem, process, network or device access.
//
// This is the single policy for both the oracle's stage 5 and the sandbox child,
// so the parent cannot pass a grant the child would honour without the child
// re-checking it.
func VerificationAllowed(name string) bool {
	switch NormalizeName(name) {
	case Core, Stdout, Stderr, Clock, Random, Crypto, Async:
		return true
	default:
		return false
	}
}

// VerificationGranted filters a proposal's requested capabilities down to the
// subset the verifier may actually grant.
func VerificationGranted(requested []string) []string {
	out := make([]string, 0, len(requested))
	for _, name := range NormalizeList(requested) {
		if VerificationAllowed(name) {
			out = append(out, name)
		}
	}
	return out
}
