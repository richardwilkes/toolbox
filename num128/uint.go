// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package num128

import (
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"math/bits"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/richardwilkes/toolbox/v2/errs"
)

const (
	divBinaryShiftThreshold = 16
	divByZero               = "divide by zero"
	bit32                   = uint64(1) << 32
)

// MaxUint is the maximum value representable by a Uint.
var MaxUint = Uint{hi: math.MaxUint64, lo: math.MaxUint64}

var (
	intSize                     = 32 << (^uint(0) >> 63)
	maxUint64Float              = float64(math.MaxUint64)
	maxRepresentableUint64Float = math.Nextafter(maxUint64Float, 0)
	maxRepresentableUintFloat   = math.Nextafter(float64(340282366920938463463374607431768211455), 0)
	wrapUint64Float             = float64(math.MaxUint64) + 1
	errNoFloat64                = errors.New("no float64 conversion for json/yaml")
	errDoesNotFitInInt64        = errors.New("does not fit in int64")
)

// RandomSource defines the method required of a source of random bits. This is a subset of the rand.Source64 interface.
type RandomSource interface {
	Uint64() uint64
}

// Uint represents an unsigned 128-bit integer.
type Uint struct {
	hi uint64
	lo uint64
}

// UintFrom64 creates a Uint from a uint64 value.
func UintFrom64(v uint64) Uint {
	return Uint{lo: v}
}

// UintFromFloat64 creates a Uint from a float64 value.
func UintFromFloat64(f float64) Uint {
	switch {
	case f <= 0 || f != f: // <= 0 or NaN
		return Uint{}
	case f <= maxRepresentableUint64Float:
		return Uint{lo: uint64(f)}
	case f <= maxRepresentableUintFloat:
		return Uint{
			hi: uint64(f / wrapUint64Float),
			lo: uint64(math.Mod(f, wrapUint64Float)),
		}
	default:
		return MaxUint
	}
}

// UintFromBigInt creates a Uint from a big.Int.
func UintFromBigInt(v *big.Int) Uint {
	if v.Sign() < 0 {
		return Uint{}
	}
	words := v.Bits()
	switch len(words) {
	case 0:
		return Uint{}
	case 1:
		return Uint{lo: uint64(words[0])}
	case 2:
		if intSize == 64 {
			return Uint{
				hi: uint64(words[1]),
				lo: uint64(words[0]),
			}
		}
		return Uint{lo: (uint64(words[1]) << 32) | uint64(words[0])}
	case 3:
		if intSize == 64 {
			return MaxUint
		}
		return Uint{
			hi: uint64(words[2]),
			lo: (uint64(words[1]) << 32) | uint64(words[0]),
		}
	case 4:
		if intSize == 64 {
			return MaxUint
		}
		return Uint{
			hi: (uint64(words[3]) << 32) | uint64(words[2]),
			lo: (uint64(words[1]) << 32) | uint64(words[0]),
		}
	default:
		return MaxUint
	}
}

// UintFromString creates a Uint from a string, which may have a sign, a base prefix and '_' separators, as
// big.Int.SetString accepts with base 0, or be a decimal number with an exponent, such as 1.5e3, whose value is
// integral. An out-of-range value returns an error along with the nearest bound, 0 or MaxUint.
func UintFromString(s string) (Uint, error) {
	return parseUint(s, 0)
}

func parseUint(s string, base int) (Uint, error) {
	mag, neg, overflow, err := parse(s, base)
	switch {
	case err != nil:
		return Uint{}, err
	case neg && !mag.IsZero():
		return Uint{}, errOutOfRange(s)
	case overflow:
		return MaxUint, errOutOfRange(s)
	default:
		return mag, nil
	}
}

// parse returns the magnitude and sign of the integer in s. With base 0, s is read as UintFromString describes;
// otherwise, it holds only an optional sign and digits in base. On overflow, the magnitude is MaxUint. The work done is
// linear in len(s), whatever the magnitude.
func parse(s string, base int) (mag Uint, neg, overflow bool, err error) {
	t := s
	if t != "" && (t[0] == '+' || t[0] == '-') {
		neg = t[0] == '-'
		t = t[1:]
	}
	var ok bool
	if i := strings.IndexAny(t, "eE"); i >= 0 && base == 0 && !hasBasePrefix(t) {
		mag, overflow, ok = parseExponent(t[:i], t[i+1:])
	} else {
		mag, overflow, ok = parseDigits(t, base)
	}
	if !ok {
		return Uint{}, false, false, errs.Newf("invalid input: %s", abbreviate(s))
	}
	return mag, neg, overflow, nil
}

func hasBasePrefix(s string) bool {
	return len(s) > 1 && s[0] == '0' && strings.IndexByte("bBoOxX", s[1]) >= 0
}

