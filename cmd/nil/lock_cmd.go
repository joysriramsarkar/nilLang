package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/joysriramsarkar/nilLang/pkg/config"
	"github.com/joysriramsarkar/nilLang/pkg/nilpkg"
)

// cmdLock writes nil.lock from the packages installed in the local nilpkg
// database.
//
// Locking is deliberately separate from adding: `nil add` records intent, while
// `nil lock` records the concrete version and checksum that a build will use.
// A dependency that is not installed has no checksum to record, so the command
// refuses rather than writing a lockfile that cannot be enforced.
func cmdLock() {
	cfg, err := config.LoadConfig(".")
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ nil.json লোড করতে ব্যর্থ: %v\n", err)
		os.Exit(1)
	}

	pkgCfg, err := nilpkg.LoadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ nilpkg কনফিগ লোড করতে ব্যর্থ: %v\n", err)
		os.Exit(1)
	}
	db, err := nilpkg.NewDatabase(pkgCfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ প্যাকেজ ডাটাবেস লোড করতে ব্যর্থ: %v\n", err)
		os.Exit(1)
	}

	lf, err := lockFromDependencies(cfg.Dependencies, db.Get)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ %v\n", err)
		os.Exit(1)
	}

	path := filepath.Join(".", nilpkg.LockfileName)
	if err := lf.Save(path); err != nil {
		fmt.Fprintf(os.Stderr, "❌ %s লিখতে ব্যর্থ: %v\n", path, err)
		os.Exit(1)
	}

	fmt.Printf("✅ %s তৈরি হয়েছে (%d প্যাকেজ)\n", nilpkg.LockfileName, len(lf.Packages))
}

// lockFromDependencies builds a lockfile from a manifest's dependency map and a
// package lookup. It is the testable half of cmdLock.
func lockFromDependencies(
	deps map[string]string,
	lookup func(string) (*nilpkg.InstalledPackage, error),
) (*nilpkg.Lockfile, error) {
	lf := nilpkg.NewLockfile()

	names := make([]string, 0, len(deps))
	for name := range deps {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		requested := deps[name]
		pkg, err := lookup(name)
		if err != nil || pkg == nil {
			return nil, fmt.Errorf("cannot lock %q: it is not installed; install it before running `nil lock`", name)
		}
		if requested != "" && requested != "*" &&
			!strings.HasPrefix(requested, "^") && !strings.HasPrefix(requested, "~") &&
			requested != pkg.Version {
			return nil, fmt.Errorf("cannot lock %q: nil.json requests %s but the installed version is %s", name, requested, pkg.Version)
		}
		if pkg.Checksum == "" {
			return nil, fmt.Errorf("cannot lock %q: the installed package has no checksum", name)
		}

		lf.AddPackage(&nilpkg.LockedPackage{
			Name:         pkg.Name,
			Version:      pkg.Version,
			Source:       "installed",
			Checksum:     pkg.Checksum,
			Dependencies: pkg.Dependencies,
		})
	}

	return lf, nil
}
