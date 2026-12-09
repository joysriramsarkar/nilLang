# 🌟 Nilang (নীলাং) Programming Language

[![License: AGPL-3.0](https://img.shields.io/badge/License-AGPL_3.0-blue.svg)](LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.25+-00ADD8?logo=go)](https://golang.org)
[![Platform](https://img.shields.io/badge/Platform-Onuron%20OS%20%7C%20Linux%20%7C%20Windows-blue)](#)
[![Ecosystem](https://img.shields.io/badge/Ecosystem-Alap%20Framework-005A9C)](#)

> **"A modern, concurrent, and declarative programming language built specifically for the Alap Framework and Onuron OS."**

নীলাং (Nilang) হলো একটি শক্তিশালী, আধুনিক এবং ডিক্লারেটিভ প্রোগ্রামিং ভাষা যা **Alap Framework** এবং **Onuron OS** ইকোসিস্টেমের জন্য তৃণমূল থেকে তৈরি করা হয়েছে। এটি গো-এর সরলতা, রাস্টের পারফরম্যান্স ও নিরাপত্তা এবং ArkTS-এর মতো ডিক্লারেটিভ UI প্যারাডাইমের মেলবন্ধন।

---

## 🏛️ মূল বৈশিষ্ট্য (Core Highlights)

- 🎨 **Alap Declarative UI & Component Model**: `component`, `state`, `render`, `on`, `build`, এবং `emit` সহ event-driven state ও ANSI/HTML Page rendering।
- 🎬 **60 FPS Animation Engine**: ৩০টিরও বেশি বিল্ট-ইন ইজিং কার্ভ (Bounce, Elastic, Cubic, Back, Quad ইত্যাদি) এবং টাইমলাইন কি-ফ্রেমিং।
- ⚡ **GPU Renderer Foundation**: simulation ও backend abstractions; বাস্তব Vulkan/Direct3D/Metal command submission এখনো চলমান কাজ।
- 📡 **Distributed SoftBus Protocol**: Onuron OS ডিভাইসের মধ্যে জিরো-কনফিগ ল্যান ডিসকভারি, RPC মেসেজিং এবং ফাইল ট্রান্সফার।
- 📦 **.nilax Application Bundle & nilpkg Package Manager**: জিপ-ভিত্তিক কম্প্রেসড অ্যাপ বান্ডিল, সিগনেচার ভেরিফিকেশন এবং মাইক্রোসার্ভিস রেজিস্ট্রি সার্ভার।
- 🔐 **Ed25519 Package Signing (`nilkey`)**: ক্রিপ্টোগ্রাফিক কি-পেয়ার জেনারেশন, এনক্রিপ্টেড কি-স্টোর এবং প্যাকেজ সাইনিং।
- 🛠️ **Dual Execution Engine**:
  - **Tree-Walking Interpreter**: তাৎক্ষণিক ডেভেলপমেন্ট ও REPL-এর জন্য।
  - **Bytecode Compiler + Stack VM**: হাই-পারফরম্যান্স প্রোডাকশন এক্সিকিউশনের জন্য।

---

## 📂 রিপোজিটরি আর্কিটেকচার (Architecture)

```text
nilLang/
├── cmd/
│   ├── nil/              # অল-ইন-ওয়ান CLI (build, run, repl, init, fmt, render, check, verify, oracle, hir, mir)
│   ├── nil-runner/       # এমবেডেড বান্ডল রানটাইম ও স্ট্যান্ডঅ্যালন এক্সিকিউটেবল
│   ├── nilc/             # পিওর বাইটকোড কম্পাইলার ও ডিসঅ্যাসেম্বলার
│   ├── nilpkg/           # প্যাকেজ ম্যানেজার ক্লায়েন্ট
│   ├── nilpkg-server/    # প্যাকেজ রেজিস্ট্রি ও ড্যাশবোর্ড সার্ভার
│   ├── nilkey/           # Ed25519 ক্রিপ্টোগ্রাফিক কী ম্যানেজমেন্ট টুল
│   └── softbusd/         # ডিস্ট্রিবিউটেড সফটবাস নেটওয়ার্ক ডেমন
├── compiler/
│   ├── token/            # লেক্সিক্যাল টোকেন সংজ্ঞা
│   ├── lexer/            # UTF-8 স্ক্যানার, স্ট্রিং ইন্টারপোলেশন \(...)
│   ├── ast/              # নোড হায়ারার্কি ও অ্যাবস্ট্রাক্ট সিনট্যাক্স ট্রি
│   ├── parser/           # Pratt রিকার্সিভ ডিসেন্ট পার্সার
│   ├── types/            # অ্যাডভান্সড টাইপ সিস্টেম (Generics, Union, Effect, ADT)
│   ├── typecheck/        # স্ট্যাটিক টাইপচেকার ও ক্যাপাবিলিটি স্যান্ডবক্স
│   ├── hir/              # High-Level IR ও কনস্ট্যান্ট ফোল্ডিং অপ্টিমাইজার
│   ├── mir/              # Mid-Level IR (CFG, Basic Blocks, SSA Temporaries)
│   ├── wasm/             # WebAssembly (WASM binary + WAT text) জেনারেটর
│   ├── oracle/           # AI Compiler Oracle ও Verified Novelty পাইপলাইন
│   ├── diagnostics/      # এরর রিপোর্টিং, স্প্যান ও AI কারণ বিশ্লেষণ
│   ├── object/           # রানটাইম অবজেক্ট মডেল ও এনভায়রনমেন্ট
│   ├── evaluator/        # ট্রি-ওয়াকিং ইন্টারপ্রেটার ও স্ট্যান্ডার্ড বিল্ট-ইন
│   ├── code/             # বাইটকোড অপকোড ও ডিসঅ্যাসেম্বলার
│   ├── compiler/         # AST/MIR থেকে বাইটকোড কম্পাইলার ও সিম্বল টেবিল
│   └── vm/               # হাই-স্পিড স্ট্যাক-ভিত্তিক ভার্চুয়াল মেশিন
├── docs/
│   └── spec/             # ফর্মাল আর্কিটেকচার ও ল্যাঙ্গুয়েজ স্পেসিফিকেশন
├── pkg/
│   ├── alap/             # Alap ডিক্লারেটিভ UI, রাউটিং, স্টেট, ডাটা ও সার্ভার
│   ├── animation/        # ৩০+ ইজিং ফাংশন, কি-ফ্রেম ট্র্যাক, টাইমলাইন ইঞ্জিন
│   ├── gpu/              # ভলকান/ওপেনজিএল জিপিইউ ব্যাকএন্ড ও শেডার পাইপলাইন
│   ├── bundle/           # .nilax অ্যাপ বান্ডিল বিল্ডার ও রিডার
│   ├── config/           # nil.json প্রজেক্ট কনফিগারেশন ম্যানেজার
│   ├── nilpkg/           # ডিপেনডেন্সি রেজলভার, ভেরিফায়ার ও ইনস্টলার
│   ├── registry/         # এইচটিটিপি রেজিস্ট্রি স্টোরেজ ও এপিআই
│   ├── signing/          # Ed25519 ডিজিটাল সাইনিং ও কি-স্টোর
│   └── softbus/          # Onuron SoftBus পিয়ার ডিসকভারি ও আরপিসি
├── runtime/
│   └── vm/
│       ├── bridge_cgo.go    # Onuron OS / Linux Rust FFI ব্রিজ
│       ├── bridge_nocgo.go  # ক্রস-প্ল্যাটফর্ম পিওর গো ফলব্যাক ব্রিজ
│       └── native/          # হাই-পারফরম্যান্স নেটিভ রাস্ট লাইব্রেরি
├── examples/
│   ├── hello-onuron/     # সম্পূর্ণ .nilax বান্ডিল প্রজেক্ট উদাহরণ
│   ├── todo-alap/        # Alap স্টেট মডেল ও রিঅ্যাক্টিভ টাস্ক ম্যানেজার
│   ├── data-science/     # ডেটাসেট ট্রান্সফর্ম ও মেশিন লার্নিং পাইপলাইন
│   ├── server-service/   # আলট্রা-ফাস্ট রেস্ট মাইক্রোসার্ভিস আর্কিটেকচার
│   ├── ui-counter/       # Alap UI স্টেট ও কাউন্টার উদাহরণ
│   ├── animation-demo/   # জিপিইউ ইজিং অ্যানিমেশন উদাহরণ
│   ├── softbus-chat/     # সফটবাস ডিস্ট্রিবিউটেড মেসেজিং উদাহরণ
│   └── unified-entity/   # আল্যাপ ইউনিফাইড ডাটাবেস ও এপিআই স্কিমা
├── syntaxes/
│   └── nilang.tmLanguage.json  # VS Code ও টেক্সটমেট সিনট্যাক্স হাইলাইটিং
└── .github/
    └── languages.yml     # গিটহাব লিঙ্গুইস্ট ভাষা স্বীকৃতি
```

---

## 🚀 দ্রুত শুরু (Quick Start)

### ১. বাইনারি কম্পাইল করুন

সবগুলো বাইনারি (`nil`, `nilc`, `nilpkg`, `nilpkg-server`, `nilkey`, `softbusd`) একবারে কম্পাইল করার জন্য:

#### অপশন ১: লোকাল `bin/` ফোল্ডারে বিল্ড (এক কমান্ডেই সব)
```bash
# সব CLI টুল এক কমান্ডে তৈরি করুন
go build -o bin/ ./cmd/...

# অথবা উইন্ডোজে সরাসরি বিল্ড স্ক্রিপ্ট চালান:
.\build.bat

# অথবা Linux/macOS-এ:
make
```

#### অপশন ২ (প্রস্তাবিত): গ্লোবাল ইনস্টলেশন
যাতে টার্মিনালের যেকোনো জায়গা থেকে সরাসরি `nil`, `nilc` ইত্যাদি রান করতে পারেন:
```bash
go install ./cmd/...
```
*(এটি সরাসরি Go-এর বিন ডিরেক্টরিতে সব টুল ইনস্টল করে দেবে, ফলে কোনো পাথ উল্লেখ ছাড়াই সরাসরি কমান্ডগুলো কাজ করবে)*

---

### ২. প্রথম নীলাং প্রোগ্রাম চালান

**যদি `go install` (গ্লোবাল) করে থাকেন:**
```bash
# সরাসরি স্ক্রিপ্ট রান করুন (ট্রি-ওয়াকিং ইন্টারপ্রেটার)
nil run examples/hello-onuron/src/main.nil

# হাই-স্পিড বাইটকোড ভার্চুয়াল মেশিনে রান করুন
nil run examples/hello-onuron/src/main.nil -vm

# ইন্টারঅ্যাক্টিভ REPL চালু করুন
nil repl
```

**অথবা লোকাল `bin/` থেকে চালাতে:**
```bash
# Windows (PowerShell / CMD):
.\bin\nil.exe run examples/hello-onuron/src/main.nil
.\bin\nil.exe run examples/hello-onuron/src/main.nil -vm
.\bin\nil.exe repl

# Linux / macOS:
./bin/nil run examples/hello-onuron/src/main.nil
./bin/nil run examples/hello-onuron/src/main.nil -vm
./bin/nil repl
```

---

## 💻 ভাষা ও সিনট্যাক্স (Language Syntax)

### ভ্যারিয়েবল ও টাইপস (Variables & Types)

```nil
let message = "নমস্কার, Onuron OS!";
let count = 42;
let pi = 3.14159;
let isActive = true;
let fruits = ["আম", "জাম", "লিচু"];
let user = {"name": "জয়শ্রীরাম", "role": "Developer"};
```

### স্ট্রিং ইন্টারপোলেশন (String Interpolation)

```nil
let author = "Joysriram Sarkar";
let release = "1.0.0";
puts("Nilang v\(release) created by \(author)!");
```

### ফাংশন ও ক্লোজার (Functions & Closures)

```nil
let makeMultiplier = fn(factor) {
    return fn(n) {
        return n * factor;
    };
};

let double = makeMultiplier(2);
puts("5 * 2 = \(double(5))"); // 10
```

### লুপ ও কন্ট্রোল ফ্লো (Loops & Control Flow)

```nil
let i = 0;
while (i < 5) {
    puts("Iteration: \(i)");
    i = i + 1;
}
```

---

## 📦 প্রজেক্ট বিল্ড ও .nilax বান্ডিল

একটি নীলাং প্রজেক্টের রুটে থাকে `nil.json`:

```json
{
  "name": "my-app",
  "version": "1.0.0",
  "author": "Your Name",
  "entry": "src/main.nil",
  "targets": ["onuron", "linux"]
}
```

প্রজেক্ট বিল্ড করতে:

```bash
nil build
```

এটি আপনার সোর্স কোডকে বাইটকোডে কম্পাইল করে সব রিসোর্স ও ম্যানিফেস্ট সহ `build/my-app-1.0.0.nilax` বান্ডিল তৈরি করবে।

নির্ভরতাগুলো পিন করতে (ইনস্টল করা প্যাকেজ বা local registry index থেকে exact version + checksum):

```bash
nil lock            # nil.lock তৈরি করে (installed → local registry index)
nil lock --registry=https://registry.nilang.dev   # remote registry থেকেও resolve করে
nil build --frozen  # lockfile না মিললে বিল্ড বন্ধ করে
```

---

## 🎮 Game / Android / Engine Ready

Nilang এখন Android APK, Godot, Unity, এবং Unreal workflow-এর জন্য game scaffold তৈরি করতে পারে:

```bash
nil game init my-game --engine all
cd my-game
nil game doctor
nil build android
```

রেডি reference project দেখুন: `examples/game-starter/`।

Engine workflow-তে `.nilax` bundle-টাই portable game-logic artifact:

- **Android**: `nil build android` সরাসরি APK তৈরি করে (সিস্টেমে Android SDK `apksigner` থাকলে স্বয়ংক্রিয়ভাবে Debug-Signed হয়, অন্যথায় আনসাইন্ড হিসেবে তৈরি হয়)।
- **Godot**: `engine/godot/` GDExtension seed ও `nilang_bridge.gd` দেয়।
- **Unity**: `engine/unity/` package seed, `NilangBehaviour.cs`, এবং bridge boundary দেয়।
- **Unreal**: `engine/unreal/` plugin descriptor, module, এবং bridge header/source দেয়।

আরো বিস্তারিত: `docs/GAME_ENGINE_READY.md`।

---

## 🔐 প্যাকেজ সাইনিং (`nilkey`)

Ed25519 ক্রিপ্টোগ্রাফিক কী জেনারেট এবং বান্ডিল সাইন করুন:

```bash
# ডেভেলপার কি-পেয়ার তৈরি করুন (পাসওয়ার্ড ইন্টারঅ্যাক্টিভ প্রম্পটে দিতে হবে; কমান্ড লাইনে -password=... দেবেন না)
nilkey generate -name="Joyshriram" -email="joy@onuron.org"

# .nilax প্যাকেজ সাইন করুন (পাসওয়ার্ড ইন্টারঅ্যাক্টিভ প্রম্পটে দিতে হবে)
nilkey sign build/hello-onuron-1.0.0.nilax

# সাইন ভেরিফাই করুন
nilkey verify build/hello-onuron-1.0.0.nilax
```

---

## 🛒 প্যাকেজ ম্যানেজার (`nilpkg`) & রেজিস্ট্রি

```bash
# প্যাকেজ ভেরিফাই করুন (production-এ signature বাধ্যতামূলক)
nilpkg verify build/hello-onuron-1.0.0.nilax --require-signature

# লোকাল প্যাকেজ ইনস্টল করুন
nilpkg install build/hello-onuron-1.0.0.nilax

# registry থেকে ইনস্টল করুন (local index → remote API fallback)
nilpkg install alap/web

# শুধু development-এ unsigned প্যাকেজ
nilpkg install build/dev.nilax --allow-unsigned

# ইনস্টলড প্যাকেজ তালিকা
nilpkg list

# রেজিস্ট্রি সার্ভার চালু করুন (পোর্ট ৮০৮০)
nilpkg-server
```

বেঞ্চমার্ক (execution time + allocations):

```bash
make bench     # go test -bench . -benchmem ./bench
```


---

## 🎨 Alap Declarative UI & 60 FPS Animation

Alap UI কম্পোনেন্ট ANSI কনসোল অথবা ব্রাউজার প্রিভিউতে রেন্ডার করতে:

```bash
nil render
nil render examples/ui-counter/src/main.nil --event increment
nil dev examples/ui-counter/src/main.nil
```

আউটপুট প্রিভিউ হিসেবে `build/preview.html` জেনারেট হবে।
`nil dev` declarative button action server-এ dispatch করে state update ও browser rerender চালায়।
প্রতিটি browser cookie session একটি স্বাধীন component instance পায়; ৩০ মিনিট নিষ্ক্রিয় থাকলে
session state expire হয়। Button-এর `payload` metadata `on event(payload)` handler-এ nested
hash/list/scalar হিসেবে পৌঁছায়। Incremental DOM patching এখনো বাস্তবায়িত নয়।

---

## 📡 Onuron SoftBus ডিস্ট্রিবিউটেড মেসেজিং

লোকাল নেটওয়ার্কে SoftBus ডেমন চালু করুন:

```bash
softbusd -id="onuron-pc-01" -port=9000
```

সফটবাস ডেমন পিয়ার ডিসকভারি, ফাইল ট্রান্সফার এবং আরপিসি রিকোয়েস্ট পরিচালনা করবে।

## 🧠 AI Compiler Oracle, IR ও WebAssembly টুলচেন

নীলাং কম্পাইলার টুলচেনে যুক্ত হয়েছে আধুনিক ইন্টারমিডিয়েট রিপ্রেজেন্টেশন (IR), এআই ওরাকল এবং ওয়েবাসেম্বলি সাপোর্ট:

### ১. High-Level Intermediate Representation (HIR)
সিনট্যাক্স ট্রি থেকে টাইপ-ইনফার্ড হাই-লেভেল ইন্টারমিডিয়েট রিপ্রেজেন্টেশন এবং কনস্ট্যান্ট ফোল্ডিং দেখতে:
```bash
nil hir examples/hello-onuron/src/main.nil
```

### ২. Mid-Level Intermediate Representation (MIR / CFG)
কন্ট্রোল-ফ্লো গ্রাফ (Basic Blocks, Terminating Branches, SSA Temporaries) বিশ্লেষণ করতে:
```bash
nil mir examples/hello-onuron/src/main.nil
```

### ৩. WebAssembly (WASM) ব্রাউজার বিল্ড (Experimental)
সরাসরি ব্রাউজারে রানযোগ্য `.wasm` বাইনারি, `.wat` টেক্সট রিপ্রেজেন্টেশন এবং আধুনিক HTML টেস্ট-হারনেস তৈরি করতে:
```bash
nil build wasm
```
> **নোট:** WASM ব্যাকএন্ড বর্তমানে পরীক্ষামূলক (`experimental`)। সংখ্যা, স্ট্রিং, তালিকা, হ্যাশ, ক্লোজার, ম্যাচ/এনাম, Optional/Result, রিঅ্যাক্টিভ প্রিমিটিভ এবং সম্পূর্ণ কন্ট্রোল-ফ্লো সমর্থিত — শেয়ার্ড কনফরম্যান্স করপাসের **২৫৯টি non-error প্রোগ্রামের ২৫৯টিই** Node হোস্টে একমত। সীমা: `task`/`await`, কম্পোনেন্ট, FFI এবং linear-memory GC — বিস্তারিত `docs/spec/WASM.md`-এ।

### ৪. AI ওরাকল ও হ্যালুসিনেশন প্রতিরোধ
AI মডেল ও ডেভেলপারদের নির্ভুল গ্রাউন্ড-ট্রুথ টাইপ ও সিম্বল রিফ্লেকশন প্রদান করতে:
```bash
# সব টাইপ ও বিল্ট-ইন ফাংশন তালিকা দেখুন
nil oracle list-types
nil oracle list-functions

# নির্দিষ্ট সিম্বল ও ইফেক্ট পরীক্ষা করুন
nil oracle inspect puts

# এক্সপ্রেশন স্ট্যাটিক ভ্যালিডেশন চেক করুন
nil oracle check "let x = 10 + 20;"
```

### ৫. Verified Novelty ও আর্কিটেকচারাল চেক
```bash
# প্রজেক্ট ও ক্যাপাবিলিটি সিকিউরিটি স্যান্ডবক্স চেক করুন
nil check

# ৬-ধাপের Verified Novelty পাইপলাইন চালান
nil verify
```

---

## 🧪 টেস্ট সুইট চালানো (Running Tests)

সম্পূর্ণ রিপোজিটরির সব টেস্ট চালান:

```bash
go test ./...
```

সবগুলো কোর মডিউল (Lexer, Parser, Evaluator, VM, Bundle, Signing, Animation) ১০০% টেস্ট পাস করে।

> **টুলচেইন নির্ভরতা নোট:** AOT কম্পাইলার ও FFI টেস্টগুলো (`compiler/aot`, `tests/ffi`, `tests/conformance`) সিস্টেমের `clang`/`llc` (LLVM অ্যাসেম্বলার) এবং সি লিঙ্কার ব্যবহার করে। যে মেশিনে Clang ইনস্টল নেই, সেখানে টেস্ট রানার স্বয়ংক্রিয়ভাবে ওই টেস্টগুলোকে স্কিপ (`SKIP`) করবে। સંપૂર્ણ AOT টেস্ট চালাতে Clang (LLVM 15+) ইনস্টল করুন।

---

## 📜 লাইসেন্স (License)

Nilang Programming Language is licensed under the [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE).
Created with passion by Joysriram Sarkar for **Alap Framework** & **Onuron OS**.
