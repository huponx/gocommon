package currency

import (
	"math"
	"testing"
)

func TestExponentAndKnown(t *testing.T) {
	tests := []struct {
		code  string
		exp   int
		known bool // Known is case-sensitive
		expOK bool // Exponent is not
	}{
		{"VND", 0, true, true}, {"JPY", 0, true, true}, {"KRW", 0, true, true},
		{"USD", 2, true, true}, {"usd", 2, false, true}, {"TWD", 2, true, true},
		{"XXX", 0, false, false}, {"", 0, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			e, ok := Exponent(tt.code)
			if e != tt.exp || ok != tt.expOK {
				t.Errorf("Exponent(%q) = %d, %v", tt.code, e, ok)
			}
			if Known(tt.code) != tt.known {
				t.Errorf("Known(%q) = %v", tt.code, !tt.known)
			}
		})
	}
}

func TestCodes(t *testing.T) {
	cs := Codes()
	if len(cs) != 19 {
		t.Fatalf("want 19 codes, got %d", len(cs))
	}
	for _, c := range cs {
		if !Known(c) {
			t.Errorf("%s listed but not known", c)
		}
	}
}

func TestPercentOf(t *testing.T) {
	tests := []struct {
		name       string
		amount, bp int64
		want       int64
	}{
		{"zero amount", 0, 250, 0},
		{"zero bp", 12345, 0, 0},
		{"exact", 10000, 250, 250},
		{"half rounds up", 5, 5000, 3},       // 2.5
		{"below half", 4, 3000, 1},           // 1.2
		{"just below half", 9999, 5, 5},      // 4.9995
		{"exactly .5 odd", 1, 5000, 1},       // 0.5
		{"exactly .5 even base", 3, 5000, 2}, // 1.5
		{"one percent of 99", 99, 100, 1},    // 0.99
		{"tiny", 1, 1, 0},                    // 0.0001
		{"over 100 percent", 100, 15000, 150},
		{"negative half away from zero", -5, 5000, -3},
		{"negative exact", -10000, 250, -250},
		{"negative below half", -4, 3000, -1},
		{"negative bp", 10000, -250, -250},
		{"both negative", -10000, -250, 250},
		{"large no overflow", math.MaxInt64, 10000, math.MaxInt64},
		{"large half", math.MaxInt64, 5000, math.MaxInt64/2 + 1}, // 4611686018427387903.5
		{"large min", math.MinInt64, 10000, math.MinInt64},
		{"saturates", math.MaxInt64, 20000, math.MaxInt64},
		{"saturates negative", math.MinInt64, 20000, math.MinInt64},
		{"big product", 9_000_000_000_000_000_000, 1234, 1_110_600_000_000_000_000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PercentOf(tt.amount, tt.bp); got != tt.want {
				t.Errorf("PercentOf(%d, %d) = %d, want %d", tt.amount, tt.bp, got, tt.want)
			}
		})
	}
}