// parseDigits parses unsigned digits in base. With base 0, the base is selected by a prefix as big.Int.SetString does,
// and '_' may separate digits or follow a prefix.
func parseDigits(s string, base int) (mag Uint, overflow, ok bool) {
	separators := base == 0
	sepAllowed := false
	if base == 0 {
		base = 10
		if len(s) > 1 && s[0] == '0' {
			sepAllowed = true
			switch s[1] {
			case 'b', 'B':
				base, s = 2, s[2:]
			case 'o', 'O':
				base, s = 8, s[2:]
			case 'x', 'X':
				base, s = 16, s[2:]
			default:
				base = 8
			}
		}
	}
	var digits int
	for i := range len(s) {
		if s[i] == '_' {
			if !separators || !sepAllowed {
				return Uint{}, false, false
			}
			sepAllowed = false
			continue
		}
		d := digitValue(s[i])
		if d >= uint64(base) {
			return Uint{}, false, false
		}
		sepAllowed = true
		digits++
		if !overflow {
			mag, overflow = mag.mulAdd64(uint64(base), d)
		}
	}
	if overflow {
		mag = MaxUint
	}
	return mag, overflow, digits > 0 && sepAllowed
}

// parseExponent parses mantissa×10^exponent, where mantissa holds decimal digits with an optional '.'. It accepts only
// an integral value.
func parseExponent(mantissa, exponent string) (mag Uint, overflow, ok bool) {
	intPart, fracPart, _ := strings.Cut(mantissa, ".")
	// ParseInt reports a range error without checking the characters after the overflow, so check the exponent first.
	if (intPart == "" && fracPart == "") || !isDecimal(intPart) || !isDecimal(fracPart) ||
		!isDecimal(strings.TrimLeft(exponent, "+-")) {
		return Uint{}, false, false
	}
	exp, err := strconv.ParseInt(exponent, 10, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return Uint{}, false, false
	}
	// Clamping leaves the outcome unchanged but keeps the arithmetic below from overflowing.
	scale := min(max(exp, -1<<62), 1<<62)
	// Drop trailing zeros so that the value is integral exactly when scale ends up non-negative.
	frac := strings.TrimRight(fracPart, "0")
	digits := intPart
	if frac == "" {
		digits = strings.TrimRight(intPart, "0")
		scale += int64(len(intPart) - len(digits))
	} else {
		scale -= int64(len(frac))
	}
	for _, part := range [2]string{digits, frac} {
		for i := 0; i < len(part) && !overflow; i++ {
			mag, overflow = mag.mulAdd64(10, uint64(part[i]-'0'))
		}
	}
	switch {
	case mag.IsZero() && !overflow:
		return Uint{}, false, true
	case scale < 0:
		return Uint{}, false, false
	}
	// A non-zero value overflows after at most 39 iterations.
	for ; scale > 0 && !overflow; scale-- {
		mag, overflow = mag.mulAdd64(10, 0)
	}
	if overflow {
		mag = MaxUint
	}
	return mag, overflow, true
}

