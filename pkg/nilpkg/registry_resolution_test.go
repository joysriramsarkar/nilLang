package nilpkg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestCompositeLookupResolvesRegistryPackages(t *testing.T) {
	cfg := &Config{RootDir: t.TempDir()}
	cfg.RegistryDir = filepath.Join(cfg.RootDir, RegistryDirName)
	if err := os.MkdirAll(cfg.RegistryDir, 0o755); err != nil {
		t.Fatal(err)
	}

	index := map[string]*RegistryPackage{
		"alap/web": {
			Name:        "alap/web",
			Version:     "1.2.0",
			Checksum:    "sha256:web",
			DownloadURL: "https://registry.nilang.dev/alap/web-1.2.0.nilax",
			Dependencies: map[string]string{
				"std/http": "^1.0.0",
			},
		},
		"std/http": {
			Name:        "std/http",
			Version:     "1.4.0",
			Checksum:    "sha256:http",
			DownloadURL: "https://registry.nilang.dev/std/http-1.4.0.nilax",
		},
	}
	data, err := json.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.RegistryDir, "index.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	reg, err := NewRegistry(cfg)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := ResolveGraph(map[string]string{"alap/web": "^1.0.0"}, CompositeLookup(nil, reg))
	if err != nil {
		t.Fatalf("resolve from registry: %v", err)
	}
	if len(graph.Packages) != 2 {
		t.Fatalf("resolved %d packages, want 2", len(graph.Packages))
	}
	web := graph.Packages["alap/web"]
	if web == nil || web.Version != "1.2.0" || web.Checksum != "sha256:web" {
		t.Fatalf("registry package not pinned: %+v", web)
	}
	if web.Source != "https://registry.nilang.dev/alap/web-1.2.0.nilax" {
		t.Errorf("source = %q, want the download URL", web.Source)
	}
	if _, ok := graph.Packages["std/http"]; !ok {
		t.Error("transitive registry dependency missing")
	}
}

func TestCompositeLookupPrefersInstalled(t *testing.T) {
	cfg := &Config{RootDir: t.TempDir()}
	db, err := NewDatabase(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Add(&InstalledPackage{
		Name: "alap/web", Version: "0.9.0", Checksum: "sha256:installed",
	}); err != nil {
		t.Fatal(err)
	}

	regCfg := &Config{RootDir: t.TempDir()}
	regCfg.RegistryDir = filepath.Join(regCfg.RootDir, RegistryDirName)
	if err := os.MkdirAll(regCfg.RegistryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	index := map[string]*RegistryPackage{
		"alap/web": {Name: "alap/web", Version: "1.2.0", Checksum: "sha256:registry"},
	}
	data, _ := json.Marshal(index)
	if err := os.WriteFile(filepath.Join(regCfg.RegistryDir, "index.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	reg, err := NewRegistry(regCfg)
	if err != nil {
		t.Fatal(err)
	}

	pkg, err := CompositeLookup(db, reg)("alap/web")
	if err != nil || pkg == nil {
		t.Fatalf("lookup: %v", err)
	}
	if pkg.Version != "0.9.0" || pkg.Checksum != "sha256:installed" {
		t.Fatalf("installed package did not win: %+v", pkg)
	}
}
