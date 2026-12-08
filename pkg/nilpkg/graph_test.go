package nilpkg

import (
	"strings"
	"testing"
)

func graphLookup(packages map[string]*InstalledPackage) LookupPackage {
	return func(name string) (*InstalledPackage, error) {
		pkg, ok := packages[name]
		if !ok {
			return nil, nil
		}
		return pkg, nil
	}
}

func graphPackage(name, version, checksum string, deps map[string]string) *InstalledPackage {
	return &InstalledPackage{Name: name, Version: version, Checksum: checksum, Dependencies: deps}
}

func TestResolveGraphWalksTransitiveDependencies(t *testing.T) {
	packages := map[string]*InstalledPackage{
		"alap/web": graphPackage("alap/web", "1.2.0", "sha256:web", map[string]string{"std/http": "^1.0.0"}),
		"std/http": graphPackage("std/http", "1.4.1", "sha256:http", map[string]string{"std/json": "~2.0.0"}),
		"std/json": graphPackage("std/json", "2.0.3", "sha256:json", nil),
	}

	graph, err := ResolveGraph(map[string]string{"alap/web": "^1.0.0"}, graphLookup(packages))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(graph.Packages) != 3 {
		t.Fatalf("resolved %d packages, want 3: %v", len(graph.Packages), graph.Order)
	}
	for _, name := range []string{"alap/web", "std/http", "std/json"} {
		if _, ok := graph.Packages[name]; !ok {
			t.Errorf("transitive package %q is missing from the graph", name)
		}
	}
	if graph.Order[len(graph.Order)-1] != "alap/web" {
		t.Errorf("order = %v, want dependencies before the root", graph.Order)
	}
}

func TestResolveGraphReportsMissingAndConflictingPackages(t *testing.T) {
	missing := map[string]*InstalledPackage{
		"alap/web": graphPackage("alap/web", "1.0.0", "sha256:web", map[string]string{"std/http": "^1.0.0"}),
	}
	if _, err := ResolveGraph(map[string]string{"alap/web": "^1.0.0"}, graphLookup(missing)); err == nil {
		t.Fatal("expected a missing transitive dependency to fail")
	} else if !strings.Contains(err.Error(), "std/http") || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("missing dependency error = %v", err)
	}

	conflict := map[string]*InstalledPackage{
		"alap/web": graphPackage("alap/web", "1.0.0", "sha256:web", map[string]string{"std/http": "^2.0.0"}),
		"std/http": graphPackage("std/http", "1.4.0", "sha256:http", nil),
	}
	if _, err := ResolveGraph(map[string]string{"alap/web": "^1.0.0"}, graphLookup(conflict)); err == nil {
		t.Fatal("expected a version conflict")
	} else if !strings.Contains(err.Error(), "version conflict") {
		t.Fatalf("conflict error = %v", err)
	}

	if _, err := ResolveGraph(map[string]string{"std/http": "2.0.0"}, graphLookup(conflict)); err == nil {
		t.Fatal("expected an exact root mismatch")
	}
}

func TestResolveGraphTerminatesOnCycles(t *testing.T) {
	packages := map[string]*InstalledPackage{
		"a": graphPackage("a", "1.0.0", "sha256:a", map[string]string{"b": "^1.0.0"}),
		"b": graphPackage("b", "1.1.0", "sha256:b", map[string]string{"a": "^1.0.0"}),
	}
	graph, err := ResolveGraph(map[string]string{"a": "^1.0.0"}, graphLookup(packages))
	if err != nil {
		t.Fatalf("cycle should resolve: %v", err)
	}
	if len(graph.Packages) != 2 {
		t.Fatalf("resolved %d packages, want 2", len(graph.Packages))
	}
}
