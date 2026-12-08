package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/joysriramsarkar/nilLang/compiler/capability"
	"github.com/joysriramsarkar/nilLang/compiler/compiler"
	"github.com/joysriramsarkar/nilLang/compiler/diagnostics"
	"github.com/joysriramsarkar/nilLang/compiler/frontend"
	"github.com/joysriramsarkar/nilLang/compiler/vm"
	"github.com/joysriramsarkar/nilLang/pkg/config"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	arg := os.Args[1]
	switch arg {
	case "-h", "--help", "help":
		printUsage()
		return
	case "-v", "--version", "version":
		fmt.Println("nilc v0.1.0 - Dedicated Nilang Bytecode Compiler & Disassembler")
		return
	}

	filename := arg

	// Read source file
	source, err := os.ReadFile(filename)
	if err != nil {
		fmt.Printf("ফাইল পড়তে সমস্যা: %s\n", err)
		os.Exit(1)
	}

	// Like `nil run`, a file inherits the capabilities of the nearest nil.json.
	// A standalone file with no manifest gets none: nilc runs bytecode, so it is
	// an execution path, and an execution path that silently grants everything
	// would undo the runner's enforcement.
	granted := declaredCapabilitiesFor(filename)

	// Compile
	bytecode, err := compileSource(string(source), granted)
	if err != nil {
		fmt.Printf("কম্পাইলেশন এরর: %s\n", err)
		os.Exit(1)
	}

	fmt.Println("✅ কম্পাইলেশন সফল!")
	fmt.Printf("📊 Bytecode সাইজ: %d বাইট, ধ্রুবক: %d টি\n",
		len(bytecode.Instructions), len(bytecode.Constants))
	fmt.Println("\n--- Disassembled Bytecode ---")
	fmt.Println(vm.Disassemble(bytecode.Instructions))

	// Execute
	fmt.Println("\n--- এক্সিকিউশন শুরু ---")
	machine := newMachine(bytecode, granted)
	if err := machine.Run(); err != nil {
		if denied, isDenied := capability.AsDenied(err); isDenied {
			fmt.Printf("❌ %s: %s\n", denied.DiagnosticCode(), denied.Error())
			fmt.Printf("   = help: %s\n", denied.Suggestion())
		} else {
			fmt.Printf("রানটাইম এরর: %s\n", err)
		}
		os.Exit(1)
	}
}

// newMachine installs the manifest's grants before execution.
//
// The VM treats a nil checker as "allow every native operation", which is
// exactly the wrong default for a tool that runs code from disk.
func newMachine(bytecode *compiler.Bytecode, granted []string) *vm.VM {
	machine := vm.New(bytecode)
	machine.CapabilityChecker = capability.GrantChecker(granted)
	return machine
}

func compileSource(source string, capabilities []string) (*compiler.Bytecode, error) {
	res := frontend.Check(source, frontend.Options{Capabilities: capabilities})
	if len(res.ParseErrors) != 0 {
		return nil, fmt.Errorf("parser errors:\n%s", strings.Join(res.ParseErrors, "\n"))
	}
	if !res.OK {
		msgs := make([]string, 0, len(res.Diagnostics))
		for _, d := range res.Diagnostics {
			if d.Severity == diagnostics.SeverityError {
				msgs = append(msgs, d.String())
			}
		}
		return nil, fmt.Errorf("type checking failed:\n%s", strings.Join(msgs, "\n"))
	}

	comp := compiler.New()
	if err := comp.Compile(res.Program); err != nil {
		return nil, err
	}

	return comp.Bytecode(), nil
}

// declaredCapabilitiesFor finds the nearest nil.json at or above a file and
// returns its declared capabilities, mirroring cmd/nil's lookup.
func declaredCapabilitiesFor(filePath string) []string {
	abs, err := filepath.Abs(filePath)
	if err != nil {
		abs = filePath
	}

	dir := filepath.Dir(abs)
	for {
		cfg, cfgErr := config.LoadConfig(dir)
		if cfgErr == nil && cfg != nil && len(cfg.Capabilities) > 0 {
			return cfg.Capabilities
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

func printUsage() {
	fmt.Println("nilc v0.1.0 - Dedicated Nilang Bytecode Compiler & Disassembler")
	fmt.Println("ব্যবহার: nilc <file.nil>")
	fmt.Println("Capabilities come from the nearest nil.json; without one, gated native calls are denied.")
	fmt.Println("উদাহরণ: nilc examples/hello-onuron/src/main.nil")
}
