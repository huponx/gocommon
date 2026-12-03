// Package currency holds what every service that stores money needs to agree on: which currencies exist and how many
// decimal places their minor unit has. An amount is always stored as an integer in the minor unit of its currency
// (VND has none, USD has cents), so the table lives here and not in each service.
package currency

import (
	"math"
	"math/big"
	"strings"
)

// exponents are the decimal places of the currencies the apps know (ISO 4217).
var exponents = map[string]int{
	"VND": 0, "JPY": 0, "KRW": 0, "USD": 2, "EUR": 2, "GBP": 2, "AUD": 2, "CAD": 2, "SGD": 2, "CNY": 2, "THB": 2,
	"CHF": 2, "HKD": 2, "NZD": 2, "MYR": 2, "IDR": 2, "PHP": 2, "INR": 2, "TWD": 2,
}

// Exponent returns the decimal places of a currency (case-insensitive) and whether the currency is known.
func Exponent(code string) (int, bool) {
	e, ok := exponents[strings.ToUpper(code)]
	return e, ok
}

// Known reports whether the currency is one the apps know. The code must be upper case, as it is stored.
func Known(code string) bool {
	_, ok := exponents[code]
	return ok
}

// Codes lists the known currencies, in no particular order.
func Codes() []string {
	out := make([]string, 0, len(exponents))
	for c := range exponents {
		out = append(out, c)
	}
	return out
}

var (
	bpDivisor = big.NewInt(10000)
	bpHalf    = big.NewInt(5000)
)

// PercentOf returns amountMinor * bp / 10000 (bp is basis points: 100 = 1%), rounded half up: a result exactly halfway
// between two integers goes to the larger magnitude, so 2.5 becomes 3 and -2.5 becomes -3 (negatives round
// symmetrically, so a refund of a fee is the exact opposite of the fee). The product is computed with arbitrary
// precision, so it never overflows in the middle; a final result outside int64 saturates at the int64 limits.
func PercentOf(amountMinor, bp int64) int64 {
	p := new(big.Int).Mul(big.NewInt(amountMinor), big.NewInt(bp))
	neg := p.Sign() < 0
	p.Abs(p)
	p.Add(p, bpHalf)
	p.Quo(p, bpDivisor)
	if neg {
		p.Neg(p)
	}
	if !p.IsInt64() {
		if neg {
			return math.MinInt64
		}
		return math.MaxInt64
	}
	return p.Int64()
}
