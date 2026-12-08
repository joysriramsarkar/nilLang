package main

import (
	"fmt"
	"os"
	"strings"

	pkgcompiler "github.com/joysriramsarkar/nilLang/pkg/compiler"
)

const (
	VERSION = "0.1.0"
	BANNER  = `
╔══════════════════════════════════════════════════╗
║                                                  ║
║   ███╗   ██╗██╗██╗     █████╗ ███╗   ██╗ ███╗  ║
║   ████╗  ██║██║██║    ██╔══██╗████╗  ██║██╔══╝  ║
║   ██╔██╗ ██║██║██║    ███████║██╔██╗ ██║██║  ███║
║   ██║╚██╗██║██║██║    ██╔══██║██║╚██╗██║██║   ║
║   ██║ ╚████║██║██████╗██║  ██║██║ ╚████║╚██████║
║   ╚═╝  ╚═══╝╚═╝╚═════╝╚═╝  ╚═╝╚═╝  ╚═══╝ ╚═════╝
║                                                  ║
║   Nilang Compiler & Build System                 ║
║   Powered by Alap Framework • Onuron OS          ║
║                                                  ║
╚══════════════════════════════════════════════════╝
`
)

func main() {
	if len(os.Args) < 2 {
		cmdRepl()
		return
	}

	command := os.Args[1]

	// If argument ends in .nil, run it directly
	if strings.HasSuffix(command, ".nil") {
		runDirectFile(command, false, declaredCapabilitiesFor(command), pkgcompiler.BackendFromArgs(os.Args[2:]) == pkgcompiler.BackendMir)
		return
	}

	switch command {
	case "build":
		cmdBuild()
	case "native":
		cmdNative()
	case "header":
		cmdHeader(os.Args[2:])
	case "run":
		cmdRun()
	case "init", "create":
		cmdInit()
	case "update":
		cmdUpdate()
	case "add":
		cmdAdd()
	case "lock":
		cmdLock()
	case "profile":
		cmdProfile()
	case "game":
		cmdGame()
	case "check", "ai":
		cmdCheck()
	case "lint":
		cmdLint()
	case "verify":
		cmdVerify()
	case "oracle":
		cmdOracle()
	case "doc":
		cmdDoc()
	case "mir":
		cmdMIR()
	case "hir":
		cmdHIR()
	case "fmt":
		cmdFmt()
	case "clean":
		cmdClean()
	case "render":
		cmdRender()
	case "dev":
		cmdDev()
	case "routes":
		cmdRoutes()
	case "db":
		cmdDB()
	case "repl":
		cmdRepl()
	case "dap":
		cmdDAP()
	case "version", "-v", "--version":
		fmt.Printf("Nilang Compiler v%s\n", VERSION)
		fmt.Println("Alap Framework • Onuron OS")
	case "help", "-h", "--help":
		printUsage()
	default:
		if runProjectScript(command) {
			return
		}
		fmt.Fprintf(os.Stderr, "❌ অজানা কমান্ড: %s\n\n", command)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Print(BANNER)
	fmt.Printf("Nilang Compiler & Alap Toolchain v%s\n\n", VERSION)
	fmt.Println("ব্যবহার: nil <কমান্ড> [অপশন]")
	fmt.Println()
	fmt.Println("কমান্ড:")
	fmt.Println("  init [name] [--profile <p>] নতুন নীলাং প্রজেক্ট তৈরি করুন (বা nil create)")
	fmt.Println("  create [name]              ইন্টারেক্টিভভাবে প্রজেক্ট স্ক্যাফোল্ড করুন")
	fmt.Println("  update                     Nilang কম্পাইলার ও টুলচেইন সর্বশেষ ভার্সনে আপডেট করুন")
	fmt.Println("  add <package>              Alap ইকোসিস্টেম প্যাকেজ যোগ করুন (যেমন: alap/web)")
	fmt.Println("  lock                       ইনস্টল করা প্যাকেজ থেকে nil.lock তৈরি করুন")
	fmt.Println("  profile [list|inspect]     NilLang রানটাইম প্রোফাইল ও ক্যাপাবিলিটি দেখুন")
	fmt.Println("  game [init|doctor|engines] Android, Godot, Unity, Unreal গেম scaffolding ও readiness check")
	fmt.Println("  check [path] [--ci]        ক্যাপাবিলিটি ও AI ওরাকল ভ্যালিডেশন চেক করুন (--ci: warning-এ ব্যর্থ)")
	fmt.Println("  lint [path]                লিন্ট রুল সেট চালান (LINT001–LINT003)")
	fmt.Println("  verify [component]         Verified Novelty পাইপলাইন চালান")
	fmt.Println("  oracle [subcommand]        AI কম্পাইলার ওরাকল ও গ্রাউন্ড-ট্রুথ (list-types, list-functions, inspect, check)")
	fmt.Println("  doc [name] [--json]        API রেফারেন্স: বিল্ট-ইন/টাইপ/std মডিউল (Markdown বা JSON)")
	fmt.Println("  hir [file.nil]             হাই-লেভেল ইন্টারমিডিয়েট রিপ্রেজেন্টেশন (HIR) দেখুন")
	fmt.Println("  mir [file.nil]             মিড-লেভেল ইন্টারমিডিয়েট রিপ্রেজেন্টেশন (MIR / CFG) দেখুন")
	fmt.Println("  build [target|-allos]      টার্গেট ওএস (linux, windows, macos, onuron, android, wasm, web) বা -allos এর জন্য বিল্ড করুন")
	fmt.Println("  native <file.nil> [-o out] সীমিত integer NilLang প্রোগ্রামকে host machine code-এ কম্পাইল করুন")
	fmt.Println("  run [file] [-vm]           প্রজেক্ট বা .nil ফাইল রান করুন")
	fmt.Println("  dev [file.nil] [--port 8080] Alap UI live server ও event rerender loop চালান")
	fmt.Println("  routes                     নিবন্ধিত সমস্ত Radix Tree HTTP রাউট টেবিল দেখুন")
	fmt.Println("  db [migrate|rollback]      এন্টারপ্রাইজ ডেটাবেস মাইগ্রেশন চালান")
	fmt.Println("  render [file.nil] [--event <name>] Alap UI render করুন; event dispatch করে reactive preview নিন")
	fmt.Println("  repl                       ইন্টারঅ্যাক্টিভ REPL চালু করুন")
	fmt.Println("  dap <file.nil>             ডিবাগ অ্যাডাপ্টার প্রোটোকল (DAP) সার্ভার চালু করুন")
	fmt.Println("  fmt                        কোড ফরম্যাট করুন")
	fmt.Println("  clean                      বিল্ড আর্টিফ্যাক্ট মুছে ফেলুন")
	fmt.Println("  version                    ভার্সন তথ্য দেখুন")
	fmt.Println("  help                       এই সাহায্য বার্তা দেখুন")
	fmt.Println()
	fmt.Println("উদাহরণ:")
	fmt.Println("  nil init my-web-app --profile web")
	fmt.Println("  nil game init my-game --engine all")
	fmt.Println("  nil game doctor")
	fmt.Println("  nil build linux            # Linux 64-bit এক্সেকিউটেবল তৈরি করুন")
	fmt.Println("  nil build windows          # Windows .exe এক্সেকিউটেবল তৈরি করুন")
	fmt.Println("  nil build macos            # macOS (Apple Silicon + Intel) এক্সেকিউটেবল তৈরি করুন")
	fmt.Println("  nil build wasm             # WebAssembly ও ব্রাউজার রানটাইম তৈরি করুন")
	fmt.Println("  nil build -allos           # সমস্ত অপারেটিং সিস্টেমের জন্য একযোগে এক্সেকিউটেবল তৈরি করুন")
	fmt.Println("  nil oracle list-functions  # সমস্ত বিল্ট-ইন মেথড ও ইফেক্ট দেখুন")
	fmt.Println("  nil render")
	fmt.Println("  nil run")
}
