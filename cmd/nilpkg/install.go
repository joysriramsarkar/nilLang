package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/joysriramsarkar/nilLang/pkg/nilpkg"
)

// maxDownloadBytes caps how much a registry may push at the client when it
// does not declare a package size.
const maxDownloadBytes = 1 << 30 // 1 GiB

func cmdInstall(cfg *nilpkg.Config) {
	allowUnsigned := false
	requireSignature := false
	target := ""
	for _, arg := range os.Args[2:] {
		switch arg {
		case "--allow-unsigned":
			allowUnsigned = true
		case "--require-signature":
			requireSignature = true
		default:
			if target == "" {
				target = arg
			}
		}
	}
	if target == "" {
		fmt.Println("ব্যবহার: nilpkg install <file.nilax | package-name> [--require-signature | --allow-unsigned]")
		os.Exit(1)
	}
	if allowUnsigned && requireSignature {
		fmt.Fprintln(os.Stderr, "❌ --allow-unsigned and --require-signature cannot be combined")
		os.Exit(1)
	}
	if allowUnsigned {
		cfg.VerifySignatures = false
		fmt.Fprintln(os.Stderr, "⚠️  dev mode: unsigned packages are accepted because --allow-unsigned was given")
	}
	if requireSignature {
		cfg.VerifySignatures = true
	}

	// Initialize database
	db, err := nilpkg.NewDatabase(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ ডাটাবেস লোড করতে সমস্যা: %s\n", err)
		os.Exit(1)
	}

	// Create installer
	installer := nilpkg.NewInstaller(cfg, db)

	// Check if it's a file path or package name
	if strings.HasSuffix(target, ".nilax") || strings.Contains(target, "/") || strings.Contains(target, "\\") {
		// Install from file
		installFromFile(installer, target)
	} else {
		// Install from registry
		installFromRegistry(cfg, db, installer, target)
	}
}

func installFromFile(installer *nilpkg.Installer, path string) {
	fmt.Printf("📦 ইনস্টল শুরু: %s\n\n", path)

	// Check file exists
	if _, err := os.Stat(path); os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "❌ ফাইল পাওয়া যায়নি: %s\n", path)
		os.Exit(1)
	}

	result, err := installer.InstallFromFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n❌ ইনস্টলেশন ব্যর্থ: %s\n", err)
		os.Exit(1)
	}

	fmt.Println()
	fmt.Println("═══════════════════════════════════════════")
	fmt.Println("✅ ইনস্টলেশন সফল!")
	fmt.Printf("📦 প্যাকেজ: %s v%s\n", result.PackageName, result.Version)
	fmt.Printf("📁 ইনস্টল পাথ: %s\n", result.InstallPath)
	fmt.Printf("💾 সাইজ: %s\n", formatSize(result.Size))
	fmt.Printf("⏱️  সময়: %v\n", result.Duration.Round(time.Millisecond))
	fmt.Println("═══════════════════════════════════════════")
}

