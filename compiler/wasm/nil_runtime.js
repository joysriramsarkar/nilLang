/* NilLang WebAssembly runtime bridge (nil_runtime.js).
 *
 * This file is the host half of a NilLang WASM module. The module imports the
 * `env.nil_*` functions below, exports linear `memory`, `main`, the closure
 * dispatcher `__nil_invoke`, the ABI marker `__nil_abi`, its allocator header
 * address `__nil_hdr`, its call-depth counter and every user global (the last
 * three so the collector can read them as roots), and this script implements
 * the tagged value runtime those imports name.
 *
 * Values are tagged words (the same NilValue the C runtime uses): the low
 * three bits name the kind, the rest is the payload. Pointer words name
 * objects in the module's own linear memory — header {kind, length, size,
 * flags} followed by a payload — never host objects. The host allocates,
 * reads and writes them through DataView, and collects themPrecisely:
 * marking from the exported globals, the call-frame stack in memory (locals
 * live in frame slots there), the literal cache, and the heap graph itself,
 * at safe points the module calls at block boundaries where the operand
 * stack is empty. Sweeping rebuilds a free list the bump allocator reuses,
 * so a long run's memory stays bounded by its live data rather than its
 * allocation history. docs/spec/WASM.md is the contract.
 *
 * It has no dependencies and tolerates both browsers and Node: every
 * browser-only surface is feature-checked before use.
 */
