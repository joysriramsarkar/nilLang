package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/joysriramsarkar/nilLang/pkg/nilpkg"
)

// enforceFrozenLockfile is the `nil build --frozen` gate.
//
// A frozen build must consume exactly the dependency graph that was locked, not
// a graph re-derived from ranges in nil.json. The lockfile check is structural:
// every manifest dependency must be present with a concrete version and a
// SHA-256 checksum. A manifest with no dependencies needs no lockfile.
func enforceFrozenLockfile(projectDir string, manifestDeps map[string]string) error {
	if len(manifestDeps) == 0 {
		return nil
	}

	path := filepath.Join(projectDir, nilpkg.LockfileName)
	lf, err := nilpkg.LoadLockfile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("frozen build requires %s: the project declares %d dependencies but no lockfile exists", nilpkg.LockfileName, len(manifestDeps))
		}
		return err
	}

	if err := lf.CheckFrozen(manifestDeps); err != nil {
		return fmt.Errorf("frozen build refused: %w", err)
	}
	return nil
}
