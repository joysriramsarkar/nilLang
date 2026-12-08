package main

import (
	"fmt"
	"os"

	"github.com/joysriramsarkar/nilLang/pkg/nilpkg"
)

func cmdVerify(cfg *nilpkg.Config) {
	requireSignature := false
	path := ""
	for _, arg := range os.Args[2:] {
		if arg == "--require-signature" {
			requireSignature = true
			continue
		}
		if path == "" {
			path = arg
		}
	}
	if path == "" {
		fmt.Println("ব্যবহার: nilpkg verify <file.nilax> [--require-signature]")
		os.Exit(1)
	}
	if requireSignature {
		cfg.VerifySignatures = true
	}

	if _, err := os.Stat(path); os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "❌ ফাইল পাওয়া যায়নি: %s\n", path)
		os.Exit(1)
	}

	fmt.Printf("🔍 ভেরিফাই করা হচ্ছে: %s\n\n", path)

	verifier := nilpkg.NewVerifier(cfg)
	result, err := verifier.VerifyBundle(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ ভেরিফিকেশন ত্রুটি: %s\n", err)
		os.Exit(1)
	}

	fmt.Print(result.String())

	if !result.Valid {
		os.Exit(1)
	}
}