func installFromRegistry(cfg *nilpkg.Config, db *nilpkg.Database, installer *nilpkg.Installer, name string) {
	_ = db
	fmt.Printf("🔍 রেজিস্ট্রিতে খোঁজা হচ্ছে: %s\n", name)

	registry, err := nilpkg.NewRegistry(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ রেজিস্ট্রি লোড করতে সমস্যা: %s\n", err)
		os.Exit(1)
	}

	pkg, err := registry.Get(name)
	if err != nil {
		// The local index is a cache; the registry API is authoritative. Try
		// the remote record before reporting the package missing.
		if base := firstRepository(cfg); base != "" {
			if remotePkg, remoteErr := nilpkg.NewRemoteRegistry(base).Lookup(name); remoteErr == nil {
				pkg = &nilpkg.RegistryPackage{
					Name:         remotePkg.Name,
					Version:      remotePkg.Version,
					Description:  remotePkg.Description,
					Author:       remotePkg.Author,
					DownloadURL:  remotePkg.Source,
					Checksum:     remotePkg.Checksum,
					Size:         remotePkg.Size,
					Dependencies: remotePkg.Dependencies,
				}
				err = nil
			}
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ প্যাকেজ পাওয়া যায়নি: %s\n", name)
		fmt.Println("   নিশ্চিত করুন প্যাকেজ নাম সঠিক এবং রেজিস্ট্রি আপডেট আছে")
		os.Exit(1)
	}

	fmt.Printf("📦 পাওয়া গেছে: %s v%s\n", pkg.Name, pkg.Version)
	fmt.Printf("   বিবরণ: %s\n", pkg.Description)
	fmt.Printf("   লেখক: %s\n", pkg.Author)
	fmt.Println()

	// The temp file must not be predictable: a fixed name in the shared temp
	// directory is a symlink/clobber race and collides between concurrent
	// installs.
	tmp, err := os.CreateTemp("", fmt.Sprintf("%s-%s-*.nilax", filepath.Base(pkg.Name), filepath.Base(pkg.Version)))
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ টেম্প ফাইল তৈরি করতে ব্যর্থ: %s\n", err)
		os.Exit(1)
	}
	tempFile := tmp.Name()

	downloadURL := resolveDownloadURL(cfg, pkg.DownloadURL)
	if downloadURL == "" {
		_ = os.Remove(tempFile)
		fmt.Fprintf(os.Stderr, "❌ প্যাকেজে কোনো বৈধ ডাউনলোড ইউআরএল নেই\n")
		os.Exit(1)
	}

	{
		fmt.Printf("⬇️  ডাউনলোড হচ্ছে: %s\n", downloadURL)
		// A default client hangs forever on a slow-drip server, so the
		// download uses explicit timeouts and a redirect ceiling. Only
		// http(s) is ever fetched: a registry entry pointing at a local file
		// is refused rather than read (local files install via direct path).
		client := &http.Client{
			Timeout: 5 * time.Minute,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return fmt.Errorf("too many redirects")
				}
				if req.URL.Scheme != "https" && req.URL.Scheme != "http" {
					return fmt.Errorf("redirect to non-HTTP URL refused")
				}
				return nil
			},
		}
		resp, err := client.Get(downloadURL)
		if err != nil {
			_ = os.Remove(tempFile)
			fmt.Fprintf(os.Stderr, "❌ ডাউনলোড করতে ব্যর্থ: %s\n", err)
			os.Exit(1)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			_ = os.Remove(tempFile)
			fmt.Fprintf(os.Stderr, "❌ ডাউনলোড ব্যর্থ (HTTP %d): %s\n", resp.StatusCode, resp.Status)
			os.Exit(1)
		}

		// Never let a remote registry fill the disk: stop after the declared
		// size (with slack) or the hard cap, whichever is smaller.
		limit := int64(maxDownloadBytes)
		if pkg.Size > 0 && pkg.Size < limit {
			limit = pkg.Size
		}
		written, err := io.Copy(tmp, io.LimitReader(resp.Body, limit+1))
		if err != nil {
			_ = os.Remove(tempFile)
			fmt.Fprintf(os.Stderr, "❌ ফাইল সেভ করতে ব্যর্থ: %s\n", err)
			os.Exit(1)
		}
		if written > limit {
			_ = os.Remove(tempFile)
			fmt.Fprintf(os.Stderr, "❌ ডাউনলোড আকার সীমা অতিক্রম করেছে (সর্বোচ্চ %d বাইট)\n", limit)
			os.Exit(1)
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tempFile)
			fmt.Fprintf(os.Stderr, "❌ টেম্প ফাইল সেভ করতে ব্যর্থ: %s\n", err)
			os.Exit(1)
		}
	}

	// The registry index publishes a checksum for every package. Compare it
	// against what actually arrived before anything is unpacked, otherwise a
	// tampered mirror can substitute arbitrary bundle contents.
	if strings.TrimSpace(pkg.Checksum) != "" {
		verifier := nilpkg.NewVerifier(cfg)
		actual, err := verifier.CalculateChecksum(tempFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "❌ চেকসাম হিসাব করা যায়নি: %s\n", err)
			_ = os.Remove(tempFile)
			os.Exit(1)
		}
		expected := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(pkg.Checksum), "sha256:"))
		if !strings.EqualFold(actual, expected) {
			fmt.Fprintf(os.Stderr, "❌ চেকসাম মেলেনি: রেজিস্ট্রি %s, ডাউনলোড %s\n", expected, actual)
			_ = os.Remove(tempFile)
			os.Exit(1)
		}
		fmt.Println("🔐 চেকসাম যাচাই সফল")
	} else {
		fmt.Fprintln(os.Stderr, "⚠️  রেজিস্ট্রিতে এই প্যাকেজের কোনো চেকসাম নেই; সত্যতা যাচাই করা যায়নি")
	}

	installFromFile(installer, tempFile)
	_ = os.Remove(tempFile)
}

// resolveDownloadURL accepts only http(s) download locations. The registry
// server records relative /api/v1/download/... URLs, which resolve against
// the first configured http(s) repository; anything else (file://, bare
// paths, other schemes) is refused so a malicious index entry cannot steer
// the client at the local filesystem.
// firstRepository returns the first configured HTTP(S) registry base.
func firstRepository(cfg *nilpkg.Config) string {
	if cfg == nil {
		return ""
	}
	for _, repo := range cfg.Repositories {
		if strings.HasPrefix(repo, "https://") || strings.HasPrefix(repo, "http://") {
			return strings.TrimSuffix(repo, "/")
		}
	}
	return ""
}

func resolveDownloadURL(cfg *nilpkg.Config, raw string) string {
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
		return raw
	}
	if !strings.HasPrefix(raw, "/") {
		return ""
	}
	base := ""
	if cfg != nil {
		for _, repo := range cfg.Repositories {
			if strings.HasPrefix(repo, "https://") || strings.HasPrefix(repo, "http://") {
				base = strings.TrimSuffix(repo, "/")
				break
			}
		}
	}
	if base == "" {
		return ""
	}
	return base + raw
}
