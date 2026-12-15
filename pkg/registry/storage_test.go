package registry

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewStorageRejectsCorruptUsersFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "users.json"), []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStorage(dir); err == nil {
		t.Fatal("expected corrupt users.json to fail closed instead of starting empty")
	}
}

func TestSearchPackagesHugePageDoesNotPanic(t *testing.T) {
	s, err := NewStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddPackage(&PackageInfo{Name: "p", Version: "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	huge := int(^uint(0) >> 1)
	got := s.SearchPackages(&PackageSearchRequest{Page: huge, PerPage: huge})
	if len(got) != 0 {
		t.Fatalf("expected no results for an out-of-range page, got %d", len(got))
	}
	if got := s.SearchPackages(&PackageSearchRequest{Page: 1, PerPage: 1}); len(got) != 1 {
		t.Fatalf("expected one result on the first page, got %d", len(got))
	}
}