func isDecimal(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func digitValue(c byte) uint64 {
	switch {
	case '0' <= c && c <= '9':
		return uint64(c - '0')
	case 'a' <= c && c <= 'z':
		return uint64(c-'a') + 10
	case 'A' <= c && c <= 'Z':
		return uint64(c-'A') + 10
	default:
		return math.MaxUint64
	}
}

// mulAdd64 returns u*m + a and whether that overflowed.
func (u Uint) mulAdd64(m, a uint64) (Uint, bool) {
	hi, lo := bits.Mul64(u.lo, m)
	carry, hiProduct := bits.Mul64(u.hi, m)
	hi, c1 := bits.Add64(hi, hiProduct, 0)
	lo, c2 := bits.Add64(lo, a, 0)
	hi, c3 := bits.Add64(hi, 0, c2)
	return Uint{hi: hi, lo: lo}, carry|c1|c3 != 0
}

func errOutOfRange(s string) error {
	return errs.Newf("value out of range: %s", abbreviate(s))
}

// abbreviate shortens s for an error message, so that a huge input is not repeated in full.
func abbreviate(s string) string {
	const maxLen = 64
	if len(s) <= maxLen {
		return s
	}
	n := maxLen
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "..."
}

// UintFromStringNoCheck is like UintFromString, but returns 0 for malformed input and the nearest bound for
// out-of-range input.
func UintFromStringNoCheck(s string) Uint {
	out, _ := UintFromString(s) //nolint:errcheck // The value returned alongside an error is the intended result
	return out
}

// UintFromComponents creates a Uint from two uint64 values representing the high and low bits.
func UintFromComponents(high, low uint64) Uint {
	return Uint{hi: high, lo: low}
}

// UintFromRand generates an unsigned 128-bit random integer.
func UintFromRand(source RandomSource) Uint {
	return Uint{hi: source.Uint64(), lo: source.Uint64()}
}

// Components returns the two uint64 values representing the high and low bits.
func (u Uint) Components() (high, low uint64) {
	return u.hi, u.lo
}

// IsZero returns true if the value is 0.
func (u Uint) IsZero() bool {
	return u.hi|u.lo == 0
}

// ToBigInt stores the Uint's value into the specified big.Int.
func (u Uint) ToBigInt(b *big.Int) {
	words := b.Bits()
	if intSize == 64 {
		if len(words) < 2 {
			words = append(words, make([]big.Word, 2-len(words))...)
		}
		words = words[:2]
		words[0] = big.Word(u.lo)
		words[1] = big.Word(u.hi)
	} else {
		if len(words) < 4 {
			words = append(words, make([]big.Word, 4-len(words))...)
		}
		words = words[:4]
		words[0] = big.Word(u.lo & 0xFFFFFFFF)
		words[1] = big.Word(u.lo >> 32)
		words[2] = big.Word(u.hi & 0xFFFFFFFF)
		words[3] = big.Word(u.hi >> 32)
	}
	b.SetBits(words)
}

// AsBigInt returns the Uint as a big.Int.
func (u Uint) AsBigInt() *big.Int {
	var b big.Int
	u.ToBigInt(&b)
	return &b
}

// AsBigFloat returns the Uint as a big.Float.
func (u Uint) AsBigFloat() *big.Float {
	return new(big.Float).SetInt(u.AsBigInt())
}

// AsFloat64 returns the Uint as a float64.
func (u Uint) AsFloat64() float64 {
	if u.hi == 0 {
		return float64(u.lo)
	}
	// More than 64 bits won't fit in a float64's 53-bit significand, and float64(hi)*2^64 + float64(lo) would round
	// twice (once per operand) and can land 1 ULP off. Instead, round the true 128-bit value once (nearest, ties to
	// even): keep the top 53 bits and decide the rounding from the bits being dropped.
	drop := uint(u.BitLen() - 53) // in [12, 75] since BitLen is in [65, 128] here
	m := u.RightShift(drop).lo    // the top 53 significand bits; fits in a uint64
	if u.Bit(int(drop)-1) == 1 {  // round bit set
		// Round up on a non-zero remainder below the round bit (sticky), or, when exactly halfway, to even.
		if u.TrailingZeros() < drop-1 || m&1 == 1 {
			m++ // may carry to 2^53, which is still exactly representable
		}
	}
	return math.Ldexp(float64(m), int(drop))
}

// IsInt returns true if this value can be represented as an Int without any loss.
func (u Uint) IsInt() bool {
	return u.hi&signBit == 0
}

// AsInt returns the Uint as an Int.
func (u Uint) AsInt() Int {
	return Int(u)
}

// IsUint64 returns true if this value can be represented as a uint64 without any loss.
func (u Uint) IsUint64() bool {
	return u.hi == 0
}

// AsUint64 returns the Uint as a uint64.
func (u Uint) AsUint64() uint64 {
	return u.lo
}

// Add returns u + n.
func (u Uint) Add(n Uint) Uint {
	lo, carry := bits.Add64(u.lo, n.lo, 0)
	hi, _ := bits.Add64(u.hi, n.hi, carry)
	return Uint{
		hi: hi,
		lo: lo,
	}
}

// Add64 returns u + n.
func (u Uint) Add64(n uint64) Uint {
	lo, carry := bits.Add64(u.lo, n, 0)
	return Uint{
		hi: u.hi + carry,
		lo: lo,
	}
}

// Sub returns u - n.
func (u Uint) Sub(n Uint) Uint {
	lo, borrow := bits.Sub64(u.lo, n.lo, 0)
	hi, _ := bits.Sub64(u.hi, n.hi, borrow)
	return Uint{
		hi: hi,
		lo: lo,
	}
}

// Sub64 returns u - n.
func (u Uint) Sub64(n uint64) Uint {
	lo, borrow := bits.Sub64(u.lo, n, 0)
	return Uint{
		hi: u.hi - borrow,
		lo: lo,
	}
}

// Inc returns u + 1.
func (u Uint) Inc() Uint {
	lo, carry := bits.Add64(u.lo, 1, 0)
	return Uint{
		hi: u.hi + carry,
		lo: lo,
	}
}

// Dec returns u - 1.
func (u Uint) Dec() Uint {
	lo, borrow := bits.Sub64(u.lo, 1, 0)
	return Uint{
		hi: u.hi - borrow,
		lo: lo,
	}
}

// Cmp returns 1 if u > n, 0 if u == n, and -1 if u < n.
func (u Uint) Cmp(n Uint) int {
	switch {
	case u.hi == n.hi:
		if u.lo > n.lo {
			return 1
		} else if u.lo < n.lo {
			return -1
		}
	case u.hi > n.hi:
		return 1
	case u.hi < n.hi:
		return -1
	}
	return 0
}

// Cmp64 returns 1 if u > n, 0 if u == n, and -1 if u < n.
func (u Uint) Cmp64(n uint64) int {
	switch {
	case u.hi > 0 || u.lo > n:
		return 1
	case u.lo < n:
		return -1
	default:
		return 0
	}
}

// GreaterThan returns true if u > n.
func (u Uint) GreaterThan(n Uint) bool {
	return u.hi > n.hi || (u.hi == n.hi && u.lo > n.lo)
}

// GreaterThan64 returns true if u > n.
func (u Uint) GreaterThan64(n uint64) bool {
	return u.hi > 0 || u.lo > n
}

// GreaterThanOrEqual returns true if u >= n.
func (u Uint) GreaterThanOrEqual(n Uint) bool {
	return u.hi > n.hi || (u.hi == n.hi && u.lo >= n.lo)
}

// GreaterThanOrEqual64 returns true if u >= n.
func (u Uint) GreaterThanOrEqual64(n uint64) bool {
	return u.hi > 0 || u.lo >= n
}

// Equal returns true if u == n.
func (u Uint) Equal(n Uint) bool {
	return u.hi == n.hi && u.lo == n.lo
}

// Equal64 returns true if u == n.
func (u Uint) Equal64(n uint64) bool {
	return u.hi == 0 && u.lo == n
}

// LessThan returns true if u < n.
func (u Uint) LessThan(n Uint) bool {
	return u.hi < n.hi || (u.hi == n.hi && u.lo < n.lo)
}

// LessThan64 returns true if u < n.
func (u Uint) LessThan64(n uint64) bool {
	return u.hi == 0 && u.lo < n
}

// LessThanOrEqual returns true if u <= n.
func (u Uint) LessThanOrEqual(n Uint) bool {
	return u.hi < n.hi || (u.hi == n.hi && u.lo <= n.lo)
}

// LessThanOrEqual64 returns true if u <= n.
func (u Uint) LessThanOrEqual64(n uint64) bool {
	return u.hi == 0 && u.lo <= n
}

// BitLen returns the number of bits required to represent u. The bit length of 0 is 0.
func (u Uint) BitLen() int {
	if u.hi != 0 {
		return bits.Len64(u.hi) + 64
	}
	return bits.Len64(u.lo)
}

// OnesCount returns the number of one bits ("population count") in u.
func (u Uint) OnesCount() int {
	return bits.OnesCount64(u.hi) + bits.OnesCount64(u.lo)
}

// Bit returns the value of the i'th bit of u, i.e. (u>>i)&1. Returns 0 if i is less than 0 or greater than 127.
func (u Uint) Bit(i int) uint {
	switch {
	case i < 0 || i > 127:
		return 0
	case i < 64:
		return uint((u.lo >> uint(i)) & 1)
	default:
		return uint((u.hi >> uint(i-64)) & 1)
	}
}

// SetBit returns u with its i'th bit set to b; any non-zero b is treated as 1. If i is less than 0 or greater than 127,
// u is returned unchanged.
func (u Uint) SetBit(i int, b uint) Uint {
	if i < 0 || i > 127 {
		return u
	}
	if b == 0 {
		if i >= 64 {
			u.hi &^= 1 << uint(i-64)
		} else {
			u.lo &^= 1 << uint(i)
		}
	} else {
		if i >= 64 {
			u.hi |= 1 << uint(i-64)
		} else {
			u.lo |= 1 << uint(i)
		}
	}
	return u
}

// Not returns ^u.
func (u Uint) Not() Uint {
	return Uint{
		hi: ^u.hi,
		lo: ^u.lo,
	}
}

// And returns u & n.
func (u Uint) And(n Uint) Uint {
	return Uint{
		hi: u.hi & n.hi,
		lo: u.lo & n.lo,
	}
}

// And64 returns u & n.
func (u Uint) And64(n uint64) Uint {
	return Uint{lo: u.lo & n}
}

// AndNot returns u &^ n.
func (u Uint) AndNot(n Uint) Uint {
	return Uint{
		hi: u.hi &^ n.hi,
		lo: u.lo &^ n.lo,
	}
}

// AndNot64 returns u &^ n.
func (u Uint) AndNot64(n uint64) Uint {
	return Uint{
		hi: u.hi,
		lo: u.lo &^ n,
	}
}

// Or returns u | n.
func (u Uint) Or(n Uint) Uint {
	return Uint{
		hi: u.hi | n.hi,
		lo: u.lo | n.lo,
	}
}

// Or64 returns u | n.
func (u Uint) Or64(n uint64) Uint {
	return Uint{
		hi: u.hi,
		lo: u.lo | n,
	}
}

// Xor returns u ^ n.
func (u Uint) Xor(n Uint) Uint {
	return Uint{
		hi: u.hi ^ n.hi,
		lo: u.lo ^ n.lo,
	}
}

// Xor64 returns u ^ n.
func (u Uint) Xor64(n uint64) Uint {
	return Uint{
		hi: u.hi,
		lo: u.lo ^ n,
	}
}

// LeadingZeros returns the number of leading bits set to 0.
func (u Uint) LeadingZeros() uint {
	if u.hi == 0 {
		return uint(bits.LeadingZeros64(u.lo)) + 64
	}
	return uint(bits.LeadingZeros64(u.hi))
}

// TrailingZeros returns the number of trailing bits set to 0.
func (u Uint) TrailingZeros() uint {
	if u.lo == 0 {
		return uint(bits.TrailingZeros64(u.hi)) + 64
	}
	return uint(bits.TrailingZeros64(u.lo))
}

// LeftShift returns u << n.
func (u Uint) LeftShift(n uint) Uint {
	switch {
	case n == 0:
	case n > 64:
		u.hi = u.lo << (n - 64)
		u.lo = 0
	case n < 64:
		u.hi = (u.hi << n) | (u.lo >> (64 - n))
		u.lo <<= n
	default:
		u.hi = u.lo
		u.lo = 0
	}
	return u
}

// RightShift returns u >> n.
func (u Uint) RightShift(n uint) Uint {
	switch {
	case n == 0:
	case n > 64:
		u.lo = u.hi >> (n - 64)
		u.hi = 0
	case n < 64:
		u.lo = (u.lo >> n) | (u.hi << (64 - n))
		u.hi >>= n
	default:
		u.lo = u.hi
		u.hi = 0
	}
	return u
}

// Mul returns u * n.
func (u Uint) Mul(n Uint) Uint {
	hi, lo := bits.Mul64(u.lo, n.lo)
	return Uint{
		hi: hi + u.hi*n.lo + u.lo*n.hi,
		lo: lo,
	}
}

// Mul64 returns u * n.
func (u Uint) Mul64(n uint64) (dest Uint) {
	x0 := u.lo & 0xFFFFFFFF
	x1 := u.lo >> 32
	y0 := n & 0xFFFFFFFF
	y1 := n >> 32
	t := x1*y0 + (x0*y0)>>32
	return Uint{
		hi: (x1 * y1) + (t >> 32) + (((t & 0xFFFFFFFF) + (x0 * y1)) >> 32) + u.hi*n,
		lo: u.lo * n,
	}
}

// Div returns u / n. Panics if n == 0.
func (u Uint) Div(n Uint) Uint {
	var nLoLeading0, nHiLeading0, nLeading0 uint
	if n.hi == 0 {
		if n.lo == 0 {
			panic(divByZero)
		}
		if n.lo == 1 { // divide by 1
			return u
		}
		if u.hi == 0 { // 64-bit division only
			u.lo /= n.lo
			return u
		}
		nLoLeading0 = uint(bits.LeadingZeros64(n.lo))
		nHiLeading0 = 64
		nLeading0 = nLoLeading0 + 64
	} else {
		nHiLeading0 = uint(bits.LeadingZeros64(n.hi))
		nLeading0 = nHiLeading0
	}
	nTrailing0 := n.TrailingZeros()
	if (nLeading0 + nTrailing0) == 127 { // Only one bit set in divisor, so use right shift
		return u.RightShift(nTrailing0)
	}
	if cmp := u.Cmp(n); cmp < 0 {
		return Uint{} // nothing but remainder
	} else if cmp == 0 { // division by same value
		return Uint{lo: 1}
	}
	uLeading0 := u.LeadingZeros()
	if nLeading0-uLeading0 > divBinaryShiftThreshold {
		q, _ := u.divmod128by128(n, nHiLeading0, nLoLeading0)
		return q
	}
	q, _ := u.divmod128bin(n, uLeading0, nLeading0)
	return q
}

// Div64 returns u / n. Panics if n == 0.
func (u Uint) Div64(n uint64) Uint {
	if n == 0 {
		panic(divByZero)
	}
	if n == 1 {
		return u
	}
	if u.hi == 0 { // 64-bit division only
		u.lo /= n
		return u
	}
	nLoLeading0 := uint(bits.LeadingZeros64(n))
	nLeading0 := nLoLeading0 + 64
	nTrailing0 := uint(bits.TrailingZeros64(n))
	if nLeading0+nTrailing0 == 127 { // Only one bit set in divisor, so use right shift
		return u.RightShift(nTrailing0)
	}
	uLeading0 := u.LeadingZeros()
	if nLeading0-uLeading0 > divBinaryShiftThreshold {
		if u.hi < n {
			u.lo, _ = u.divmod128by64(n, nLoLeading0)
			u.hi = 0
		} else {
			hi := u.hi / n
			u.hi %= n
			u.lo, _ = u.divmod128by64(n, nLoLeading0)
			u.hi = hi
		}
		return u
	}
	q, _ := u.divmod128bin(Uint{lo: n}, uLeading0, nLeading0)
	return q
}

// DivMod returns u / n and u % n. Panics if n == 0.
func (u Uint) DivMod(n Uint) (q, r Uint) {
	var nLoLeading0, nHiLeading0, nLeading0 uint
	if n.hi == 0 {
		if n.lo == 0 {
			panic(divByZero)
		}
		if n.lo == 1 { // divide by 1
			return u, r
		}
		if u.hi == 0 { // 64-bit division only
			q.lo = u.lo / n.lo
			r.lo = u.lo % n.lo
			return q, r
		}
		nLoLeading0 = uint(bits.LeadingZeros64(n.lo))
		nHiLeading0 = 64
		nLeading0 = nLoLeading0 + 64
	} else {
		nHiLeading0 = uint(bits.LeadingZeros64(n.hi))
		nLeading0 = nHiLeading0
	}
	nTrailing0 := n.TrailingZeros()
	if (nLeading0 + nTrailing0) == 127 { // Only one bit set in divisor, so use right shift
		q = u.RightShift(nTrailing0)
		r = n.Dec().And(u)
		return q, r
	}
	if cmp := u.Cmp(n); cmp < 0 {
		return q, u // nothing but remainder
	} else if cmp == 0 { // division by same value
		q.lo = 1
		return q, r
	}
	uLeading0 := u.LeadingZeros()
	if nLeading0-uLeading0 > divBinaryShiftThreshold {
		return u.divmod128by128(n, nHiLeading0, nLoLeading0)
	}
	return u.divmod128bin(n, uLeading0, nLeading0)
}

// DivMod64 returns u / n and u % n. Panics if n == 0.
func (u Uint) DivMod64(n uint64) (q, r Uint) {
	if n == 0 {
		panic(divByZero)
	}
	if n == 1 {
		return u, r
	}
	if u.hi == 0 { // 64-bit division only
		q.lo = u.lo / n
		r.lo = u.lo % n
		return q, r
	}
	nLoLeading0 := uint(bits.LeadingZeros64(n))
	nLeading0 := nLoLeading0 + 64
	nTrailing0 := uint(bits.TrailingZeros64(n))
	if nLeading0+nTrailing0 == 127 { // Only one bit set in divisor, so use right shift
		q = u.RightShift(nTrailing0)
		r = u.And64(n - 1)
		return q, r
	}
	uLeading0 := u.LeadingZeros()
	if nLeading0-uLeading0 > divBinaryShiftThreshold {
		if u.hi < n {
			q.lo, r.lo = u.divmod128by64(n, nLoLeading0)
		} else {
			q.hi = u.hi / n
			u.hi %= n
			q.lo, r.lo = u.divmod128by64(n, nLoLeading0)
		}
		return q, r
	}
	return u.divmod128bin(Uint{lo: n}, uLeading0, nLeading0)
}

// Mod returns u % n. Panics if n == 0.
func (u Uint) Mod(n Uint) Uint {
	var nLoLeading0, nHiLeading0, nLeading0 uint
	if n.hi == 0 {
		if n.lo == 0 {
			panic(divByZero)
		}
		if n.lo == 1 { // divide by 1
			return Uint{}
		}
		if u.hi == 0 { // 64-bit division only
			u.lo %= n.lo
			return u
		}
		nLoLeading0 = uint(bits.LeadingZeros64(n.lo))
		nHiLeading0 = 64
		nLeading0 = nLoLeading0 + 64
	} else {
		nHiLeading0 = uint(bits.LeadingZeros64(n.hi))
		nLeading0 = nHiLeading0
	}
	nTrailing0 := n.TrailingZeros()
	if (nLeading0 + nTrailing0) == 127 { // Only one bit set in divisor, so use right shift
		return n.Dec().And(u)
	}
	if cmp := u.Cmp(n); cmp < 0 {
		return u // nothing but remainder
	} else if cmp == 0 { // division by same value
		return Uint{}
	}
	uLeading0 := u.LeadingZeros()
	if nLeading0-uLeading0 > divBinaryShiftThreshold {
		_, r := u.divmod128by128(n, nHiLeading0, nLoLeading0)
		return r
	}
	_, r := u.divmod128bin(n, uLeading0, nLeading0)
	return r
}

// Mod64 returns u % n. Panics if n == 0.
func (u Uint) Mod64(n uint64) Uint {
	if n == 0 {
		panic(divByZero)
	}
	if n == 1 {
		return Uint{}
	}
	if u.hi == 0 { // 64-bit division only
		u.lo %= n
		return u
	}
	nLoLeading0 := uint(bits.LeadingZeros64(n))
	nLeading0 := nLoLeading0 + 64
	nTrailing0 := uint(bits.TrailingZeros64(n))
	if nLeading0+nTrailing0 == 127 { // Only one bit set in divisor, so use right shift
		return u.And64(n - 1)
	}
	uLeading0 := u.LeadingZeros()
	if nLeading0-uLeading0 > divBinaryShiftThreshold {
		if u.hi >= n {
			u.hi %= n
		}
		_, r := u.divmod128by64(n, nLoLeading0)
		return Uint{lo: r}
	}
	_, r := u.divmod128bin(Uint{lo: n}, uLeading0, nLeading0)
	return r
}

// divmod128by64 was adapted from https://www.codeproject.com/Tips/785014/UInt-Division-Modulus
func (u Uint) divmod128by64(n uint64, nLeading0 uint) (q, r uint64) {
	n <<= nLeading0
	vn1 := n >> 32
	vn0 := n & 0xffffffff
	if nLeading0 > 0 {
		u.hi = (u.hi << nLeading0) | (u.lo >> (64 - nLeading0))
		u.lo <<= nLeading0
	}
	un1 := u.lo >> 32
	un0 := u.lo & 0xffffffff
	q1 := u.hi / vn1
	rhat := u.hi % vn1
	left := q1 * vn0
	right := (rhat << 32) + un1
loop1:
	if (q1 >= bit32) || (left > right) {
		q1--
		rhat += vn1
		if rhat < bit32 {
			left -= vn0
			right = (rhat << 32) | un1
			goto loop1
		}
	}
	un21 := (u.hi << 32) + (un1 - (q1 * n))
	q0 := un21 / vn1
	rhat = un21 % vn1
	left = q0 * vn0
	right = (rhat << 32) | un0
loop2:
	if (q0 >= bit32) || (left > right) {
		q0--
		rhat += vn1
		if rhat < bit32 {
			left -= vn0
			right = (rhat << 32) | un0
			goto loop2
		}
	}
	return (q1 << 32) | q0, ((un21 << 32) + (un0 - (q0 * n))) >> nLeading0
}

// divmod128by128 was adapted from https://www.codeproject.com/Tips/785014/UInt-Division-Modulus
func (u Uint) divmod128by128(n Uint, nHiLeading0, nLoLeading0 uint) (q, r Uint) {
	if n.hi == 0 {
		if u.hi < n.lo {
			q.lo, r.lo = u.divmod128by64(n.lo, nLoLeading0)
			return q, r
		}
		q.hi = u.hi / n.lo
		u.hi %= n.lo
		q.lo, r.lo = u.divmod128by64(n.lo, nLoLeading0)
		r.hi = 0
		return q, r
	}
	q.lo, _ = u.RightShift(1).divmod128by64(n.LeftShift(nHiLeading0).hi, 0) // the shifted divisor is normalized
	q.lo >>= 63 - nHiLeading0
	if q.lo != 0 {
		q.lo--
	}
	r = u.Sub(q.Mul(n))
	if r.Cmp(n) >= 0 {
		q = q.Inc()
		r = r.Sub(n)
	}
	return q, r
}

// divmod128bin was adapted from https://www.codeproject.com/Tips/785014/UInt-Division-Modulus
func (u Uint) divmod128bin(n Uint, uLeading0, byLeading0 uint) (q, r Uint) {
	shift := int(byLeading0 - uLeading0)
	n = n.LeftShift(uint(shift))
	for {
		if u.GreaterThanOrEqual(n) {
			//goland:noinspection GoAssignmentToReceiver
			u = u.Sub(n)
			q.lo |= 1
		}
		if shift <= 0 {
			break
		}
		n = n.RightShift(1)
		q = q.LeftShift(1)
		shift--
	}
	return q, u
}

// String implements fmt.Stringer.
func (u Uint) String() string {
	if u.hi == 0 {
		if u.lo == 0 {
			return "0"
		}
		return strconv.FormatUint(u.lo, 10)
	}
	return u.AsBigInt().String()
}

// Format implements fmt.Formatter, accepting the verbs big.Int.Format does. As for Go's integer types, %+v adds no
// sign.
func (u Uint) Format(s fmt.State, c rune) {
	formatBig(s, c, u.AsBigInt(), "num128.Uint")
}

// formatBig formats b as big.Int.Format does, except that %+v adds no sign and an unsupported verb is reported with
// typeName.
func formatBig(s fmt.State, verb rune, b *big.Int, typeName string) {
	switch verb {
	case 'b', 'o', 'O', 'd', 's', 'x', 'X':
	case 'v':
		s = noPlusState{State: s}
	default:
		fmt.Fprintf(s, "%%!%c(%s=%s)", verb, typeName, b.String())
		return
	}
	b.Format(s, verb)
}

// noPlusState hides the '+' flag, which for %v asks for struct field names rather than a sign.
type noPlusState struct {
	fmt.State
}

// Flag implements fmt.State.
func (s noPlusState) Flag(c int) bool {
	return c != '+' && s.State.Flag(c)
}

// Scan implements fmt.Scanner. The verbs b, o, d, x and X read digits in that base, while s and v also accept a base
// prefix and '_' separators. Scanning stops at the first character that cannot continue the number.
func (u *Uint) Scan(state fmt.ScanState, verb rune) error {
	token, base, err := scanToken(state, verb)
	if err != nil {
		return err
	}
	var v Uint
	if v, err = parseUint(token, base); err != nil {
		return err
	}
	*u = v
	return nil
}

// scanToken reads the longest run of input that can form an optionally signed integer in the base verb selects, as
// big.Int.Scan does. It returns the base to parse the token with, which is 0 when a base prefix may be present.
func scanToken(state fmt.ScanState, verb rune) (token string, base int, err error) {
	switch verb {
	case 'b':
		base = 2
	case 'o':
		base = 8
	case 'd':
		base = 10
	case 'x', 'X':
		base = 16
	case 's', 'v':
	default:
		return "", 0, errs.Newf("invalid verb: %c", verb)
	}
	state.SkipSpace()
	var buf []byte
	var readErr error
	accept := func(chars string) bool {
		if readErr != nil {
			return false
		}
		var r rune
		if r, _, readErr = state.ReadRune(); readErr != nil {
			return false
		}
		if !strings.ContainsRune(chars, r) {
			_ = state.UnreadRune() //nolint:errcheck // Only fails when there is no rune to unread
			return false
		}
		buf = append(buf, byte(r))
		return true
	}
	accept("+-")
	digitBase := base
	if base == 0 {
		digitBase = 10
		if accept("0") {
			switch {
			case accept("bB"):
				digitBase = 2
			case accept("oO"):
				digitBase = 8
			case accept("xX"):
				digitBase = 16
			default:
				digitBase = 8
			}
		}
	}
	digits := "0123456789abcdef"[:digitBase]
	if digitBase == 16 {
		digits += "ABCDEF"
	}
	if base == 0 {
		digits += "_"
	}
	for accept(digits) {
	}
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return "", 0, errs.Wrap(readErr)
	}
	return string(buf), base, nil
}

