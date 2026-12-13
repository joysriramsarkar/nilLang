/* NilLang WebAssembly runtime bridge (nil_runtime.js).
 *
 * This file is the host half of a NilLang WASM module. The module imports the
 * `env.nil_*` functions below, exports linear `memory`, `main`, the closure
 * dispatcher `__nil_invoke` and the ABI marker `__nil_abi`, and this script
 * implements the tagged value runtime those imports name.
 *
 * The value word is the same one the C runtime calls NilValue: three low bits
 * carry the kind, the rest the payload. Integers are inline when their low
 * three bits are clear; otherwise they live in a box on the host heap. Strings,
 * arrays, maps, closures, cells, Optionals and Results are host objects named
 * by pointer words. Keeping the heap in the host is what lets the WASM module
 * stay a real module of the program's control flow without also embedding an
 * allocator and a collector; docs/spec/WASM.md is the contract.
 *
 * It has no dependencies and tolerates both browsers and Node: every
 * browser-only surface is feature-checked before use.
 *
 * Usage:
 *
 *   <script src="nil_runtime.js"></script>
 *   <script>
 *     NilRuntime.mount("#nil-app");
 *     WebAssembly.instantiateStreaming(fetch("app.wasm"),
 *       NilRuntime.makeImportObject()).then(({instance}) => {
 *       NilRuntime.attach(instance);
 *       NilRuntime.log("result: " + NilRuntime.inspect(instance.exports.main()));
 *     });
 *   </script>
 */
