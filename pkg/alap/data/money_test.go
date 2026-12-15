package data

import (
	"math"
	"testing"
)

func TestMoneyArithmetic(t *testing.T) {
	// ৳12.50 + ৳2.50 = ৳15.00
	m1 := NewMoney(1250, "BDT")
	m2 := NewMoney(250, "BDT")

	sum := m1.Add(m2)
	if sum.Minor != 1500 {
		t.Fatalf("expected 1500, got %d", sum.Minor)
	}
	if sum.Format() != "৳15.00" {
		t.Fatalf("expected ৳15.00, got %s", sum.Format())
	}

	diff := m1.Sub(m2)
	if diff.Minor != 1000 {
		t.Fatalf("expected 1000, got %d", diff.Minor)
	}

	// Multiplication by scalar: ৳12.50 * 2 = ৳25.00
	mul, err := m1.Mul(2.0)
	if err != nil || mul.Minor != 2500 {
		t.Fatalf("expected 2500, got %d (err %v)", mul.Minor, err)
	}

	// Multiplication by quantity: ৳20.00/kg * 2.5 kg = ৳50.00
	unitPrice := NewMoney(2000, "BDT")
	total, err := unitPrice.MulQty(2500, 1000)
	if err != nil || total.Minor != 5000 {
		t.Fatalf("expected 5000 (৳50.00), got %d (err %v)", total.Minor, err)
	}

	// Overflow is reported, not wrapped into a plausible-looking total.
	if _, err := NewMoney(math.MaxInt64, "BDT").Mul(2.0); err != ErrOverflow {
		t.Fatalf("expected ErrOverflow from Mul, got %v", err)
	}
	if _, err := NewMoney(math.MaxInt64, "BDT").MulQty(2, 1); err != ErrOverflow {
		t.Fatalf("expected ErrOverflow from MulQty, got %v", err)
	}
}

func TestParseMoney(t *testing.T) {
	m, err := ParseMoney("1,250.75", "BDT")
	if err != nil {
		t.Fatalf("ParseMoney error: %v", err)
	}
	if m.Minor != 125075 {
		t.Fatalf("expected 125075, got %d", m.Minor)
	}
	if m.Format() != "৳1,250.75" {
		t.Fatalf("expected ৳1,250.75, got %s", m.Format())
	}
}

func TestDecimalArithmetic(t *testing.T) {
	d1 := NewDecimal(1.1)
	d2 := NewDecimal(2.2)

	sum := d1.Add(d2)
	// 1.1 + 2.2 = 3.3 without IEEE floating point 3.3000000000000003 drift
	if sum.Float64() < 3.299 || sum.Float64() > 3.301 {
		t.Fatalf("expected ~3.3, got %f", sum.Float64())
	}
}

func TestMoneyCheckedArithmetic(t *testing.T) {
	m1 := FromMinor(5000, "BDT")
	m2 := FromMinor(3000, "BDT")

	sum, err := m1.AddChecked(m2)
	if err != nil || sum.Minor != 8000 {
		t.Fatalf("AddChecked failed: %v, sum=%d", err, sum.Minor)
	}

	diff, err := m1.SubChecked(m2)
	if err != nil || diff.Minor != 2000 {
		t.Fatalf("SubChecked failed: %v, diff=%d", err, diff.Minor)
	}

	// Currency mismatch detection
	mUSD := FromMinor(100, "USD")
	_, err = m1.AddChecked(mUSD)
	if err != ErrCurrencyMismatch {
		t.Fatalf("Expected ErrCurrencyMismatch, got %v", err)
	}

	// MulDecimalChecked: ৳50.00 * 2.5 = ৳125.00
	dec, _ := ParseDecimal("2.5")
	mul, err := m1.MulDecimalChecked(dec)
	if err != nil || mul.Minor != 12500 {
		t.Fatalf("MulDecimalChecked failed: %v, minor=%d", err, mul.Minor)
	}

	// Overflow detection: math.MaxInt64 + 1
	maxM := FromMinor(1<<62, "BDT")
	_, err = maxM.AddChecked(maxM)
	if err != ErrOverflow {
		t.Fatalf("Expected ErrOverflow on large addition, got %v", err)
	}
}
