package main

import (
	"strings"
	"testing"

	"github.com/joysriramsarkar/nilLang/pkg/nilpkg"
)

func installed(name, version, checksum string) *nilpkg.InstalledPackage {
	return &nilpkg.InstalledPackage{Name: name, Version: version, Checksum: checksum}
}

func TestLockFromDependenciesPinsInstalledPackages(t *testing.T) {
	packages := map[string]*nilpkg.InstalledPackage{
		"alap/web": installed("alap/web", "0.2.1", "sha256:web"),
	}

	lf, err := lockFromDependencies(
		map[string]string{"alap/web": "^0.2.0"},
		func(name string) (*nilpkg.InstalledPackage, error) {
			pkg, ok := packages[name]
			if !ok {
				return nil, nil
			}
			return pkg, nil
		},
	)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}

	locked, ok := lf.GetPackage("alap/web")
	if !ok {
		t.Fatal("declared dependency was not locked")
	}
	if locked.Version != "0.2.1" || locked.Checksum != "sha256:web" {
		t.Fatalf("locked %+v, want version 0.2.1 with its checksum", locked)
	}
}

func TestLockFromDependenciesIncludesTransitivePackages(t *testing.T) {
	packages := map[string]*nilpkg.InstalledPackage{
		"alap/web": {
			Name: "alap/web", Version: "1.0.0", Checksum: "sha256:web",
			Dependencies: map[string]string{"std/http": "^1.0.0"},
		},
		"std/http": {Name: "std/http", Version: "1.3.0", Checksum: "sha256:http"},
	}

	lf, err := lockFromDependencies(
		map[string]string{"alap/web": "^1.0.0"},
		func(name string) (*nilpkg.InstalledPackage, error) { return packages[name], nil },
	)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	if len(lf.Packages) != 2 {
		t.Fatalf("locked %d packages, want the root and its dependency", len(lf.Packages))
	}
	if _, ok := lf.GetPackage("std/http"); !ok {
		t.Fatal("transitive dependency std/http is missing from nil.lock")
	}
}

func TestLockFromDependenciesRefusesUnusablePackages(t *testing.T) {
	cases := []struct {
		name      string
		request   string
		installed *nilpkg.InstalledPackage
		want      string
	}{
		{"missing", "^0.2.0", nil, "not installed"},
		{"exact mismatch", "0.2.0", installed("alap/web", "0.3.0", "sha256:web"), "requires 0.2.0"},
		{"no checksum", "^0.2.0", installed("alap/web", "0.2.1", ""), "no checksum"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := lockFromDependencies(
				map[string]string{"alap/web": tc.request},
				func(string) (*nilpkg.InstalledPackage, error) { return tc.installed, nil },
			)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}