(function (global) {
  "use strict";

  var decoder =
    typeof TextDecoder !== "undefined" ? new TextDecoder("utf-8") : null;
  var encoder =
    typeof TextEncoder !== "undefined" ? new TextEncoder("utf-8") : null;

  /* -- tagged words ------------------------------------------------ */

  var TAG_MASK = 7n;
  var TAG_NIL = 0n;
  var TAG_FALSE = 1n;
  var TAG_TRUE = 2n;
  var TAG_INT = 3n;
  var TAG_PTR = 4n;
  var WASM_ABI = 2;

  var NIL = 0n;
  var FALSE = 1n;
  var TRUE = 2n;

  function asInt64(value) {
    return BigInt.asIntN(64, BigInt(value));
  }

  function wordOfInt(value) {
    var v = asInt64(value);
    if ((v & TAG_MASK) === 0n) {
      return v | TAG_INT;
    }
    return ptr({ k: "int", v: v });
  }

  function wordOfFloat(value) {
    return ptr({ k: "float", v: Number(value) });
  }

  function wordOfBool(value) {
    return value ? TRUE : FALSE;
  }

  function wordOfString(value) {
    return ptr({ k: "str", v: String(value) });
  }

  function wordOfArray(items) {
    return ptr({ k: "arr", v: items || [] });
  }

  function wordOfMap(entries) {
    return ptr({ k: "map", v: entries || new Map() });
  }

  function wordOfOptional(has, value) {
    return ptr({ k: "opt", has: !!has, v: value || NIL });
  }

  function wordOfResult(ok, value) {
    return ptr({ k: "res", ok: !!ok, v: value || NIL });
  }

  function tagOf(word) {
    return BigInt(word) & TAG_MASK;
  }

  function isPtr(word) {
    return tagOf(word) === TAG_PTR;
  }

  function isNil(word) {
    return word === NIL;
  }

  /* -- heap -------------------------------------------------------- */

  /*
   * _heap is an arena. Every value a program allocates is appended and lives
   * for the run; the host has no way to see the module's roots, so it cannot
   * reclaim. Short-lived programs (the browser page's main, a conformance
   * case) are the target. A long-running server should reset by re-instantiating
   * the module. This limit is stated rather than hidden.
   */
  var _heap = [undefined];

  function ptr(object) {
    _heap.push(object);
    return (BigInt(_heap.length - 1) << 3n) | TAG_PTR;
  }

  function objectOf(word) {
    if (!isPtr(word)) return null;
    var index = Number(BigInt(word) >> 3n);
    return _heap[index] || null;
  }

  function kindOf(word) {
    var tag = tagOf(word);
    if (tag === TAG_NIL) return "nil";
    if (tag === TAG_FALSE || tag === TAG_TRUE) return "bool";
    if (tag === TAG_INT) return "int";
    var object = objectOf(word);
    return object ? object.k : "unknown";
  }

  function intValueOf(word) {
    var tag = tagOf(word);
    if (tag === TAG_INT) {
      return asInt64(BigInt(word) & ~TAG_MASK);
    }
    var object = objectOf(word);
    if (object && object.k === "int") return object.v;
    return null;
  }

  function floatValueOf(word) {
    var object = objectOf(word);
    if (object && object.k === "float") return object.v;
    var integer = intValueOf(word);
    return integer === null ? null : Number(integer);
  }

  function isInt(word) {
    return intValueOf(word) !== null;
  }

  function isFloat(word) {
    var object = objectOf(word);
    return !!(object && object.k === "float");
  }

  function isNumber(word) {
    return isInt(word) || isFloat(word);
  }

  function truthy(word) {
    var tag = tagOf(word);
    if (tag === TAG_NIL || tag === TAG_FALSE) return false;
    if (tag === TAG_TRUE) return true;
    if (tag === TAG_INT) return intValueOf(word) !== 0n;
    var object = objectOf(word);
    if (!object) return false;
    switch (object.k) {
      case "str":
        return object.v.length > 0;
      case "arr":
      case "rarr":
        return object.v.length > 0;
      case "map":
      case "store":
        return object.v.size > 0;
      case "float":
        return object.v !== 0 && object.v === object.v;
      default:
        return true;
    }
  }

  function truthyWord(word) {
    return truthy(word) ? 1n : 0n;
  }

  /* -- rendering --------------------------------------------------- */

  function formatFloat(value) {
    if (Object.is(value, -0)) return "-0";
    // Go's %g spelling, which every engine's renderer is specified to match
    // (runtime/core/src/output.c): +Inf / -Inf, not JavaScript's Infinity.
    if (value === Infinity) return "+Inf";
    if (value === -Infinity) return "-Inf";
    return String(value);
  }

  function inspect(word) {
    var tag = tagOf(word);
    if (tag === TAG_NIL) return "null";
    if (tag === TAG_FALSE) return "false";
    if (tag === TAG_TRUE) return "true";
    if (tag === TAG_INT) return intValueOf(word).toString();
    var object = objectOf(word);
    if (!object) return "null";
    switch (object.k) {
      case "int":
        return object.v.toString();
      case "float":
        return formatFloat(object.v);
      case "str":
        return object.v;
      case "arr":
      case "rarr":
        return "[" + object.v.map(inspect).join(", ") + "]";
      case "map": {
        var pairs = [];
        object.v.forEach(function (entry) {
          pairs.push(inspect(entry.key) + ": " + inspect(entry.value));
        });
        return "{" + pairs.join(", ") + "}";
      }
      case "store": {
        var stored = [];
        object.v.forEach(function (entry) {
          stored.push(inspect(entry.key) + ": " + inspect(entry.value));
        });
        return "{" + stored.join(", ") + "}";
      }
      case "opt":
        return object.has ? "Some(" + inspect(object.v) + ")" : "None";
      case "res":
        return object.ok
          ? "Ok(" + inspect(object.v) + ")"
          : "Err(" + inspect(object.v) + ")";
      case "cell":
        return inspect(object.v);
      case "fn":
        return "fn";
      case "signal":
      case "future":
        return inspect(object.v);
      default:
        return "object";
    }
  }

  /* -- equality and arithmetic ------------------------------------- */

  function sameWord(left, right) {
    return BigInt(left) === BigInt(right);
  }

  function scalarEqual(left, right) {
    if (isNumber(left) && isNumber(right)) {
      return numberEqual(left, right);
    }
    if (kindOf(left) !== kindOf(right)) return false;
    if (kindOf(left) === "nil") return true;
    if (kindOf(left) === "str") return inspect(left) === inspect(right);
    if (kindOf(left) === "bool") return tagOf(left) === tagOf(right);
    return sameWord(left, right);
  }

  function numberEqual(left, right) {
    if (isInt(left) && isInt(right)) {
      return intValueOf(left) === intValueOf(right);
    }
    return floatValueOf(left) === floatValueOf(right);
  }

  function equal(left, right) {
    var lk = kindOf(left);
    var rk = kindOf(right);
    if (lk === "str" || rk === "str") {
      return inspect(left) === inspect(right);
    }
    if (isNumber(left) && isNumber(right)) {
      return numberEqual(left, right);
    }
    if (lk !== rk) return false;
    if (lk === "nil") return true;
    if (lk === "bool") return tagOf(left) === tagOf(right);
    return sameWord(left, right);
  }

  function typeError(operation, left, right) {
    throw new Error(
      "cannot " + operation + ": " + typeName(left) + " and " + typeName(right),
    );
  }

  function typeName(word) {
    var kind = kindOf(word);
    switch (kind) {
      case "nil":
        return "null";
      case "int":
        return "integer";
      case "float":
        return "float";
      case "bool":
        return "bool";
      case "str":
        return "string";
      case "arr":
      case "rarr":
        return "array";
      case "map":
      case "store":
        return "map";
      case "opt":
        return "optional";
      case "res":
        return "result";
      case "fn":
        return "function";
      case "cell":
        return "cell";
      case "signal":
        return "signal";
      case "future":
        return "future";
      default:
        return "object";
    }
  }

  // engineTypeName mirrors object.Object.Type() in the two Go engines. The
  // language's `type` builtin exposes those names, not the host's internal
  // spelling.
  function engineTypeName(word) {
    switch (kindOf(word)) {
      case "nil":
        return "NULL";
      case "bool":
        return "BOOLEAN";
      case "int":
        return "INTEGER";
      case "float":
        return "FLOAT";
      case "str":
        return "STRING";
      case "arr":
        return "ARRAY";
      case "map":
      case "store":
      // A reactive signal or reactive array is a hash handle in both Go
      // engines (the evaluator builds one *object.Hash per handle), so
      // `type(...)` answers HASH there and must answer HASH here.
      case "rarr":
      case "signal":
        return "HASH";
      case "future":
        return "FUTURE";
      case "opt":
        return "OPTIONAL";
      case "res":
        return "RESULT";
      case "fn":
        return "FUNCTION";
      case "cell":
        return "CAPTURE_CELL";
      default:
        return "OBJECT";
    }
  }

  /* arithmetic dispatch: integer with integer stays integer, anything with a
   * float becomes a float. */
  function numericBinary(operation, left, right, fnInt, fnFloat) {
    if (!isNumber(left) || !isNumber(right)) {
      typeError(operation, left, right);
    }
    if (isInt(left) && isInt(right)) {
      return fnInt(intValueOf(left), intValueOf(right));
    }
    return fnFloat(floatValueOf(left), floatValueOf(right));
  }

  function add(left, right) {
    if (kindOf(left) === "str" || kindOf(right) === "str") {
      return wordOfString(inspect(left) + inspect(right));
    }
    return numericBinary(
      "add",
      left,
      right,
      function (a, b) {
        return wordOfInt(a + b);
      },
      function (a, b) {
        return wordOfFloat(a + b);
      },
    );
  }

  function subtract(left, right) {
    return numericBinary(
      "subtract",
      left,
      right,
      function (a, b) {
        return wordOfInt(a - b);
      },
      function (a, b) {
        return wordOfFloat(a - b);
      },
    );
  }

  function multiply(left, right) {
    return numericBinary(
      "multiply",
      left,
      right,
      function (a, b) {
        return wordOfInt(a * b);
      },
      function (a, b) {
        return wordOfFloat(a * b);
      },
    );
  }

  function divide(left, right) {
    return numericBinary(
      "divide",
      left,
      right,
      function (a, b) {
        if (b === 0n) throw new Error("division by zero");
        return wordOfInt(a / b);
      },
      function (a, b) {
        return wordOfFloat(a / b);
      },
    );
  }

  function modulo(left, right) {
    return numericBinary(
      "modulo",
      left,
      right,
      function (a, b) {
        if (b === 0n) throw new Error("modulo by zero");
        return wordOfInt(a % b);
      },
      function (a, b) {
        if (b === 0) throw new Error("modulo by zero");
        return wordOfFloat(a % b);
      },
    );
  }

  function compare(operation, left, right) {
    var lk = kindOf(left);
    var rk = kindOf(right);
    if (lk === "str" && rk === "str") {
      var a = inspect(left);
      var b = inspect(right);
      switch (operation) {
        case "lt":
          return a < b;
        case "le":
          return a <= b;
        case "gt":
          return a > b;
        case "ge":
          return a >= b;
      }
    }
    if (isNumber(left) && isNumber(right)) {
      if (isInt(left) && isInt(right)) {
        var ai = intValueOf(left);
        var bi = intValueOf(right);
        switch (operation) {
          case "lt":
            return ai < bi;
          case "le":
            return ai <= bi;
          case "gt":
            return ai > bi;
          case "ge":
            return ai >= bi;
        }
      }
      var af = floatValueOf(left);
      var bf = floatValueOf(right);
      switch (operation) {
        case "lt":
          return af < bf;
        case "le":
          return af <= bf;
        case "gt":
          return af > bf;
        case "ge":
          return af >= bf;
      }
    }
    typeError(operation, left, right);
  }

  /* -- collections ------------------------------------------------- */

  // Hashable keys are integers, booleans and strings — the canonical Go
  // Hashable set. Floats and null were accepted here (and hashed by bits in
  // the C map) while the Go engines raised, so `{1.5: "x"}[1.5]` gave three
  // different answers in three engines. Construction and indexing refuse by
  // name through keyOf; the checked operations (get/hasKey) use tryKeyOf and
  // answer absent, matching the canonical Hash.Get.
  function keyOf(word) {
    var kind = kindOf(word);
    if (kind === "str") return "s:" + inspect(word);
    if (kind === "int") return "i:" + intValueOf(word).toString();
    if (kind === "bool") return "b:" + (tagOf(word) === TAG_TRUE ? "1" : "0");
    throw new Error("unusable as hash key: " + typeName(word));
  }

  function tryKeyOf(word) {
    try {
      return keyOf(word);
    } catch (e) {
      return null;
    }
  }

  function mapObject(word) {
    var object = objectOf(word);
    if (object && (object.k === "map" || object.k === "store")) return object;
    return null;
  }

  function arrayObject(word) {
    var object = objectOf(word);
    if (object && (object.k === "arr" || object.k === "rarr")) return object;
    return null;
  }

  function runesOf(word) {
    return Array.from(inspect(word));
  }

  function indexGet(container, key) {
    var array = arrayObject(container);
    if (array) {
      var index = intValueOf(key);
      if (index === null) {
        throw new Error("array index must be an integer");
      }
      var at = Number(index);
      if (at < 0 || at >= array.v.length) return NIL;
      return array.v[at];
    }
    var map = mapObject(container);
    if (map) {
      var entry = map.v.get(keyOf(key));
      return entry ? entry.value : NIL;
    }
    if (kindOf(container) === "str") {
      var position = intValueOf(key);
      if (position === null) {
        throw new Error("string index must be an integer");
      }
      var chars = runesOf(container);
      var p = Number(position);
      if (p < 0 || p >= chars.length) return NIL;
      return wordOfString(chars[p]);
    }
    throw new Error(
      "index operator not supported: " +
        typeName(container) +
        "[" +
        typeName(key) +
        "]",
    );
  }

  function indexSet(container, key, value) {
    var array = arrayObject(container);
    if (array) {
      var index = intValueOf(key);
      if (index === null) {
        throw new Error("array index must be an integer");
      }
      var at = Number(index);
      if (at < 0 || at >= array.v.length) {
        throw new Error("index out of bounds: " + index.toString());
      }
      array.v[at] = value;
      return value;
    }
    var map = mapObject(container);
    if (map) {
      var k = keyOf(key);
      var existing = map.v.get(k);
      if (existing) {
        existing.value = value;
      } else {
        map.v.set(k, { key: key, value: value });
      }
      return value;
    }
    throw new Error(
      "index assignment not supported on " + typeName(container),
    );
  }

  function arrayItems(word) {
    var array = arrayObject(word);
    if (!array) throw new Error("expected an array, got " + typeName(word));
    return array.v;
  }

  function mapEntries(word) {
    var map = mapObject(word);
    if (!map) throw new Error("expected a hash, got " + typeName(word));
    return map.v;
  }

  function callArgs(word) {
    return arrayItems(word).slice();
  }

  /* -- builtins ---------------------------------------------------- */

  function builtin(name, args) {
    switch (name) {
      case "len": {
        var value = args[0];
        var kind = kindOf(value);
        if (kind === "str") return wordOfInt(runesOf(value).length);
        var array = arrayObject(value);
        if (array) return wordOfInt(array.v.length);
        var map = mapObject(value);
        if (map) return wordOfInt(map.v.size);
        throw new Error("argument to `len` not supported, got " + typeName(value));
      }
      case "first": {
        var items = arrayItems(args[0]);
        return items.length ? items[0] : NIL;
      }
      case "last": {
        var lastItems = arrayItems(args[0]);
        return lastItems.length ? lastItems[lastItems.length - 1] : NIL;
      }
      case "rest": {
        var restItems = arrayItems(args[0]);
        if (!restItems.length) return NIL;
        return wordOfArray(restItems.slice(1));
      }
      case "push":
      case "append": {
        var pushItems = arrayItems(args[0]);
        return wordOfArray(pushItems.concat([args[1]]));
      }
      case "reverse": {
        return wordOfArray(arrayItems(args[0]).slice().reverse());
      }
      case "sort": {
        var sorted = arrayItems(args[0]).slice();
        if (!sorted.length) return wordOfArray(sorted);
        var firstKind = kindOf(sorted[0]);
        if (firstKind !== "int" && firstKind !== "float" && firstKind !== "str") {
          throw new Error(
            "`sort` supports integers, floats and strings, got " +
              typeName(sorted[0]),
          );
        }
        for (var i = 0; i < sorted.length; i++) {
          if (kindOf(sorted[i]) !== firstKind) {
            throw new Error("`sort` cannot order mixed element types");
          }
        }
        sorted.sort(function (a, b) {
          if (firstKind === "str") {
            return inspect(a) < inspect(b) ? -1 : inspect(a) > inspect(b) ? 1 : 0;
          }
          var av = firstKind === "int" ? intValueOf(a) : floatValueOf(a);
          var bv = firstKind === "int" ? intValueOf(b) : floatValueOf(b);
          return av < bv ? -1 : av > bv ? 1 : 0;
        });
        return wordOfArray(sorted);
      }
      case "keys": {
        var keyed = [];
        mapEntries(args[0]).forEach(function (entry) {
          keyed.push(entry.key);
        });
        return wordOfArray(keyed);
      }
      case "values": {
        var valued = [];
        mapEntries(args[0]).forEach(function (entry) {
          valued.push(entry.value);
        });
        return wordOfArray(valued);
      }
      case "hasKey": {
        var table = mapEntries(args[0]);
        var hasKeyName = tryKeyOf(args[1]);
        return wordOfBool(hasKeyName !== null && table.has(hasKeyName));
      }
      case "indexOf": {
        var haystack = arrayItems(args[0]);
        for (var j = 0; j < haystack.length; j++) {
          if (scalarEqual(haystack[j], args[1])) return wordOfInt(j);
        }
        return wordOfInt(-1);
      }
      case "get": {
        var containerKind = kindOf(args[0]);
        if (containerKind === "str") {
          var found = indexGet(args[0], args[1]);
          return found === NIL ? wordOfOptional(false) : wordOfOptional(true, found);
        }
        if (containerKind === "arr" || containerKind === "rarr") {
          var element = indexGet(args[0], args[1]);
          return element === NIL
            ? wordOfOptional(false)
            : wordOfOptional(true, element);
        }
        if (containerKind === "map" || containerKind === "store") {
          var getName = tryKeyOf(args[1]);
          var entry =
            getName === null ? null : mapObject(args[0]).v.get(getName);
          return entry ? wordOfOptional(true, entry.value) : wordOfOptional(false);
        }
        throw new Error(
          "first argument to `get` must be an array or hash, got " +
            typeName(args[0]),
        );
      }
      case "substr": {
        var chars = runesOf(args[0]);
        var start = Number(intValueOf(args[1]) || 0n);
        if (start < 0) start = 0;
        if (start > chars.length) return wordOfString("");
        var end = chars.length;
        if (args.length >= 3) {
          var length = Number(intValueOf(args[2]) || 0n);
          if (length <= 0) return wordOfString("");
          if (start + length < end) end = start + length;
        }
        return wordOfString(chars.slice(start, end).join(""));
      }
      case "lower":
        return wordOfString(inspect(args[0]).toLowerCase());
      case "upper":
        return wordOfString(inspect(args[0]).toUpperCase());
      case "trim": {
        var trimText = inspect(args[0]);
        var trimSet = args.length >= 2
          ? inspect(args[1])
          : " \t\r\n\ufeff";
        var trimStart = 0;
        var trimEnd = trimText.length;
        while (trimStart < trimEnd && trimSet.indexOf(trimText[trimStart]) >= 0) trimStart++;
        while (trimEnd > trimStart && trimSet.indexOf(trimText[trimEnd - 1]) >= 0) trimEnd--;
        return wordOfString(trimText.slice(trimStart, trimEnd));
      }
      case "split": {
        var splitSep = args.length >= 2 ? inspect(args[1]) : " ";
        return wordOfArray(inspect(args[0]).split(splitSep).map(wordOfString));
      }
      case "join": {
        var joinItems = arrayItems(args[0]);
        return wordOfString(joinItems.map(inspect).join(inspect(args[1])));
      }
      case "contains":
        return wordOfBool(inspect(args[0]).indexOf(inspect(args[1])) >= 0);
      case "hasPrefix":
        return wordOfBool(inspect(args[0]).startsWith(inspect(args[1])));
      case "hasSuffix":
        return wordOfBool(inspect(args[0]).endsWith(inspect(args[1])));
      case "replace":
        return wordOfString(
          inspect(args[0]).split(inspect(args[1])).join(inspect(args[2])),
        );
      case "assert":
        if (!truthy(args[0])) {
          throw new Error(args.length >= 2 ? inspect(args[1]) : "assertion failed");
        }
        return TRUE;
      case "set": {
        var sourceMap = mapObject(args[0]);
        if (!sourceMap) {
          throw new Error("first argument to `set` must be HASH, got " + typeName(args[0]));
        }
        var copied = new Map();
        sourceMap.v.forEach(function (entry, key) {
          copied.set(key, { key: entry.key, value: entry.value });
        });
        var setKey = keyOf(args[1]);
        var previous = copied.get(setKey);
        if (previous) {
          previous.value = args[2];
        } else {
          copied.set(setKey, { key: args[1], value: args[2] });
        }
        return wordOfMap(copied);
      }
      case "str":
        return wordOfString(inspect(args[0]));
      case "int": {
        var value = args[0];
        if (isInt(value)) return wordOfInt(intValueOf(value));
        if (isFloat(value)) return wordOfInt(BigInt(Math.trunc(floatValueOf(value))));
        if (kindOf(value) === "str") {
          try {
            return wordOfInt(BigInt(inspect(value)));
          } catch (e) {
            throw new Error("could not parse " + JSON.stringify(inspect(value)) + " as integer");
          }
        }
        throw new Error("argument to `int` not supported, got " + typeName(value));
      }
      case "type":
        return wordOfString(engineTypeName(args[0]));
      case "isNull":
        return wordOfBool(isNil(args[0]));
      case "isSome": {
        var optional = objectOf(args[0]);
        return wordOfBool(!!(optional && optional.k === "opt" && optional.has));
      }
      case "isNone": {
        var absent = objectOf(args[0]);
        return wordOfBool(!!(absent && absent.k === "opt" && !absent.has));
      }
      case "isOk": {
        var result = objectOf(args[0]);
        return wordOfBool(!!(result && result.k === "res" && result.ok));
      }
      case "isErr": {
        var failure = objectOf(args[0]);
        return wordOfBool(!!(failure && failure.k === "res" && !failure.ok));
      }
      case "unwrap": {
        var box = objectOf(args[0]);
        if (box && box.k === "opt") {
          if (box.has) return box.v;
          throw new Error("unwrap failed on None");
        }
        if (box && box.k === "res") {
          if (box.ok) return box.v;
          throw new Error("unwrap failed on Err: " + inspect(box.v));
        }
        throw new Error(
          "argument to `unwrap` must be RESULT or OPTIONAL, got " +
            typeName(args[0]),
        );
      }
      case "unwrapOr": {
        var fallbackBox = objectOf(args[0]);
        if (fallbackBox && fallbackBox.k === "opt") {
          return fallbackBox.has ? fallbackBox.v : args[1];
        }
        if (fallbackBox && fallbackBox.k === "res") {
          return fallbackBox.ok ? fallbackBox.v : args[1];
        }
        throw new Error(
          "first argument to `unwrapOr` must be RESULT or OPTIONAL, got " +
            typeName(args[0]),
        );
      }
      case "errValue": {
        var errBox = objectOf(args[0]);
        if (!errBox || errBox.k !== "res") {
          throw new Error("`errValue` expects a RESULT, got " + typeName(args[0]));
        }
        if (errBox.ok) {
          throw new Error("`errValue` on Ok returns nothing: the value is " + inspect(errBox.v));
        }
        return errBox.v;
      }
      case "Some":
        return wordOfOptional(true, args[0]);
      case "None":
        return wordOfOptional(false);
      case "Ok":
        return wordOfResult(true, args[0]);
      case "Err":
        return wordOfResult(false, args[0]);
      case "print":
      case "println":
      case "puts":
        this.log(args.map(inspect).join(" "));
        return NIL;
      case "unreachable":
        throw new Error(
          args.length ? inspect(args[0]) : "reached code that was expected to be unreachable",
        );
      case "time": {
        // Whole seconds, as every other engine's time() answers. Once
        // sleep() has been called the clock is the virtual one (below);
        // before that it is the real clock.
        var nowMs =
          this._virtualNowMs !== null && this._virtualNowMs !== undefined
            ? this._virtualNowMs
            : Date.now();
        return wordOfInt(BigInt(Math.floor(nowMs / 1000)));
      }
      case "random":
        return wordOfFloat(Math.random());
      case "sleep": {
        // A single-threaded host cannot block, so sleep advances a virtual
        // clock instead of waiting: time() then reads virtual time and a
        // program measuring elapsed time observes the slept duration,
        // deterministically and without stalling the page. Validation and
        // messages match the canonical builtin.
        var millis = intValueOf(args[0]);
        if (millis === null) {
          throw new Error(
            "sleep expects integer milliseconds, got " + engineTypeName(args[0]),
          );
        }
        if (millis < 0n) {
          throw new Error(
            "sleep expects non-negative milliseconds, got " + millis.toString(),
          );
        }
        var base =
          this._virtualNowMs !== null && this._virtualNowMs !== undefined
            ? this._virtualNowMs
            : Date.now();
        this._virtualNowMs = base + Number(millis);
        return NIL;
      }
      case "signal":
        return ptr({ k: "signal", v: args[0], version: 0n });
      case "sget": {
        var signal = objectOf(args[0]);
        if (!signal || signal.k !== "signal") {
          throw new Error("`sget` expects a signal, got " + typeName(args[0]));
        }
        return signal.v;
      }
      case "sset": {
        var target = objectOf(args[0]);
        if (!target || target.k !== "signal") {
          throw new Error("`sset` expects a signal, got " + typeName(args[0]));
        }
        target.v = args[1];
        target.version += 1n;
        return NIL;
      }
      case "sver": {
        var versioned = objectOf(args[0]);
        if (!versioned || versioned.k !== "signal") {
          throw new Error("`sver` expects a signal, got " + typeName(args[0]));
        }
        return wordOfInt(versioned.version);
      }
      case "store": {
        var stored = mapObject(args[0]);
        if (!stored) {
          throw new Error("`store` expects a hash, got " + typeName(args[0]));
        }
        return ptr({ k: "store", v: stored.v });
      }
      case "store_get": {
        var store = objectOf(args[0]);
        if (!store || store.k !== "store") {
          throw new Error("`store_get` expects a store, got " + typeName(args[0]));
        }
        if (kindOf(args[1]) !== "str") {
          throw new Error(
            "key for `store_get` must be STRING, got " + typeName(args[1]),
          );
        }
        var storeEntry = store.v.get(keyOf(args[1]));
        return storeEntry ? storeEntry.value : NIL;
      }
      case "store_set": {
        var writable = objectOf(args[0]);
        if (!writable || writable.k !== "store") {
          throw new Error("`store_set` expects a store, got " + typeName(args[0]));
        }
        if (kindOf(args[1]) !== "str") {
          throw new Error(
            "key for `store_set` must be STRING, got " + typeName(args[1]),
          );
        }
        var storeKey = keyOf(args[1]);
        var previous = writable.v.get(storeKey);
        if (previous) {
          previous.value = args[2];
        } else {
          writable.v.set(storeKey, { key: args[1], value: args[2] });
        }
        return args[2];
      }
      case "reactiveArray":
        return ptr({ k: "rarr", v: args.slice() });
      case "ra_push": {
        var reactive = arrayObject(args[0]);
        if (!reactive || reactive.k !== "rarr") {
          throw new Error("`ra_push` expects a reactive array, got " + typeName(args[0]));
        }
        reactive.v.push(args[1]);
        return NIL;
      }
      case "ra_len": {
        var reactiveLen = arrayObject(args[0]);
        if (!reactiveLen || reactiveLen.k !== "rarr") {
          throw new Error("`ra_len` expects a reactive array, got " + typeName(args[0]));
        }
        return wordOfInt(reactiveLen.v.length);
      }
      case "ra_get": {
        var reactiveGet = arrayObject(args[0]);
        if (!reactiveGet || reactiveGet.k !== "rarr") {
          throw new Error("`ra_get` expects a reactive array, got " + typeName(args[0]));
        }
        var reactiveIndex = Number(intValueOf(args[1]) || 0n);
        if (reactiveIndex < 0 || reactiveIndex >= reactiveGet.v.length) return NIL;
        return reactiveGet.v[reactiveIndex];
      }
      case "ra_set": {
        var reactiveSet = arrayObject(args[0]);
        if (!reactiveSet || reactiveSet.k !== "rarr") {
          throw new Error("`ra_set` expects a reactive array, got " + typeName(args[0]));
        }
        var reactiveAt = Number(intValueOf(args[1]) || 0n);
        if (reactiveAt < 0 || reactiveAt >= reactiveSet.v.length) {
          throw new Error("index out of bounds: " + reactiveAt);
        }
        reactiveSet.v[reactiveAt] = args[2];
        return args[2];
      }
      case "batch_begin":
      case "batch_end":
        return NIL;
      default:
        throw new Error("unimplemented builtin: " + name);
    }
  }

  /* -- runtime object ---------------------------------------------- */

  var NilRuntime = {
    _instance: null,
    _memory: null,
    _app: null,
    _canvas: null,
    _ctx: null,
    _logLines: [],
    _virtualNowMs: null,
    _strings: new Map(),

    /* -- module plumbing ------------------------------------------- */

    // attach remembers the instantiated module and its linear memory. It also
    // clears the host heap, because a second program must not read the first
    // program's handles.
    attach: function (instance) {
      this._instance = instance || null;
      var mem = instance && instance.exports && instance.exports.memory;
      this._memory = mem || null;
      this._strings = new Map();
      this._virtualNowMs = null;
      _heap = [undefined];
      if (instance && instance.exports && instance.exports.__nil_abi) {
        var abi = Number(instance.exports.__nil_abi());
        if (abi !== WASM_ABI) {
          throw new Error(
            "nil_runtime: module speaks WASM host ABI " +
              abi +
              ", this runtime implements " +
              WASM_ABI,
          );
        }
      }
      return this;
    },

    // makeImportObject builds the import object a NilLang module expects.
    makeImportObject: function () {
      var self = this;
      function invokeClosure(closure, args) {
        var object = objectOf(closure);
        if (!object || object.k !== "fn") {
          throw new Error("cannot call: " + typeName(closure));
        }
        if (!self._instance || !self._instance.exports.__nil_invoke) {
          throw new Error("nil_call: module has no __nil_invoke export");
        }
        return self._instance.exports.__nil_invoke(object.id, closure, args);
      }
      var env = {
        // The pre-ABI stdout import. Kept so an older module still runs.
        puts: function (code) {
          self.log("[stdout] " + code);
        },
        nil_int: function (value) {
          return wordOfInt(value);
        },
        nil_float: function (value) {
          return wordOfFloat(value);
        },
        nil_string: function (offset, length) {
          var key = String(offset) + ":" + String(length);
          var cached = self._strings.get(key);
          if (cached === undefined) {
            cached = wordOfString(self.readString(offset, length));
            self._strings.set(key, cached);
          }
          return cached;
        },
        nil_add: function (left, right) {
          return add(left, right);
        },
        nil_sub: function (left, right) {
          return subtract(left, right);
        },
        nil_mul: function (left, right) {
          return multiply(left, right);
        },
        nil_div: function (left, right) {
          return divide(left, right);
        },
        nil_mod: function (left, right) {
          return modulo(left, right);
        },
        nil_neg: function (value) {
          if (isInt(value)) return wordOfInt(-intValueOf(value));
          if (isFloat(value)) return wordOfFloat(-floatValueOf(value));
          throw new Error("cannot negate: " + typeName(value));
        },
        nil_not: function (value) {
          return wordOfBool(!truthy(value));
        },
        nil_and: function (left, right) {
          return wordOfBool(truthy(left) && truthy(right));
        },
        nil_or: function (left, right) {
          return wordOfBool(truthy(left) || truthy(right));
        },
        nil_eq: function (left, right) {
          return wordOfBool(equal(left, right));
        },
        nil_ne: function (left, right) {
          return wordOfBool(!equal(left, right));
        },
        nil_lt: function (left, right) {
          return wordOfBool(compare("lt", left, right));
        },
        nil_le: function (left, right) {
          return wordOfBool(compare("le", left, right));
        },
        nil_gt: function (left, right) {
          return wordOfBool(compare("gt", left, right));
        },
        nil_ge: function (left, right) {
          return wordOfBool(compare("ge", left, right));
        },
        nil_truthy: function (value) {
          return truthyWord(value);
        },
        nil_index_get: function (container, key) {
          return indexGet(container, key);
        },
        nil_index_set: function (container, key, value) {
          return indexSet(container, key, value);
        },
        nil_array_new: function (capacity) {
          // The emitter builds a literal by creating an empty array and pushing
          // each element; capacity is a hint, not a length.
          return wordOfArray([]);
        },
        nil_array_push: function (array, value) {
          var object = arrayObject(array);
          if (!object) throw new Error("nil_array_push: not an array");
          object.v.push(value);
          return array;
        },
        nil_array_at: function (array, index) {
          var object = arrayObject(array);
          if (!object) return NIL;
          var at = Number(index);
          if (at < 0 || at >= object.v.length) return NIL;
          return object.v[at];
        },
        nil_map_new: function (capacity) {
          return wordOfMap(new Map());
        },
        nil_map_set: function (map, key, value) {
          var object = mapObject(map);
          if (!object) throw new Error("nil_map_set: not a map");
          var k = keyOf(key);
          var existing = object.v.get(k);
          if (existing) {
            existing.value = value;
          } else {
            object.v.set(k, { key: key, value: value });
          }
          return value;
        },
        nil_builtin: function (namePtr, nameLen, args) {
          return builtin.call(self, self.readString(namePtr, nameLen), callArgs(args));
        },
        nil_cell_new: function (value) {
          return ptr({ k: "cell", v: value });
        },
        // Lenient like the C runtime's nil_local_get/set: a slot that does
        // not hold a cell yet reads as itself, and setting it answers the
        // value. With a cell in the slot, get reads through it and set
        // answers the cell, preserving the sharing.
        nil_cell_get: function (cell) {
          var object = objectOf(cell);
          return object && object.k === "cell" ? object.v : cell;
        },
        nil_cell_set: function (cell, value) {
          var object = objectOf(cell);
          if (!object || object.k !== "cell") {
            return value;
          }
          object.v = value;
          return cell;
        },
        nil_closure_new: function (id, captures) {
          return ptr({ k: "fn", id: Number(id), caps: callArgs(captures) });
        },
        nil_function: function (id) {
          return ptr({ k: "fn", id: Number(id), caps: [] });
        },
        nil_closure_get: function (closure, index) {
          var cell = closureCell(closure, index);
          return cell.v;
        },
        nil_closure_set: function (closure, index, value) {
          var cell = closureCell(closure, index);
          cell.v = value;
          return value;
        },
        nil_closure_cell: function (closure, index) {
          var object = objectOf(closure);
          if (!object || object.k !== "fn") {
            throw new Error("nil_closure_cell: not a closure");
          }
          return object.caps[Number(index)] || NIL;
        },
        nil_call: function (closure, args) {
          return invokeClosure(closure, args);
        },
        nil_task_new: function (closure) {
          // Eager by necessity: a single-threaded host has no worker to
          // hand the body to, so the task settles now and the future
          // carries its value. See CONCURRENCY.md for the scheduling note
          // this implies for compiled engines.
          var result = invokeClosure(closure, wordOfArray([]));
          return ptr({ k: "future", v: result });
        },
        nil_await: function (future) {
          var object = objectOf(future);
          if (!object || object.k !== "future") {
            throw new Error(
              "cannot await non-future value: " + typeName(future),
            );
          }
          return object.v;
        },
        nil_none: function () {
          return wordOfOptional(false);
        },
        nil_panic: function (messagePtr, messageLength) {
          throw new Error(self.readString(messagePtr, messageLength));
        },
      };
      return { env: env };
    },

    // readString decodes [ptr, ptr+len) from linear memory as UTF-8.
    readString: function (ptr, len) {
      var memory = this._memory;
      if (!memory && this._instance && this._instance.exports) {
        memory = this._instance.exports.memory;
      }
      if (!memory || !decoder) return "";
      var bytes = new Uint8Array(memory.buffer, ptr >>> 0, len >>> 0);
      try {
        return decoder.decode(bytes);
      } catch (e) {
        return "";
      }
    },

    // inspect renders a tagged value exactly as the language's engines do.
    inspect: function (word) {
      return inspect(word);
    },

    /* -- logging ---------------------------------------------------- */

    puts: function (code) {
      this.log("[stdout] " + code);
    },

    log: function (msg) {
      var line = String(msg);
      this._logLines.push(line);
      if (typeof console !== "undefined" && console.log) {
        console.log(line);
      }
      if (this._app) {
        var term = this._app.querySelector("[data-nil-console]");
        if (term) {
          term.textContent += line + "\n";
          term.scrollTop = term.scrollHeight;
        }
        var status = this._app.querySelector("[data-nil-status]");
        if (status) status.textContent = line;
      }
    },

    /* -- DOM -------------------------------------------------------- */

    mount: function (selector) {
      if (typeof document === "undefined") return null;
      this._app = document.querySelector(selector || "#nil-app");
      return this._app;
    },

    setText: function (selector, text) {
      if (typeof document === "undefined") return 0;
      var nodes = document.querySelectorAll(selector);
      for (var i = 0; i < nodes.length; i++) {
        nodes[i].textContent = String(text);
      }
      return nodes.length;
    },

    onEvent: function (selector, event, handler) {
      if (typeof document === "undefined") return 0;
      var nodes = document.querySelectorAll(selector);
      for (var i = 0; i < nodes.length; i++) {
        nodes[i].addEventListener(event, handler);
      }
      return nodes.length;
    },

    /* -- canvas ----------------------------------------------------- */

    bindCanvas: function (selector) {
      if (typeof document === "undefined") return false;
      this._canvas = document.querySelector(selector || "#nil-canvas");
      this._ctx =
        this._canvas && this._canvas.getContext
          ? this._canvas.getContext("2d")
          : null;
      return !!this._ctx;
    },

    clearCanvas: function (color) {
      if (!this._ctx || !this._canvas) return false;
      this._ctx.fillStyle = color || "#0d1117";
      this._ctx.fillRect(0, 0, this._canvas.width, this._canvas.height);
      return true;
    },

    drawRect: function (x, y, w, h, color) {
      if (!this._ctx) return false;
      this._ctx.fillStyle = color || "#58a6ff";
      this._ctx.fillRect(x, y, w, h);
      return true;
    },

    drawText: function (text, x, y, color, font) {
      if (!this._ctx) return false;
      this._ctx.fillStyle = color || "#c9d1d9";
      this._ctx.font = font || "14px sans-serif";
      this._ctx.fillText(String(text), x, y);
      return true;
    },

    /* -- timers ----------------------------------------------------- */

    delay: function (ms) {
      return new Promise(function (resolve) {
        setTimeout(resolve, ms);
      });
    },

    wrapTimeout: function (fn, ms) {
      return new Promise(function (resolve, reject) {
        setTimeout(function () {
          try {
            resolve(fn());
          } catch (e) {
            reject(e);
          }
        }, ms);
      });
    },

    /* -- fetch ------------------------------------------------------ */

    nilFetch: function (url, opts) {
      var fetchFn =
        typeof fetch !== "undefined"
          ? fetch
          : global && global.fetch
            ? global.fetch
            : null;
      if (!fetchFn) {
        return Promise.reject(new Error("nilFetch: no fetch implementation"));
      }
      return fetchFn(url, opts).then(function (resp) {
        if (!resp.ok) {
          throw new Error("nilFetch: HTTP " + resp.status + " for " + url);
        }
        return resp.text();
      });
    },
  };

  function closureCell(closure, index) {
    var object = objectOf(closure);
    if (!object || object.k !== "fn") {
      throw new Error("not a closure");
    }
    var cell = objectOf(object.caps[Number(index)]);
    if (!cell || cell.k !== "cell") {
      throw new Error("closure capture is not a cell");
    }
    return cell;
  }

  if (typeof module !== "undefined" && module.exports) {
    module.exports = NilRuntime;
  }
  global.NilRuntime = NilRuntime;
})(typeof globalThis !== "undefined" ? globalThis : this);