// MarshalText implements encoding.TextMarshaler.
func (u Uint) MarshalText() ([]byte, error) {
	return []byte(u.String()), nil
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (u *Uint) UnmarshalText(text []byte) error {
	v, err := UintFromString(string(text))
	if err != nil {
		return err
	}
	*u = v
	return nil
}

// Float64 implements json.Number. It always returns an error, as Uint must never be emitted as a floating point value.
func (u Uint) Float64() (float64, error) {
	return 0, errNoFloat64
}

// Int64 implements json.Number.
func (u Uint) Int64() (int64, error) {
	if u.IsInt() {
		i128 := Int(u)
		if i128.IsInt64() {
			return i128.AsInt64(), nil
		}
	}
	return 0, errDoesNotFitInInt64
}

// MarshalJSON implements json.Marshaler.
func (u Uint) MarshalJSON() ([]byte, error) {
	return []byte(u.String()), nil
}

// UnmarshalJSON implements json.Unmarshaler. A JSON null leaves the value unchanged.
func (u *Uint) UnmarshalJSON(in []byte) error {
	if string(in) == "null" {
		return nil
	}
	v, err := UintFromString(string(in))
	if err != nil {
		return err
	}
	*u = v
	return nil
}

// MarshalYAML implements yaml.Marshaler.
func (u Uint) MarshalYAML() (any, error) {
	return u.String(), nil
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (u *Uint) UnmarshalYAML(unmarshal func(any) error) error {
	var str string
	if err := unmarshal(&str); err != nil {
		return err
	}
	v, err := UintFromString(str)
	if err != nil {
		return err
	}
	*u = v
	return nil
}
