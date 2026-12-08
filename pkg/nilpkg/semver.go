package nilpkg

import (
	"strconv"
	"strings"
)

// Semver is the subset of semantic versioning the package manager compares:
// major, minor and patch. Prerelease and build metadata are not part of the
// resolution contract yet, and pretending to understand them would be worse than
// refusing them.
type Semver struct {
	Major int
	Minor int
	Patch int
}

// ParseSemver parses `major.minor.patch`.
func ParseSemver(v string) (Semver, bool) {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return Semver{}, false
	}

	var out Semver
	values := []*int{&out.Major, &out.Minor, &out.Patch}
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return Semver{}, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return Semver{}, false
		}
		*values[i] = n
	}
	return out, true
}

// Compare returns -1, 0 or 1.
func (v Semver) Compare(other Semver) int {
	switch {
	case v.Major != other.Major:
		return compareInt(v.Major, other.Major)
	case v.Minor != other.Minor:
		return compareInt(v.Minor, other.Minor)
	default:
		return compareInt(v.Patch, other.Patch)
	}
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// VersionSatisfies reports whether version satisfies constraint.
//
// Supported forms: exact `1.2.3`, `*`/empty, `^1.2.3`, `~1.2.3`, and the
// comparison prefixes `>=`, `<=`, `>`, `<`. A constraint list separated by
// spaces is an AND, so `>=1.0.0 <2.0.0` works. That is the vocabulary manifests
// use; anything else is refused rather than guessed.
func VersionSatisfies(version, constraint string) bool {
	installed, ok := ParseSemver(version)
	if !ok {
		return false
	}

	constraint = strings.TrimSpace(constraint)
	if constraint == "" || constraint == "*" || constraint == "latest" {
		return true
	}

	for _, term := range strings.Fields(constraint) {
		if !termSatisfied(installed, term) {
			return false
		}
	}
	return true
}

func termSatisfied(installed Semver, term string) bool {
	switch {
	case strings.HasPrefix(term, ">="):
		return satisfiedAtLeast(installed, term[2:])
	case strings.HasPrefix(term, "<="):
		return satisfiedAtMost(installed, term[2:])
	case strings.HasPrefix(term, ">"):
		return satisfiedAbove(installed, term[1:])
	case strings.HasPrefix(term, "<"):
		return satisfiedBelow(installed, term[1:])
	case strings.HasPrefix(term, "^"):
		return satisfiedCaret(installed, term[1:])
	case strings.HasPrefix(term, "~"):
		return satisfiedTilde(installed, term[1:])
	default:
		want, ok := ParseSemver(term)
		return ok && installed.Compare(want) == 0
	}
}

func satisfiedAtLeast(installed Semver, want string) bool {
	v, ok := ParseSemver(want)
	return ok && installed.Compare(v) >= 0
}

func satisfiedAtMost(installed Semver, want string) bool {
	v, ok := ParseSemver(want)
	return ok && installed.Compare(v) <= 0
}

func satisfiedAbove(installed Semver, want string) bool {
	v, ok := ParseSemver(want)
	return ok && installed.Compare(v) > 0
}

func satisfiedBelow(installed Semver, want string) bool {
	v, ok := ParseSemver(want)
	return ok && installed.Compare(v) < 0
}

// satisfiedCaret is the npm-compatible rule: a caret keeps the leftmost
// non-zero component. `^1.2.3` allows 1.x, `^0.2.3` allows 0.2.x, and `^0.0.3`
// allows only 0.0.3.
func satisfiedCaret(installed Semver, want string) bool {
	base, ok := ParseSemver(want)
	if !ok || installed.Compare(base) < 0 {
		return false
	}
	switch {
	case base.Major > 0:
		return installed.Major == base.Major
	case base.Minor > 0:
		return installed.Major == 0 && installed.Minor == base.Minor
	default:
		return installed.Major == 0 && installed.Minor == 0 && installed.Patch == base.Patch
	}
}

// satisfiedTilde keeps the minor version: `~1.2.3` allows 1.2.x.
func satisfiedTilde(installed Semver, want string) bool {
	base, ok := ParseSemver(want)
	return ok && installed.Compare(base) >= 0 &&
		installed.Major == base.Major && installed.Minor == base.Minor
}
