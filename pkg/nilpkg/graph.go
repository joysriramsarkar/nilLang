package nilpkg

import (
	"fmt"
	"sort"
)

// LookupPackage resolves one package by name. The installed database is the
// production implementation; tests supply a map.
type LookupPackage func(name string) (*InstalledPackage, error)

// ResolvedGraph is a full dependency closure: direct dependencies and every
// transitive package they need, each pinned to one concrete version.
type ResolvedGraph struct {
	Packages map[string]*LockedPackage
	// Order lists packages dependencies-first, so a lockfile writer and a
	// reader that walks it see the same sequence every time.
	Order []string
}

// ResolveGraph resolves roots and their transitive dependencies against lookup.
//
// It does not backtrack: the package manager installs at most one version of a
// package, so a requirement that the installed version cannot satisfy is a
// conflict to report, not a search to perform. A cycle is legal — two packages
// may depend on each other — and terminates because a name is marked resolved
// before its own dependencies are walked.
func ResolveGraph(roots map[string]string, lookup LookupPackage) (*ResolvedGraph, error) {
	graph := &ResolvedGraph{Packages: make(map[string]*LockedPackage)}
	resolved := make(map[string]*InstalledPackage)

	var visit func(name, constraint, requiredBy string) error
	visit = func(name, constraint, requiredBy string) error {
		if pkg, ok := resolved[name]; ok {
			if !VersionSatisfies(pkg.Version, constraint) {
				return fmt.Errorf("version conflict for %s: %s requires %s, resolved version is %s",
					name, describeRequiredBy(requiredBy), displayConstraint(constraint), pkg.Version)
			}
			return nil
		}

		pkg, err := lookup(name)
		if err != nil || pkg == nil {
			return fmt.Errorf("cannot resolve %q: %s is not installed", name, describeRequiredBy(requiredBy))
		}
		if !VersionSatisfies(pkg.Version, constraint) {
			return fmt.Errorf("version conflict for %s: %s requires %s, installed version is %s",
				name, describeRequiredBy(requiredBy), displayConstraint(constraint), pkg.Version)
		}

		// Mark resolved before descending: that is what makes a cycle terminate,
		// and a cycle's constraints are still checked on the second visit.
		resolved[name] = pkg

		for _, dep := range sortedKeys(pkg.Dependencies) {
			if err := visit(dep, pkg.Dependencies[dep], name); err != nil {
				return err
			}
		}

		locked := &LockedPackage{
			Name:         pkg.Name,
			Version:      pkg.Version,
			Source:       "installed",
			Checksum:     pkg.Checksum,
			Dependencies: copyDependencies(pkg.Dependencies),
		}
		if pkg.Source != "" {
			locked.Source = pkg.Source
		}
		if locked.Name == "" {
			locked.Name = name
		}
		graph.Packages[name] = locked
		graph.Order = append(graph.Order, name)
		return nil
	}

	for _, name := range sortedKeys(roots) {
		if err := visit(name, roots[name], ""); err != nil {
			return nil, err
		}
	}

	return graph, nil
}

func describeRequiredBy(name string) string {
	if name == "" {
		return "nil.json"
	}
	return "package " + name
}

func displayConstraint(constraint string) string {
	if constraint == "" {
		return "*"
	}
	return constraint
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func copyDependencies(deps map[string]string) map[string]string {
	if len(deps) == 0 {
		return nil
	}
	out := make(map[string]string, len(deps))
	for name, constraint := range deps {
		out[name] = constraint
	}
	return out
}
