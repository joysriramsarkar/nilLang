package main

import (
	"fmt"
	"os"

	"github.com/joysriramsarkar/nilLang/compiler/ast"
	"github.com/joysriramsarkar/nilLang/compiler/capability"
	"github.com/joysriramsarkar/nilLang/compiler/compiler"
	"github.com/joysriramsarkar/nilLang/compiler/diagnostics"
	"github.com/joysriramsarkar/nilLang/compiler/evaluator"
	"github.com/joysriramsarkar/nilLang/compiler/frontend"
	"github.com/joysriramsarkar/nilLang/compiler/object"
	"github.com/joysriramsarkar/nilLang/compiler/vm"
	"github.com/joysriramsarkar/nilLang/pkg/bundle"
	pkgcompiler "github.com/joysriramsarkar/nilLang/pkg/compiler"
)

func main() {
	defer checkExplorerExit()

	exePath, err := os.Executable()
	if err != nil {
		if len(os.Args) > 0 && os.Args[0] != "" {
			// PID 1 (initramfs): /proc is not mounted yet, so
			// os.Executable() (readlink /proc/self/exe) fails.
			// argv[0] holds the absolute path used to exec us.
			exePath = os.Args[0]
		} else {
			fmt.Fprintf(os.Stderr, "❌ Error finding executable path: %v\n", err)
			os.Exit(1)
		}
	}

	reader, err := bundle.OpenBundle(exePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ Error opening embedded NilLang application: %v\n", err)
		os.Exit(1)
	}
	defer reader.Close()

	// The bundle manifest is the application's capability declaration. It is
	// the only grant source a packaged app has: there is no nil.json next to an
	// installed .nilax, and a bundle that asks for nothing must therefore run
	// with no grants rather than with whatever the host happens to allow.
	granted := bundlePermissions(reader.GetManifest())

	// Prefer the compiled NABC bytecode: it is fully self-contained
	// (file-module imports are inlined at compile time), so the packaged
	// app runs from any directory without the original source tree.
	if bcBytes, err := reader.GetBytecode(); err == nil && len(bcBytes) > 0 {
		bytecode, err := pkgcompiler.DecodeBytecode(bcBytes)
		if err != nil {
			fmt.Fprintf(os.Stderr, "❌ Invalid NABC bytecode: %v\n", err)
			os.Exit(1)
		}
		if err := runBytecode(bytecode, granted); err != nil {
			reportRuntimeError(err)
		}
		return
	}

	// Fallback: execute embedded source (requires the source tree's
	// relative imports to resolve from the current directory).
	if srcBytes, err := reader.GetFile("src/main.nil"); err == nil {
		executeSource(string(srcBytes), granted)
		return
	}

	fmt.Fprintf(os.Stderr, "❌ No executable entry point found in bundle\n")
	os.Exit(1)
}

// bundlePermissions returns the capabilities a bundle is allowed to use.
//
// A missing manifest or a missing permissions list is treated as "none", not
// as "unrestricted". That is the fail-closed direction: an old bundle that
// predates the permission field loses access to gated operations until it is
// rebuilt with a declaration, instead of silently gaining every capability on
// the host.
func bundlePermissions(manifest *bundle.Manifest) []string {
	if manifest == nil {
		return nil
	}
	if len(manifest.Permissions) == 0 {
		return nil
	}
	out := make([]string, len(manifest.Permissions))
	copy(out, manifest.Permissions)
	return out
}

// newMachine builds the VM the packaged runner executes with.
//
// The capability checker is set unconditionally, not optional: the VM treats a
// nil checker as "allow every native operation", so leaving it unset here
// would make the packaged runner strictly more permissive than `nil run`.
func newMachine(bytecode *compiler.Bytecode, granted []string) *vm.VM {
	machine := vm.New(bytecode)
	machine.CapabilityChecker = capability.GrantChecker(granted)
	return machine
}

func runBytecode(bytecode *compiler.Bytecode, granted []string) error {
	return newMachine(bytecode, granted).Run()
}

func reportRuntimeError(err error) {
	if denied, isDenied := capability.AsDenied(err); isDenied {
		fmt.Fprintf(os.Stderr, "❌ %s: %s\n", denied.DiagnosticCode(), denied.Error())
		fmt.Fprintf(os.Stderr, "   = help: %s\n", denied.Suggestion())
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "❌ Runtime error: %v\n", err)
	os.Exit(1)
}

func executeSource(source string, granted []string) {
	program, syntaxErrors, typeErrors := parseAndCheck(source, granted)

	if len(syntaxErrors) > 0 {
		fmt.Fprintf(os.Stderr, "❌ Syntax errors:\n")
		for _, message := range syntaxErrors {
			fmt.Fprintf(os.Stderr, "   %s\n", message)
		}
		os.Exit(1)
	}
	if len(typeErrors) > 0 {
		fmt.Fprintln(os.Stderr, "❌ Type errors:")
		for _, message := range typeErrors {
			fmt.Fprintf(os.Stderr, "   %s\n", message)
		}
		os.Exit(1)
	}

	env := object.NewEnvironment()
	for name, builtin := range evaluator.Builtins {
		env.Set(name, builtin)
	}

	cliArgs := []object.Object{}
	for _, arg := range os.Args[1:] {
		cliArgs = append(cliArgs, &object.String{Value: arg})
	}
	env.Set("args", &object.Array{Elements: cliArgs})
	env.Set("ARGV", &object.Array{Elements: cliArgs})

	// The evaluator's builtins are gated at the call site too. Without this the
	// source fallback would bypass the manifest permissions the bytecode path
	// enforces.
	previousChecker := evaluator.GetCapabilityChecker()
	evaluator.SetCapabilityChecker(capability.GrantChecker(granted))
	defer func() { evaluator.SetCapabilityChecker(previousChecker) }()

	result := evaluator.Eval(program, env)
	if result != nil {
		if result.Type() == object.ERROR_OBJ {
			fmt.Fprintf(os.Stderr, "❌ Runtime error: %s\n", result.Inspect())
			os.Exit(1)
		}
		if intObj, ok := result.(*object.Integer); ok {
			if intObj.Value != 0 {
				os.Exit(int(intObj.Value))
			}
		}
	}
}

func parseAndCheck(source string, capabilities []string) (*ast.Program, []string, []string) {
	res := frontend.Check(source, frontend.Options{Capabilities: capabilities})
	if len(res.ParseErrors) > 0 {
		return res.Program, res.ParseErrors, nil
	}
	if res.OK {
		return res.Program, nil, nil
	}

	typeErrors := make([]string, 0, len(res.Diagnostics))
	for _, d := range res.Diagnostics {
		if d.Severity == diagnostics.SeverityError {
			typeErrors = append(typeErrors, d.String())
		}
	}
	return res.Program, nil, typeErrors
}
