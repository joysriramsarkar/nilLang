package nilpkg

import (
	"fmt"
)

// Resolver handles dependency resolution
type Resolver struct {
	config   *Config
	database *Database
	registry *Registry
}

// NewResolver creates a new dependency resolver
func NewResolver(cfg *Config, db *Database, reg *Registry) *Resolver {
	return &Resolver{
		config:   cfg,
		database: db,
		registry: reg,
	}
}

// ResolveResult holds the result of dependency resolution
type ResolveResult struct {
	ToInstall []string // Packages that need to be installed
	ToUpdate  []string // Packages that need to be updated
	Satisfied []string // Packages already satisfied
	Conflicts []string // Version conflicts
}

// Resolve resolves dependencies for a package
func (r *Resolver) Resolve(dependencies map[string]string) (*ResolveResult, error) {
	result := &ResolveResult{
		ToInstall: []string{},
		ToUpdate:  []string{},
		Satisfied: []string{},
		Conflicts: []string{},
	}

	for depName, depVersion := range dependencies {
		if r.database.Has(depName) {
			installed, _ := r.database.Get(depName)
			if versionSatisfies(installed.Version, depVersion) {
				result.Satisfied = append(result.Satisfied, depName)
			} else {
				result.ToUpdate = append(result.ToUpdate, depName)
			}
		} else {
			// Check if available in registry
			if _, err := r.registry.Get(depName); err == nil {
				result.ToInstall = append(result.ToInstall, depName)
			} else {
				result.Conflicts = append(result.Conflicts,
					fmt.Sprintf("%s (not found in registry)", depName))
			}
		}
	}

	if len(result.Conflicts) > 0 {
		return result, fmt.Errorf("unresolvable dependencies: %v", result.Conflicts)
	}

	return result, nil
}

// versionSatisfies checks whether an installed version satisfies a manifest
// range. The range vocabulary lives in semver.go, so the installer and the
// graph resolver cannot drift apart.
func versionSatisfies(installed, required string) bool {
	return VersionSatisfies(installed, required)
}
