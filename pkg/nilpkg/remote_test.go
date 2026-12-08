package nilpkg

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRemoteRegistryLookup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/packages/alap/web" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"name": "alap/web",
			"version": "1.4.0",
			"checksum": "sha256:web",
			"download_url": "/api/v1/download/alap/web/1.4.0",
			"dependencies": {"std/http": "^1.0.0"}
		}`))
	}))
	defer server.Close()

	remote := NewRemoteRegistry(server.URL)
	pkg, err := remote.Lookup("alap/web")
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if pkg.Version != "1.4.0" || pkg.Checksum != "sha256:web" {
		t.Fatalf("package = %+v", pkg)
	}
	if pkg.Source != server.URL+"/api/v1/download/alap/web/1.4.0" {
		t.Fatalf("source = %q, want absolute download URL", pkg.Source)
	}
	if pkg.Dependencies["std/http"] != "^1.0.0" {
		t.Fatalf("dependencies = %v", pkg.Dependencies)
	}
}

func TestRemoteRegistryErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if _, err := NewRemoteRegistry(server.URL).Lookup("missing"); err == nil {
		t.Fatal("expected a 404 error")
	}
	if _, err := NewRemoteRegistry("").Lookup("missing"); err == nil {
		t.Fatal("expected an empty-URL error")
	}
}

func TestChainLookupOrder(t *testing.T) {
	first := func(string) (*InstalledPackage, error) { return nil, nil }
	second := func(string) (*InstalledPackage, error) {
		return &InstalledPackage{Name: "x", Version: "1.0.0"}, nil
	}
	pkg, err := ChainLookup(first, second)("x")
	if err != nil || pkg == nil || pkg.Version != "1.0.0" {
		t.Fatalf("chain lookup = %+v, %v", pkg, err)
	}
}
