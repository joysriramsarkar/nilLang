package wasm

import (
	"fmt"
	"strings"
	"testing"
)

// TestFrameRegionSizesToLargestFrame pins the adaptive frame region: a
// function with more slots than the minimum region holds at the depth cap
// (4MiB / (1024 frames * 8B) = 512 slots) grows the region, rounded to
// pages and clamped at the maximum.
func TestFrameRegionSizesToLargestFrame(t *testing.T) {
	var b strings.Builder
	b.WriteString("fn wide(n) {\n")
	for i := 0; i < 600; i++ {
		fmt.Fprintf(&b, "let v%d = n + %d;\n", i, i)
	}
	b.WriteString("return v599;\n}\nwide(1);\n")

	layout := newLayout(lowerSource(t, b.String()))
	if layout.frameBytes <= wasmMinFrameBytes {
		t.Errorf("frameBytes = %d, want > minimum %d for a 600-local frame at depth 1024",
			layout.frameBytes, wasmMinFrameBytes)
	}
	if layout.frameBytes > wasmMaxFrameBytes {
		t.Errorf("frameBytes = %d exceeds maximum %d", layout.frameBytes, wasmMaxFrameBytes)
	}
	if layout.frameBytes%4096 != 0 {
		t.Errorf("frameBytes = %d is not page aligned", layout.frameBytes)
	}

	small := newLayout(lowerSource(t, "let x = 1; x;"))
	if small.frameBytes != wasmMinFrameBytes {
		t.Errorf("small program frameBytes = %d, want the %d floor",
			small.frameBytes, wasmMinFrameBytes)
	}
}
