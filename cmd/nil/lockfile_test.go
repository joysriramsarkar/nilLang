package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/joysriramsarkar/nilLang/pkg/nilpkg"
)

func TestFrozenBuildNeedsNoLockfileWithoutDependencies(t *testing.T) {
	if err := enforceFrozenLockfile(t.TempDir(), nil); err != nil {
		t.Fatalf("a project with no dependencies must not need a lockfile: %v", err)
	}
}

func TestFrozenBuildRequiresLockfileForDependencies(t *testing.T) {
	err := enforceFrozenLockfile(t.TempDir(), map[string]string{"alap/web": "^0.2.0"})
	if err == nil {
		t.Fatal("expected a missing lockfile to fail a frozen build")
	}
	if !strings.Contains(err.Error(), nilpkg.LockfileName) {
		t.Fatalf("error does not name the lockfile: %v", err)
	}
}

func TestFrozenBuildRejectsLockfileDrift(t *testing.T) {
	dir := t.TempDir()
	deps := map[string]string{"alap/web": "^0.2.0"}

	lf := nilpkg.NewLockfile()
	if err := lf.Save(filepath.Join(dir, nilpkg.LockfileName)); err != nil {
		t.Fatal(err)
	}
	if err := enforceFrozenLockfile(dir, deps); err == nil {
		t.Fatal("expected a lockfile without the declared package to be refused")
	}

	lf.AddPackage(&nilpkg.LockedPackage{Name: "alap/web", Version: "0.2.0"})
	if err := lf.Save(filepath.Join(dir, nilpkg.LockfileName)); err != nil {
		t.Fatal(err)
	}
	if err := enforceFrozenLockfile(dir, deps); err == nil {
		t.Fatal("expected a package without a checksum to be refused")
	}

	lf.AddPackage(&nilpkg.LockedPackage{
		Name:     "alap/web",
		Version:  "0.2.0",
		Source:   "registry",
		Checksum: "sha256:abc",
	})
	if err := lf.Save(filepath.Join(dir, nilpkg.LockfileName)); err != nil {
		t.Fatal(err)
	}
	if err := enforceFrozenLockfile(dir, deps); err != nil {
		t.Fatalf("matching lockfile refused: %v", err)
	}
}

func TestFrozenBuildRejectsExactVersionMismatch(t *testing.T) {
	dir := t.TempDir()
	lf := nilpkg.NewLockfile()
	lf.AddPackage(&nilpkg.LockedPackage{
		Name:     "json",
		Version:  "1.0.0",
		Checksum: "sha256:abc",
	})
	if err := lf.Save(filepath.Join(dir, nilpkg.LockfileName)); err != nil {
		t.Fatal(err)
	}

	err := enforceFrozenLockfile(dir, map[string]string{"json": "2.0.0"})
	if err == nil || !strings.Contains(err.Error(), "version mismatch") {
		t.Fatalf("expected a version mismatch, got %v", err)
	}
}