(function (global) {
  "use strict";

  var decoder =
    typeof TextDecoder !== "undefined" ? new TextDecoder("utf-8") : null;

  /* -- tagged words ------------------------------------------------ */

  var TAG_MASK = 7n;
  var TAG_NIL = 0n;
  var TAG_FALSE = 1n;
  var TAG_TRUE = 2n;
  var TAG_INT = 3n;
  var TAG_PTR = 4n;
  var WASM_ABI = 3;

  var NIL = 0n;
  var FALSE = 1n;
  var TRUE = 2n;

  /* Object kinds, mirroring runtime/core/include/nil.h plus the two buffer
   * kinds the indirection for growable arrays/maps needs. */
  var K_STR = 1;
  var K_ARR = 2;
  var K_MAP = 3;
  var K_FN = 4;
  var K_INTBOX = 5;
  var K_FLOATBOX = 6;
  var K_OPT = 7;
  var K_RES = 8;
  var K_CELL = 9;
  var K_SIGNAL = 10;
  var K_FUTURE = 11;
  var K_ARRBUF = 12;
  var K_MAPBUF = 13;
  var K_STORE = 14;
  var K_RARR = 15;

  var KIND_NAMES = {
    1: "str", 2: "arr", 3: "map", 4: "fn", 5: "int", 6: "float", 7: "opt",
    8: "res", 9: "cell", 10: "signal", 11: "future", 12: "arrbuf",
    13: "mapbuf", 14: "store", 15: "rarr",
  };

  function asInt64(value) {
    return BigInt.asIntN(64, BigInt(value));
  }

  function tagOf(word) {
    return BigInt(word) & TAG_MASK;
  }

  function isPtr(word) {
    return tagOf(word) === TAG_PTR;
  }

  function ptrWord(addr) {
    return (BigInt(addr) << 3n) | TAG_PTR;
  }

  function addrOf(word) {
    return isPtr(word) ? Number(BigInt(word) >> 3n) : -1;
  }

  /* -- linear memory access ---------------------------------------- */

  // Views are fetched fresh per access: growing memory detaches the old
  // buffer, and a cached view would silently read the detached copy.
  function dv() {
    return new DataView(NilRuntime._memory.buffer);
  }

  function by() {
    return new Uint8Array(NilRuntime._memory.buffer);
  }

  function hLoadI64(addr) {
    return dv().getBigInt64(addr, true);
  }

  function hStoreI64(addr, value) {
    dv().setBigInt64(addr, asInt64(value), true);
  }

  function hLoadU32(addr) {
    return dv().getUint32(addr, true);
  }

  function hStoreU32(addr, value) {
    dv().setUint32(addr, value >>> 0, true);
  }

  function hLoadF64(addr) {
    return dv().getFloat64(addr, true);
  }

  function hStoreF64(addr, value) {
    dv().setFloat64(addr, value, true);
  }

  var _hdrAddr = 0;
  var _heapStart = 0;
  var _frameStart = 0;
  var _liveAfterCollect = 0;
  var _freeBytes = 0;

  function hdrField(offset) {
    return Number(hLoadI64(_hdrAddr + offset));
  }

  function setHdrField(offset, value) {
    hStoreI64(_hdrAddr + offset, BigInt(value));
  }

  /* -- allocation --------------------------------------------------- */

  function align8(n) {
    return (n + 7) & ~7;
  }

  var _allocBlockSize = 0;

  // allocRaw returns a zeroed block of at least `total` bytes (a multiple
  // of 8, at least 24): first fit from the free list (splitting when the
  // remainder is a usable block), else bump allocation with memory.grow
  // as needed. It records the whole consumed block size in
  // _allocBlockSize: an exact-fit free block is consumed whole, and the
  // sweep walks by recorded sizes, so the header must carry the consumed
  // size, not the requested one. Free blocks link through the i64 at +16;
  // their size lives at +8, the same offset a live object's totalSize uses.
  function allocRaw(total) {
    var prev = 0;
    var addr = hdrField(8);
    var steps = 0;
    while (addr !== 0) {
      if (++steps > 200000) {
        throw new Error(
          "free list runaway: head=" + hdrField(8) + " prev=" + prev +
          " addr=" + addr + " size=" + hLoadU32(addr + 8) +
          " next=" + hLoadI64(addr + 16) + " total=" + total,
        );
      }
      if (addr < _heapStart || addr + 24 > hdrField(0)) {
        throw new Error(
          "free list corrupt: addr=" + addr + " prev=" + prev +
          " head=" + hdrField(8) + " bump=" + hdrField(0),
        );
      }
      if (hLoadU32(addr) !== 0) {
        throw new Error(
          "free list contains a live block: addr=" + addr +
          " kind=" + hLoadU32(addr) + " size=" + hLoadU32(addr + 8),
        );
      }
      var size = hLoadU32(addr + 8);
      var next = Number(hLoadI64(addr + 16));
      if (size >= total) {
        // A split remainder must hold a header plus the next pointer
        // (24 bytes); a smaller remainder would overwrite the following
        // block's header when its link is written.
        _allocBlockSize = size - total >= 24 ? total : size;
        _freeBytes -= _allocBlockSize;
        if (size - total >= 24) {
          var rem = addr + total;
          hStoreU32(rem, 0);
          hStoreU32(rem + 8, size - total);
          hStoreI64(rem + 16, BigInt(next));
          if (prev === 0) {
            setHdrField(8, rem);
          } else {
            hStoreI64(prev + 16, BigInt(rem));
          }
        } else if (prev === 0) {
          setHdrField(8, next);
        } else {
          hStoreI64(prev + 16, BigInt(next));
        }
        by().fill(0, addr, addr + total);
        return addr;
      }
      prev = addr;
      addr = next;
    }
    var bump = hdrField(0);
    var need = bump + total - NilRuntime._memory.buffer.byteLength;
    if (need > 0) {
      var pages = Math.ceil(need / 65536);
      if (NilRuntime._memory.grow(pages) < 0) {
        throw new Error("out of memory growing the WASM heap");
      }
      bump = hdrField(0);
    }
    setHdrField(0, bump + total);
    by().fill(0, bump, bump + total);
    _allocBlockSize = total;
    return bump;
  }

  function allocObject(kind, length, payloadBytes) {
    var requested = align8(16 + payloadBytes);
    var addr = allocRaw(requested);
    var total = _allocBlockSize || requested;
    _allocBlockSize = 0;
    hStoreU32(addr, kind);
    hStoreU32(addr + 4, length);
    hStoreU32(addr + 8, total);
    hStoreU32(addr + 12, 0);
    return addr;
  }

  /* -- garbage collection ------------------------------------------- */

  // Roots: exported globals (user globals by index, the depth counter),
  // every live call frame's slots (frames link through the header's stack
  // chain), and the literal cache. Marking then follows the heap graph.
  // Sweeping walks the bump range by object sizes and threads the free
  // list through the dead. Collection runs only from nil_gc_point, which
  // the module calls at block boundaries — operand stack empty, every
  // live value in a slot, a global, or the graph — so no root can be
  // hiding in a register or on the WASM stack.
  function collectGarbage() {
    var bump = hdrField(0);
    var marked = new Set();
    var stack = [];

    function pushWord(word) {
      if (typeof word !== "bigint") return;
      if ((word & TAG_MASK) !== TAG_PTR) return;
      var addr = Number(word >> 3n);
      if (addr >= _heapStart && addr < bump) {
        stack.push(addr);
      }
    }

    var exports = NilRuntime._instance.exports;
    for (var key in exports) {
      if (key.indexOf("__nil_g") === 0 || key === "__nil_depth") {
        var exported = exports[key];
        if (exported && typeof exported.value !== "undefined") {
          pushWord(exported.value);
        }
      }
    }
    NilRuntime._strings.forEach(function (word) {
      pushWord(word);
    });

    var frame = hdrField(24);
    var guard = 0;
    while (frame !== 0 && guard++ < 100000) {
      var slots = Number(hLoadI64(frame + 8));
      for (var i = 0; i < slots; i++) {
        pushWord(hLoadI64(frame + 16 + i * 8));
      }
      frame = Number(hLoadI64(frame));
    }

    function pushField(addr, offset) {
      pushWord(hLoadI64(addr + offset));
    }

    while (stack.length > 0) {
      var addr = stack.pop();
      if (marked.has(addr)) continue;
      var kind = hLoadU32(addr);
      if (kind < 1 || kind > 15) continue;
      marked.add(addr);
      hStoreU32(addr + 12, hLoadU32(addr + 12) | 1);
      switch (kind) {
        case K_OPT:
        case K_RES:
        case K_CELL:
        case K_SIGNAL:
        case K_FUTURE:
        case K_STORE:
          pushField(addr, 16);
          break;
        case K_ARR:
        case K_RARR:
        case K_FN:
        case K_MAP:
          pushField(addr, 24);
          if (kind === K_MAP) pushField(addr, 32);
          break;
        case K_ARRBUF:
        case K_MAPBUF: {
          var words = hLoadU32(addr + 4);
          for (var j = 0; j < words; j++) {
            pushField(addr, 16 + j * 8);
          }
          break;
        }
        default:
          break;
      }
    }

    var live = 0;
    var freeBytes = 0;
    var freeHead = 0;
    var cursor = _heapStart;
    while (cursor < bump) {
      var size = hLoadU32(cursor + 8);
      if (size < 16 || cursor + size > bump) {
        throw new Error(
          "heap corrupt at sweep: cursor=" + cursor + " size=" + size +
          " kind=" + hLoadU32(cursor) + " len=" + hLoadU32(cursor + 4) +
          " bump=" + bump,
        );
      }
      if (marked.has(cursor)) {
        live += size;
        hStoreU32(cursor + 12, hLoadU32(cursor + 12) & ~1);
      } else {
        freeBytes += size;
        hStoreU32(cursor, 0);
        hStoreI64(cursor + 16, BigInt(freeHead));
        freeHead = cursor;
      }
      cursor += size;
    }
    setHdrField(8, freeHead);
    _freeBytes = freeBytes;
    _liveAfterCollect = live;
  }

  function maybeCollect() {
    // Net used excludes free-list bytes: the bump pointer never moves back
    // after a sweep, so measuring it alone would re-collect at every safe
    // point forever. Live-plus-growth is what the trigger must see.
    var used = hdrField(0) - _heapStart - _freeBytes;
    if (used > 1048576 && used > 2 * _liveAfterCollect) {
      collectGarbage();
    }
  }

  /* -- UTF-8 -------------------------------------------------------- */

  function utf8Encode(text) {
    var bytes = [];
    for (var i = 0; i < text.length; ) {
      var cp = text.codePointAt(i);
      i += cp > 0xffff ? 2 : 1;
      if (cp < 0x80) {
        bytes.push(cp);
      } else if (cp < 0x800) {
        bytes.push(0xc0 | (cp >> 6), 0x80 | (cp & 0x3f));
      } else if (cp < 0x10000) {
        bytes.push(0xe0 | (cp >> 12), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f));
      } else {
        bytes.push(
          0xf0 | (cp >> 18),
          0x80 | ((cp >> 12) & 0x3f),
          0x80 | ((cp >> 6) & 0x3f),
          0x80 | (cp & 0x3f),
        );
      }
    }
    return Uint8Array.from(bytes);
  }

  function utf8Decode(bytes) {
    if (decoder) {
      return decoder.decode(bytes);
    }
    var out = "";
    var i = 0;
    while (i < bytes.length) {
      var b0 = bytes[i];
      var cp;
      var step;
      if (b0 < 0x80) {
        cp = b0;
        step = 1;
      } else if ((b0 & 0xe0) === 0xc0) {
        cp = ((b0 & 0x1f) << 6) | (bytes[i + 1] & 0x3f);
        step = 2;
      } else if ((b0 & 0xf0) === 0xe0) {
        cp = ((b0 & 0x0f) << 12) | ((bytes[i + 1] & 0x3f) << 6) | (bytes[i + 2] & 0x3f);
        step = 3;
      } else {
        cp =
          ((b0 & 0x07) << 18) |
          ((bytes[i + 1] & 0x3f) << 12) |
          ((bytes[i + 2] & 0x3f) << 6) |
          (bytes[i + 3] & 0x3f);
        step = 4;
      }
      out += String.fromCodePoint(cp);
      i += step;
    }
    return out;
  }

  /* -- constructors --------------------------------------------------- */

  function wordOfInt(value) {
    var v = asInt64(value);
    if ((v & TAG_MASK) === 0n) {
      return v | TAG_INT;
    }
    var addr = allocObject(K_INTBOX, 0, 8);
    hStoreI64(addr + 16, v);
    return ptrWord(addr);
  }

  function wordOfFloat(value) {
    var addr = allocObject(K_FLOATBOX, 0, 8);
    hStoreF64(addr + 16, Number(value));
    return ptrWord(addr);
  }

  function wordOfBool(value) {
    return value ? TRUE : FALSE;
  }

  function allocStringBytes(bytes) {
    var addr = allocObject(K_STR, bytes.length, bytes.length + 1);
    by().set(bytes, addr + 16);
    by()[addr + 16 + bytes.length] = 0;
    return ptrWord(addr);
  }

  function wordOfString(text) {
    return allocStringBytes(utf8Encode(String(text)));
  }

  function allocArrayObject(kind, capacity) {
    var cap = Math.max(1, capacity | 0);
    var buf = allocObject(K_ARRBUF, cap, cap * 8);
    var addr = allocObject(kind, 0, 16);
    hStoreI64(addr + 16, BigInt(cap));
    hStoreI64(addr + 24, ptrWord(buf));
    return addr;
  }

  function wordOfArray(items) {
    var addr = allocArrayObject(K_ARR, items.length);
    hStoreU32(addr + 4, items.length);
    for (var i = 0; i < items.length; i++) {
      hStoreI64(addrOf(hLoadI64(addr + 24)) + 16 + i * 8, items[i]);
    }
    return ptrWord(addr);
  }

  function allocMapObject(capacityHint) {
    var cap = 4;
    var asked = Math.max(0, capacityHint | 0);
    while (cap < asked * 2) cap *= 2;
    var pairs = allocObject(K_MAPBUF, cap * 2, cap * 16);
    var order = allocObject(K_ARRBUF, cap, cap * 8);
    var addr = allocObject(K_MAP, 0, 24);
    hStoreI64(addr + 16, BigInt(cap));
    hStoreI64(addr + 24, ptrWord(pairs));
    hStoreI64(addr + 32, ptrWord(order));
    return addr;
  }

  function wordOfOptional(has, value) {
    var addr = allocObject(K_OPT, 0, 16);
    hStoreI64(addr + 16, value || NIL);
    hStoreI64(addr + 24, has ? 1n : 0n);
    return ptrWord(addr);
  }

  function wordOfResult(ok, value) {
    var addr = allocObject(K_RES, 0, 16);
    hStoreI64(addr + 16, value || NIL);
    hStoreI64(addr + 24, ok ? 1n : 0n);
    return ptrWord(addr);
  }

  /* -- readers --------------------------------------------------------- */

  function kindNumOf(word) {
    if (!isPtr(word)) return 0;
    return hLoadU32(addrOf(word));
  }

  function kindOf(word) {
    var tag = tagOf(word);
    if (tag === TAG_NIL) return "nil";
    if (tag === TAG_FALSE || tag === TAG_TRUE) return "bool";
    if (tag === TAG_INT) return "int";
    return KIND_NAMES[kindNumOf(word)] || "unknown";
  }

  function intValueOf(word) {
    var tag = tagOf(word);
    if (tag === TAG_INT) {
      return asInt64(BigInt(word) & ~TAG_MASK);
    }
    if (isPtr(word) && kindNumOf(word) === K_INTBOX) {
      return asInt64(hLoadI64(addrOf(word) + 16));
    }
    return null;
  }

  function floatValueOf(word) {
    if (isPtr(word) && kindNumOf(word) === K_FLOATBOX) {
      return hLoadF64(addrOf(word) + 16);
    }
    var integer = intValueOf(word);
    return integer === null ? null : Number(integer);
  }

  function isInt(word) {
    return intValueOf(word) !== null;
  }

  function isFloat(word) {
    return isPtr(word) && kindNumOf(word) === K_FLOATBOX;
  }

  function isNumber(word) {
    return isInt(word) || isFloat(word);
  }

  function objectLen(word) {
    return hLoadU32(addrOf(word) + 4);
  }

  function heapText(word) {
    var addr = addrOf(word);
    var len = hLoadU32(addr + 4);
    return utf8Decode(by().subarray(addr + 16, addr + 16 + len));
  }

  function truthy(word) {
    var tag = tagOf(word);
    if (tag === TAG_NIL || tag === TAG_FALSE) return false;
    if (tag === TAG_TRUE) return true;
    if (tag === TAG_INT) return intValueOf(word) !== 0n;
    var addr = addrOf(word);
    if (addr < 0) return false;
    switch (hLoadU32(addr)) {
      case K_STR:
      case K_ARR:
      case K_RARR:
      case K_MAPBUF:
        return objectLen(word) > 0;
      case K_MAP:
      case K_STORE:
        return mapCount(mapAddrOf(word)) > 0;
      case K_FLOATBOX: {
        var number = hLoadF64(addr + 16);
        return number !== 0 && number === number;
      }
      case K_ARRBUF:
        return objectLen(word) > 0;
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
    var addr = addrOf(word);
    if (addr < 0) return "null";
    switch (hLoadU32(addr)) {
      case K_INTBOX:
        return asInt64(hLoadI64(addr + 16)).toString();
      case K_FLOATBOX:
        return formatFloat(hLoadF64(addr + 16));
      case K_STR:
        return heapText(word);
      case K_ARR:
      case K_RARR: {
        var items = [];
        for (var i = 0; i < arrLen(addr); i++) {
          items.push(inspect(arrGetByAddr(addr, i)));
        }
        return "[" + items.join(", ") + "]";
      }
      case K_MAP:
      case K_STORE: {
        var mapAddr = mapAddrOf(word);
        var pairs = [];
        for (var oi = 0; oi < mapCount(mapAddr); oi++) {
          var slot = mapSlotAt(mapAddr, oi);
          pairs.push(
            inspect(mapPairWord(mapAddr, slot, 0)) +
              ": " +
              inspect(mapPairWord(mapAddr, slot, 1)),
          );
        }
        return "{" + pairs.join(", ") + "}";
      }
      case K_OPT:
        return hLoadI64(addr + 24) !== 0n
          ? "Some(" + inspect(hLoadI64(addr + 16)) + ")"
          : "None";
      case K_RES:
        return hLoadI64(addr + 24) !== 0n
          ? "Ok(" + inspect(hLoadI64(addr + 16)) + ")"
          : "Err(" + inspect(hLoadI64(addr + 16)) + ")";
      case K_CELL:
      case K_SIGNAL:
      case K_FUTURE:
        return inspect(hLoadI64(addr + 16));
      case K_FN:
        return "fn";
      default:
        return "object";
    }
  }

  /* -- arrays (by address) ------------------------------------------- */

  function arrLen(addr) {
    return hLoadU32(addr + 4);
  }

  function arrCap(addr) {
    return Number(hLoadI64(addr + 16));
  }

  function arrBufAddr(addr) {
    return addrOf(hLoadI64(addr + 24));
  }

  function arrGetByAddr(addr, index) {
    return hLoadI64(arrBufAddr(addr) + 16 + index * 8);
  }

  function arrSetByAddr(addr, index, word) {
    hStoreI64(arrBufAddr(addr) + 16 + index * 8, word);
  }

  function growArrayBuffer(addr) {
    var cap = arrCap(addr);
    var newCap = Math.max(1, cap * 2);
    var len = arrLen(addr);
    var oldBuf = arrBufAddr(addr);
    var buf = allocObject(K_ARRBUF, newCap, newCap * 8);
    for (var i = 0; i < len; i++) {
      hStoreI64(buf + 16 + i * 8, hLoadI64(oldBuf + 16 + i * 8));
    }
    hStoreI64(addr + 16, BigInt(newCap));
    hStoreI64(addr + 24, ptrWord(buf));
  }

  function pushInPlace(addr, word) {
    var len = arrLen(addr);
    if (len >= arrCap(addr)) {
      growArrayBuffer(addr);
    }
    arrSetByAddr(addr, len, word);
    hStoreU32(addr + 4, len + 1);
  }

  function arrayWords(word) {
    var addr = addrOf(word);
    var out = [];
    for (var i = 0; i < arrLen(addr); i++) {
      out.push(arrGetByAddr(addr, i));
    }
    return out;
  }

  /* -- maps (by address) ----------------------------------------------- */

  function mapAddrOf(word) {
    var addr = addrOf(word);
    if (addr < 0) return -1;
    var kind = hLoadU32(addr);
    if (kind === K_MAP) return addr;
    if (kind === K_STORE) return addrOf(hLoadI64(addr + 16));
    return -1;
  }

  function mapCount(addr) {
    return hLoadU32(addr + 4);
  }

  function mapCap(addr) {
    return Number(hLoadI64(addr + 16));
  }

  function mapPairsAddr(addr) {
    return addrOf(hLoadI64(addr + 24));
  }

  function mapOrderAddr(addr) {
    return addrOf(hLoadI64(addr + 32));
  }

  function mapSlotAt(addr, orderIndex) {
    var word = hLoadI64(mapOrderAddr(addr) + 16 + orderIndex * 8);
    var slot = intValueOf(word);
    return slot === null ? -1 : Number(slot);
  }

  function mapPairWord(addr, slot, which) {
    return hLoadI64(mapPairsAddr(addr) + 16 + slot * 16 + which * 8);
  }

  function mapFind(addr, keyWord) {
    for (var oi = 0; oi < mapCount(addr); oi++) {
      var slot = mapSlotAt(addr, oi);
      if (slot >= 0 && keyEquals(mapPairWord(addr, slot, 0), keyWord)) {
        return slot;
      }
    }
    return -1;
  }

  function growMap(addr) {
    var oldCap = mapCap(addr);
    var newCap = Math.max(4, oldCap * 2);
    var count = mapCount(addr);
    var oldPairs = mapPairsAddr(addr);
    var pairs = allocObject(K_MAPBUF, newCap * 2, newCap * 16);
    var order = allocObject(K_ARRBUF, newCap, newCap * 8);
    for (var oi = 0; oi < count; oi++) {
      var slot = mapSlotAt(addr, oi);
      hStoreI64(pairs + 16 + oi * 16, hLoadI64(oldPairs + 16 + slot * 16));
      hStoreI64(pairs + 16 + oi * 16 + 8, hLoadI64(oldPairs + 16 + slot * 16 + 8));
      hStoreI64(order + 16 + oi * 8, wordOfInt(oi));
    }
    hStoreI64(addr + 16, BigInt(newCap));
    hStoreI64(addr + 24, ptrWord(pairs));
    hStoreI64(addr + 32, ptrWord(order));
  }

  function mapSetByAddr(addr, keyWord, valueWord) {
    keyOf(keyWord);
    var slot = mapFind(addr, keyWord);
    if (slot >= 0) {
      hStoreI64(mapPairsAddr(addr) + 16 + slot * 16 + 8, valueWord);
      return valueWord;
    }
    if (mapCount(addr) >= mapCap(addr)) {
      growMap(addr);
    }
    var at = mapCount(addr);
    hStoreI64(mapPairsAddr(addr) + 16 + at * 16, keyWord);
    hStoreI64(mapPairsAddr(addr) + 16 + at * 16 + 8, valueWord);
    hStoreI64(mapOrderAddr(addr) + 16 + at * 8, wordOfInt(at));
    hStoreU32(addr + 4, at + 1);
    return valueWord;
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
    if (kindOf(left) === "str") return heapText(left) === heapText(right);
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

  function keyEquals(left, right) {
    var li = intValueOf(left);
    var ri = intValueOf(right);
    if (li !== null && ri !== null) return li === ri;
    if (kindOf(left) === "str" && kindOf(right) === "str") {
      return heapText(left) === heapText(right);
    }
    if (kindOf(left) === "bool" && kindOf(right) === "bool") {
      return tagOf(left) === tagOf(right);
    }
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
  // spelling. A reactive signal or reactive array is a hash handle in both
  // Go engines, so `type(...)` answers HASH there and must answer HASH here.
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
      case "rarr":
      case "signal":
        return "HASH";
      case "opt":
        return "OPTIONAL";
      case "res":
        return "RESULT";
      case "fn":
        return "FUNCTION";
      case "cell":
        return "CAPTURE_CELL";
      case "future":
        return "FUTURE";
      default:
        return "OBJECT";
    }
  }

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
      var a = heapText(left);
      var b = heapText(right);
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
  // Hashable set. Floats and null were once accepted here (and hashed by
  // bits in the C map) while the Go engines raised, so `{1.5: "x"}[1.5]`
  // gave three different answers in three engines. Construction and
  // indexing refuse by name through keyOf; the checked operations
  // (get/hasKey) use tryKeyOf and answer absent, matching Hash.Get.
  function keyOf(word) {
    var kind = kindOf(word);
    if (kind === "str") return "s:" + heapText(word);
    if (kind === "int") return "i:" + intValueOf(word).toString();
    if (kind === "bool") return "b:" + (tagOf(word) === TAG_TRUE ? "1" : "0");
    throw new Error("unusable as hash key: " + typeName(word));
  }

  function tryKeyOf(word) {
    try {
      keyOf(word);
      return true;
    } catch (e) {
      return false;
    }
  }

  function isMapKind(word) {
    var kind = kindOf(word);
    return kind === "map" || kind === "store";
  }

  function isArrayKind(word) {
    var kind = kindOf(word);
    return kind === "arr" || kind === "rarr";
  }

  function runesOf(word) {
    return Array.from(heapText(word));
  }

  function indexGet(container, key) {
    if (isArrayKind(container)) {
      var index = intValueOf(key);
      if (index === null) {
        throw new Error("array index must be an integer");
      }
      var at = Number(index);
      var addr = addrOf(container);
      if (at < 0 || at >= arrLen(addr)) return NIL;
      return arrGetByAddr(addr, at);
    }
    if (isMapKind(container)) {
      keyOf(key);
      var mapAddr = mapAddrOf(container);
      var slot = mapFind(mapAddr, key);
      return slot >= 0 ? mapPairWord(mapAddr, slot, 1) : NIL;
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
    if (isArrayKind(container)) {
      var index = intValueOf(key);
      if (index === null) {
        throw new Error("array index must be an integer");
      }
      var addr = addrOf(container);
      var at = Number(index);
      if (at < 0 || at >= arrLen(addr)) {
        throw new Error("index out of bounds: " + index.toString());
      }
      arrSetByAddr(addr, at, value);
      return value;
    }
    if (isMapKind(container)) {
      return mapSetByAddr(mapAddrOf(container), key, value);
    }
    throw new Error(
      "index assignment not supported on " + typeName(container),
    );
  }

  function arrayAddrOf(word) {
    if (!isArrayKind(word)) {
      throw new Error("expected an array, got " + typeName(word));
    }
    return addrOf(word);
  }

  function mapAddrChecked(word) {
    if (!isMapKind(word)) {
      throw new Error("expected a hash, got " + typeName(word));
    }
    return mapAddrOf(word);
  }

  function callArgs(word) {
    return arrayWords(word);
  }

  /* -- builtins ---------------------------------------------------- */

  function builtin(name, args) {
    switch (name) {
      case "len": {
        var value = args[0];
        var kind = kindOf(value);
        if (kind === "str") return wordOfInt(runesOf(value).length);
        if (isArrayKind(value)) return wordOfInt(arrLen(addrOf(value)));
        if (isMapKind(value)) return wordOfInt(mapCount(mapAddrOf(value)));
        throw new Error("argument to `len` not supported, got " + typeName(value));
      }
      case "first": {
        var items = arrayWords(args[0]);
        return items.length ? items[0] : NIL;
      }
      case "last": {
        var lastItems = arrayWords(args[0]);
        return lastItems.length ? lastItems[lastItems.length - 1] : NIL;
      }
      case "rest": {
        var restItems = arrayWords(args[0]);
        if (!restItems.length) return NIL;
        return wordOfArray(restItems.slice(1));
      }
      case "push":
      case "append": {
        var pushItems = arrayWords(args[0]);
        return wordOfArray(pushItems.concat([args[1]]));
      }
      case "reverse": {
        return wordOfArray(arrayWords(args[0]).slice().reverse());
      }
      case "sort": {
        var sorted = arrayWords(args[0]).slice();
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
            return heapText(a) < heapText(b) ? -1 : heapText(a) > heapText(b) ? 1 : 0;
          }
          var av = firstKind === "int" ? intValueOf(a) : floatValueOf(a);
          var bv = firstKind === "int" ? intValueOf(b) : floatValueOf(b);
          return av < bv ? -1 : av > bv ? 1 : 0;
        });
        return wordOfArray(sorted);
      }
      case "keys": {
        var mapAddr = mapAddrChecked(args[0]);
        var keyed = [];
        for (var ki = 0; ki < mapCount(mapAddr); ki++) {
          keyed.push(mapPairWord(mapAddr, mapSlotAt(mapAddr, ki), 0));
        }
        return wordOfArray(keyed);
      }
      case "values": {
        var valueAddr = mapAddrChecked(args[0]);
        var valued = [];
        for (var vi = 0; vi < mapCount(valueAddr); vi++) {
          valued.push(mapPairWord(valueAddr, mapSlotAt(valueAddr, vi), 1));
        }
        return wordOfArray(valued);
      }
      case "hasKey": {
        var table = mapAddrChecked(args[0]);
        return wordOfBool(tryKeyOf(args[1]) && mapFind(table, args[1]) >= 0);
      }
      case "indexOf": {
        var haystack = arrayWords(args[0]);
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
          var index = intValueOf(args[1]);
          if (index === null) {
            throw new Error("array index must be an integer");
          }
          var at = Number(index);
          var arrAddr = addrOf(args[0]);
          if (at < 0 || at >= arrLen(arrAddr)) {
            return wordOfOptional(false);
          }
          return wordOfOptional(true, arrGetByAddr(arrAddr, at));
        }
        if (containerKind === "map" || containerKind === "store") {
          if (!tryKeyOf(args[1])) return wordOfOptional(false);
          var getAddr = mapAddrOf(args[0]);
          var slot = mapFind(getAddr, args[1]);
          return slot >= 0
            ? wordOfOptional(true, mapPairWord(getAddr, slot, 1))
            : wordOfOptional(false);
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
        var joinItems = arrayWords(args[0]);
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
        var sourceAddr = mapAddrOf(args[0]);
        if (sourceAddr < 0 || kindOf(args[0]) !== "map") {
          throw new Error("first argument to `set` must be HASH, got " + typeName(args[0]));
        }
        keyOf(args[1]);
        var copied = allocMapObject(mapCount(sourceAddr));
        for (var si = 0; si < mapCount(sourceAddr); si++) {
          var sslot = mapSlotAt(sourceAddr, si);
          mapSetByAddr(
            copied,
            mapPairWord(sourceAddr, sslot, 0),
            mapPairWord(sourceAddr, sslot, 1),
          );
        }
        mapSetByAddr(copied, args[1], args[2]);
        return ptrWord(copied);
      }
      case "str":
        return wordOfString(inspect(args[0]));
      case "int": {
        var value = args[0];
        if (isInt(value)) return wordOfInt(intValueOf(value));
        if (isFloat(value)) return wordOfInt(BigInt(Math.trunc(floatValueOf(value))));
        if (kindOf(value) === "str") {
          try {
            return wordOfInt(BigInt(heapText(value)));
          } catch (e) {
            throw new Error("could not parse " + JSON.stringify(heapText(value)) + " as integer");
          }
        }
        throw new Error("argument to `int` not supported, got " + typeName(value));
      }
      case "type":
        return wordOfString(engineTypeName(args[0]));
      case "isNull":
        return wordOfBool(isPtr(args[0]) === false && args[0] === NIL);
      case "isSome": {
        return wordOfBool(
          isPtr(args[0]) &&
            kindNumOf(args[0]) === K_OPT &&
            hLoadI64(addrOf(args[0]) + 24) !== 0n,
        );
      }
      case "isNone": {
        return wordOfBool(
          isPtr(args[0]) &&
            kindNumOf(args[0]) === K_OPT &&
            hLoadI64(addrOf(args[0]) + 24) === 0n,
        );
      }
      case "isOk": {
        return wordOfBool(
          isPtr(args[0]) &&
            kindNumOf(args[0]) === K_RES &&
            hLoadI64(addrOf(args[0]) + 24) !== 0n,
        );
      }
      case "isErr": {
        return wordOfBool(
          isPtr(args[0]) &&
            kindNumOf(args[0]) === K_RES &&
            hLoadI64(addrOf(args[0]) + 24) === 0n,
        );
      }
      case "unwrap": {
        if (isPtr(args[0]) && kindNumOf(args[0]) === K_OPT) {
          if (hLoadI64(addrOf(args[0]) + 24) !== 0n) {
            return hLoadI64(addrOf(args[0]) + 16);
          }
          throw new Error("unwrap failed on None");
        }
        if (isPtr(args[0]) && kindNumOf(args[0]) === K_RES) {
          if (hLoadI64(addrOf(args[0]) + 24) !== 0n) {
            return hLoadI64(addrOf(args[0]) + 16);
          }
          throw new Error(
            "unwrap failed on Err: " + inspect(hLoadI64(addrOf(args[0]) + 16)),
          );
        }
        throw new Error(
          "argument to `unwrap` must be RESULT or OPTIONAL, got " +
            typeName(args[0]),
        );
      }
      case "unwrapOr": {
        if (isPtr(args[0]) && kindNumOf(args[0]) === K_OPT) {
          return hLoadI64(addrOf(args[0]) + 24) !== 0n
            ? hLoadI64(addrOf(args[0]) + 16)
            : args[1];
        }
        if (isPtr(args[0]) && kindNumOf(args[0]) === K_RES) {
          return hLoadI64(addrOf(args[0]) + 24) !== 0n
            ? hLoadI64(addrOf(args[0]) + 16)
            : args[1];
        }
        throw new Error(
          "first argument to `unwrapOr` must be RESULT or OPTIONAL, got " +
            typeName(args[0]),
        );
      }
      case "errValue": {
        if (!isPtr(args[0]) || kindNumOf(args[0]) !== K_RES) {
          throw new Error("`errValue` expects a RESULT, got " + typeName(args[0]));
        }
        if (hLoadI64(addrOf(args[0]) + 24) !== 0n) {
          throw new Error(
            "`errValue` on Ok returns nothing: the value is " +
              inspect(hLoadI64(addrOf(args[0]) + 16)),
          );
        }
        return hLoadI64(addrOf(args[0]) + 16);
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
      case "signal": {
        var signalAddr = allocObject(K_SIGNAL, 0, 16);
        hStoreI64(signalAddr + 16, args[0]);
        hStoreI64(signalAddr + 24, 0n);
        return ptrWord(signalAddr);
      }
      case "sget": {
        if (!isPtr(args[0]) || kindNumOf(args[0]) !== K_SIGNAL) {
          throw new Error("`sget` expects a signal, got " + typeName(args[0]));
        }
        return hLoadI64(addrOf(args[0]) + 16);
      }
      case "sset": {
        if (!isPtr(args[0]) || kindNumOf(args[0]) !== K_SIGNAL) {
          throw new Error("`sset` expects a signal, got " + typeName(args[0]));
        }
        var targetAddr = addrOf(args[0]);
        hStoreI64(targetAddr + 16, args[1]);
        hStoreI64(targetAddr + 24, hLoadI64(targetAddr + 24) + 1n);
        return NIL;
      }
      case "sver": {
        if (!isPtr(args[0]) || kindNumOf(args[0]) !== K_SIGNAL) {
          throw new Error("`sver` expects a signal, got " + typeName(args[0]));
        }
        return wordOfInt(hLoadI64(addrOf(args[0]) + 24));
      }
      case "store": {
        var inner = mapAddrOf(args[0]);
        if (inner < 0 || kindOf(args[0]) !== "map") {
          throw new Error("`store` expects a hash, got " + typeName(args[0]));
        }
        var storeAddr = allocObject(K_STORE, 0, 8);
        hStoreI64(storeAddr + 16, ptrWord(inner));
        return ptrWord(storeAddr);
      }
      case "store_get": {
        if (!isPtr(args[0]) || kindNumOf(args[0]) !== K_STORE) {
          throw new Error("`store_get` expects a store, got " + typeName(args[0]));
        }
        if (kindOf(args[1]) !== "str") {
          throw new Error(
            "key for `store_get` must be STRING, got " + typeName(args[1]),
          );
        }
        var storeInner = mapAddrOf(args[0]);
        var storeSlot = mapFind(storeInner, args[1]);
        return storeSlot >= 0 ? mapPairWord(storeInner, storeSlot, 1) : NIL;
      }
      case "store_set": {
        if (!isPtr(args[0]) || kindNumOf(args[0]) !== K_STORE) {
          throw new Error("`store_set` expects a store, got " + typeName(args[0]));
        }
        if (kindOf(args[1]) !== "str") {
          throw new Error(
            "key for `store_set` must be STRING, got " + typeName(args[1]),
          );
        }
        mapSetByAddr(mapAddrOf(args[0]), args[1], args[2]);
        return args[2];
      }
      case "reactiveArray": {
        var rarrAddr = allocArrayObject(K_RARR, args.length);
        hStoreU32(rarrAddr + 4, args.length);
        for (var ri = 0; ri < args.length; ri++) {
          arrSetByAddr(rarrAddr, ri, args[ri]);
        }
        return ptrWord(rarrAddr);
      }
      case "ra_push": {
        if (!isPtr(args[0]) || kindNumOf(args[0]) !== K_RARR) {
          throw new Error("`ra_push` expects a reactive array, got " + typeName(args[0]));
        }
        pushInPlace(addrOf(args[0]), args[1]);
        return NIL;
      }
      case "ra_len": {
        if (!isPtr(args[0]) || kindNumOf(args[0]) !== K_RARR) {
          throw new Error("`ra_len` expects a reactive array, got " + typeName(args[0]));
        }
        return wordOfInt(arrLen(addrOf(args[0])));
      }
      case "ra_get": {
        if (!isPtr(args[0]) || kindNumOf(args[0]) !== K_RARR) {
          throw new Error("`ra_get` expects a reactive array, got " + typeName(args[0]));
        }
        var reactiveAddr = addrOf(args[0]);
        var reactiveIndex = Number(intValueOf(args[1]) || 0n);
        if (reactiveIndex < 0 || reactiveIndex >= arrLen(reactiveAddr)) return NIL;
        return arrGetByAddr(reactiveAddr, reactiveIndex);
      }
      case "ra_set": {
        if (!isPtr(args[0]) || kindNumOf(args[0]) !== K_RARR) {
          throw new Error("`ra_set` expects a reactive array, got " + typeName(args[0]));
        }
        var reactiveSetAddr = addrOf(args[0]);
        var reactiveAt = Number(intValueOf(args[1]) || 0n);
        if (reactiveAt < 0 || reactiveAt >= arrLen(reactiveSetAddr)) {
          throw new Error("index out of bounds: " + reactiveAt);
        }
        arrSetByAddr(reactiveSetAddr, reactiveAt, args[2]);
        return args[2];
      }
      case "batch_begin":
      case "batch_end":
        return NIL;
      case "cancel": {
        if (!isPtr(args[0]) || kindNumOf(args[0]) !== K_FUTURE) {
          throw new Error(
            "argument to `cancel` must be a future, got " +
              engineTypeName(args[0]),
          );
        }
        hStoreI64(addrOf(args[0]) + 24, 1n);
        return NIL;
      }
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

    // attach remembers the instantiated module and resets the allocator
    // header, because a second program must not read the first program's
    // heap. It refuses a module whose ABI version it does not implement.
    attach: function (instance) {
      this._instance = instance || null;
      var mem =
        instance && instance.exports && instance.exports.memory;
      this._memory = mem || null;
      this._strings = new Map();
      this._virtualNowMs = null;
      _liveAfterCollect = 0;
      _freeBytes = 0;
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
      if (instance && instance.exports && instance.exports.__nil_hdr) {
        _hdrAddr = instance.exports.__nil_hdr.value;
        _heapStart = hdrField(32);
        _frameStart = hdrField(40);
        setHdrField(0, _heapStart);
        setHdrField(8, 0);
        setHdrField(16, _frameStart);
        setHdrField(24, 0);
      }
      return this;
    },

    // makeImportObject builds the import object a NilLang module expects.
    makeImportObject: function () {
      var self = this;
      function invokeClosure(closure, args) {
        if (!isPtr(closure) || kindNumOf(closure) !== K_FN) {
          throw new Error("cannot call: " + typeName(closure));
        }
        if (!self._instance || !self._instance.exports.__nil_invoke) {
          throw new Error("nil_call: module has no __nil_invoke export");
        }
        var fnid = hLoadU32(addrOf(closure) + 16);
        return self._instance.exports.__nil_invoke(fnid, closure, args);
      }
      function closureCapturesAddr(closure) {
        var addr = addrOf(closure);
        return addrOf(hLoadI64(addr + 24));
      }
      function closureCellAddr(closure, index) {
        var captures = closureCapturesAddr(closure);
        var cellWord = arrGetByAddr(captures, Number(index));
        var cellAddr = addrOf(cellWord);
        if (cellAddr < 0 || hLoadU32(cellAddr) !== K_CELL) {
          throw new Error("closure capture is not a cell");
        }
        return cellAddr;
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
            cached = allocStringBytes(
              by().slice(offset >>> 0, (offset >>> 0) + (length >>> 0)),
            );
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
          // Capacity is a hint: literal building pushes each element in
          // place through the buffer indirection, so the array object's
          // identity never changes when its buffer grows.
          return ptrWord(allocArrayObject(K_ARR, Number(capacity)));
        },
        nil_array_push: function (array, value) {
          pushInPlace(addrOf(array), value);
          return array;
        },
        nil_array_at: function (array, index) {
          if (!isPtr(array)) return NIL;
          var addr = addrOf(array);
          var at = Number(index);
          if (at < 0 || at >= arrLen(addr)) return NIL;
          return arrGetByAddr(addr, at);
        },
        nil_map_new: function (capacity) {
          return ptrWord(allocMapObject(Number(capacity)));
        },
        nil_map_set: function (map, key, value) {
          mapSetByAddr(mapAddrOf(map), key, value);
          return value;
        },
        nil_builtin: function (namePtr, nameLen, args) {
          return builtin.call(
            self,
            self.readString(namePtr, nameLen),
            callArgs(args),
          );
        },
        nil_cell_new: function (value) {
          var addr = allocObject(K_CELL, 0, 8);
          hStoreI64(addr + 16, value);
          return ptrWord(addr);
        },
        // Lenient like the C runtime's nil_local_get/set: a slot that does
        // not hold a cell yet reads as itself, and setting it answers the
        // value. With a cell in the slot, get reads through it and set
        // answers the cell, preserving the sharing.
        nil_cell_get: function (cell) {
          if (isPtr(cell) && kindNumOf(cell) === K_CELL) {
            return hLoadI64(addrOf(cell) + 16);
          }
          return cell;
        },
        nil_cell_set: function (cell, value) {
          if (isPtr(cell) && kindNumOf(cell) === K_CELL) {
            hStoreI64(addrOf(cell) + 16, value);
            return cell;
          }
          return value;
        },
        nil_closure_new: function (id, captures) {
          var addr = allocObject(K_FN, 0, 16);
          hStoreU32(addr + 16, Number(id));
          hStoreI64(addr + 24, captures);
          return ptrWord(addr);
        },
        nil_function: function (id) {
          var empty = ptrWord(allocArrayObject(K_ARR, 0));
          var addr = allocObject(K_FN, 0, 16);
          hStoreU32(addr + 16, Number(id));
          hStoreI64(addr + 24, empty);
          return ptrWord(addr);
        },
        nil_closure_get: function (closure, index) {
          // Lenient like C nil_cell_get: a capture slot holding a plain
          // value (the component hash capture in generated helpers) reads
          // as itself; a cell slot reads through.
          var captures = closureCapturesAddr(closure);
          var cellWord = arrGetByAddr(captures, Number(index));
          if (isPtr(cellWord) && kindNumOf(cellWord) === K_CELL) {
            return hLoadI64(addrOf(cellWord) + 16);
          }
          return cellWord;
        },
        nil_closure_set: function (closure, index, value) {
          hStoreI64(closureCellAddr(closure, index) + 16, value);
          return value;
        },
        nil_closure_cell: function (closure, index) {
          var captures = closureCapturesAddr(closure);
          return arrGetByAddr(captures, Number(index));
        },
        nil_call: function (closure, args) {
          return invokeClosure(closure, args);
        },
        nil_task_new: function (closure) {
          // Eager by necessity: a single-threaded host has no worker to
          // hand the body to, so the task settles now and the future
          // carries its value. See CONCURRENCY.md for the scheduling note
          // this implies for compiled engines.
          var result = invokeClosure(closure, ptrWord(allocArrayObject(K_ARR, 0)));
          var addr = allocObject(K_FUTURE, 0, 16);
          hStoreI64(addr + 16, result);
          hStoreI64(addr + 24, 0n);
          return ptrWord(addr);
        },
        nil_await: function (future) {
          if (!isPtr(future) || kindNumOf(future) !== K_FUTURE) {
            throw new Error(
              "cannot await non-future value: " + typeName(future),
            );
          }
          if (hLoadI64(addrOf(future) + 24) !== 0n) {
            throw new Error("task cancelled");
          }
          return hLoadI64(addrOf(future) + 16);
        },
        nil_none: function () {
          return wordOfOptional(false);
        },
        nil_panic: function (messagePtr, messageLength) {
          throw new Error(self.readString(messagePtr, messageLength));
        },
        nil_gc_point: function () {
          maybeCollect();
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
      if (!memory) return "";
      var bytes = new Uint8Array(
        memory.buffer,
        ptr >>> 0,
        len >>> 0,
      );
      return utf8Decode(bytes);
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

  if (typeof module !== "undefined" && module.exports) {
    module.exports = NilRuntime;
  }
  global.NilRuntime = NilRuntime;
})(typeof globalThis !== "undefined" ? globalThis : this);
