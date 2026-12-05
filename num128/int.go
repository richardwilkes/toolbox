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
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"strconv"
)

const (
	signBit     = 0x8000000000000000
	minIntFloat = float64(-170141183460469231731687303715884105728)
	maxIntFloat = float64(170141183460469231731687303715884105727)
)

var (
	// MaxInt is the maximum value representable by an Int.
	MaxInt = Int{hi: 0x7FFFFFFFFFFFFFFF, lo: 0xFFFFFFFFFFFFFFFF}
	// MinInt is the minimum value representable by an Int.
	MinInt = Int{hi: signBit, lo: 0}
)

var (
	minIntAsAbsUint          = Uint{hi: signBit, lo: 0}
	maxIntAsUint             = Uint{hi: 0x7FFFFFFFFFFFFFFF, lo: 0xFFFFFFFFFFFFFFFF}
	maxBigUint, _            = new(big.Int).SetString("340282366920938463463374607431768211455", 10)
	big1                     = new(big.Int).SetInt64(1)
	maxRepresentableIntFloat = math.Nextafter(maxIntFloat, 0)
)

// Int represents a signed 128-bit integer.
type Int struct {
	hi uint64
	lo uint64
}

// IntFrom64 creates an Int from an int64 value.
func IntFrom64(v int64) Int {
	var hi uint64
	if v < 0 {
		hi = math.MaxUint64
	}
	return Int{hi: hi, lo: uint64(v)}
}

// IntFromUint64 creates an Int from a uint64 value.
func IntFromUint64(v uint64) Int {
	return Int{lo: v}
}

// IntFromFloat64 creates an Int from a float64 value.
func IntFromFloat64(f float64) Int {
	switch {
	case f == 0 || f != f: // 0 or NaN
		return Int{}
	case f < 0:
		if f < minIntFloat {
			return MinInt
		}
		// Convert the magnitude as a Uint, then negate: converting a negative float64 directly to uint64 is
		// implementation-defined when the value is out of range and differs between amd64 and arm64.
		return Int(UintFromFloat64(-f)).Neg()
	default:
		if f > maxRepresentableIntFloat {
			return MaxInt
		}
		return Int(UintFromFloat64(f))
	}
}

// IntFromBigInt creates an Int from a big.Int.
func IntFromBigInt(v *big.Int) Int {
	var i Uint
	words := v.Bits()
	switch len(words) {
	case 0:
	case 1:
		i.lo = uint64(words[0])
	case 2:
		if intSize == 64 {
			i.hi = uint64(words[1])
			i.lo = uint64(words[0])
		} else {
			i.lo = (uint64(words[1]) << 32) | uint64(words[0])
		}
	case 3:
		if intSize == 64 {
			i = MaxUint
		} else {
			i.hi = uint64(words[2])
			i.lo = (uint64(words[1]) << 32) | uint64(words[0])
		}
	case 4:
		if intSize == 64 {
			i = MaxUint
		} else {
			i.hi = (uint64(words[3]) << 32) | uint64(words[2])
			i.lo = (uint64(words[1]) << 32) | uint64(words[0])
		}
	default:
		i = MaxUint
	}
	if v.Sign() >= 0 {
		if i.LessThan(maxIntAsUint) {
			return i.AsInt()
		}
		return MaxInt
	}
	if i.LessThan(minIntAsAbsUint) {
		return i.AsInt().Neg()
	}
	return MinInt
}

// IntFromString creates an Int from a string, accepting the same syntax as UintFromString. An out-of-range value
// returns an error along with the nearest bound, MinInt or MaxInt.
func IntFromString(s string) (Int, error) {
	return parseInt(s, 0)
}

func parseInt(s string, base int) (Int, error) {
	mag, neg, overflow, err := parse(s, base)
	switch {
	case err != nil:
		return Int{}, err
	case neg:
		if overflow || mag.GreaterThan(minIntAsAbsUint) {
			return MinInt, errOutOfRange(s)
		}
		return mag.AsInt().Neg(), nil // A magnitude of 2^127 becomes MinInt, which Neg returns unchanged
	case overflow || mag.GreaterThan(maxIntAsUint):
		return MaxInt, errOutOfRange(s)
	default:
		return mag.AsInt(), nil
	}
}

// IntFromStringNoCheck is like IntFromString, but returns 0 for malformed input and the nearest bound for out-of-range
// input.
func IntFromStringNoCheck(s string) Int {
	i, _ := IntFromString(s) //nolint:errcheck // The value returned alongside an error is the intended result
	return i
}

// IntFromComponents creates an Int from two uint64 values representing the high and low bits.
func IntFromComponents(high, low uint64) Int {
	return Int{hi: high, lo: low}
}

// IntFromRand generates a signed 128-bit random integer.
func IntFromRand(source RandomSource) Int {
	return Int{hi: source.Uint64(), lo: source.Uint64()}
}

// Components returns the two uint64 values representing the high and low bits.
func (i Int) Components() (high, low uint64) {
	return i.hi, i.lo
}

// IsZero returns true if the value is 0.
func (i Int) IsZero() bool {
	return i.hi|i.lo == 0
}

// ToBigInt stores the Int's value into the specified big.Int.
func (i Int) ToBigInt(b *big.Int) {
	Uint(i).ToBigInt(b)
	if !i.IsUint() {
		b.Xor(b, maxBigUint).Add(b, big1).Neg(b)
	}
}

// AsBigInt returns the Int as a big.Int.
func (i Int) AsBigInt() *big.Int {
	var b big.Int
	i.ToBigInt(&b)
	return &b
}

// AsBigFloat returns the Int as a big.Float.
func (i Int) AsBigFloat() (b *big.Float) {
	return new(big.Float).SetInt(i.AsBigInt())
}

// AsFloat64 returns the Int as a float64.
func (i Int) AsFloat64() float64 {
	if i.hi&signBit != 0 {
		return -i.AbsUint().AsFloat64()
	}
	return Uint(i).AsFloat64()
}

// IsUint returns true if this value can be represented as a Uint without any loss.
func (i Int) IsUint() bool {
	return i.hi&signBit == 0
}

// AsUint returns the Int as a Uint.
func (i Int) AsUint() Uint {
	return Uint(i)
}

// IsInt64 returns true if this value can be represented as an int64 without any loss.
func (i Int) IsInt64() bool {
	if i.hi&signBit != 0 {
		return i.hi == math.MaxUint64 && i.lo >= signBit
	}
	return i.hi == 0 && i.lo <= math.MaxInt64
}

// AsInt64 returns the Int as an int64.
func (i Int) AsInt64() int64 {
	if i.hi&signBit != 0 {
		return -int64(^(i.lo - 1))
	}
	return int64(i.lo)
}

// IsUint64 returns true if this value can be represented as a uint64 without any loss.
func (i Int) IsUint64() bool {
	return i.hi == 0
}

// AsUint64 returns the Int as a uint64.
func (i Int) AsUint64() uint64 {
	return i.lo
}

// Add returns i + n.
func (i Int) Add(n Int) Int {
	lo, carry := bits.Add64(i.lo, n.lo, 0)
	hi, _ := bits.Add64(i.hi, n.hi, carry)
	return Int{
		hi: hi,
		lo: lo,
	}
}

// Add64 returns i + n.
func (i Int) Add64(n int64) Int {
	lo, carry := bits.Add64(i.lo, uint64(n), 0)
	if n < 0 {
		carry += math.MaxUint64
	}
	return Int{
		hi: i.hi + carry,
		lo: lo,
	}
}

// Sub returns i - n.
func (i Int) Sub(n Int) Int {
	lo, borrow := bits.Sub64(i.lo, n.lo, 0)
	hi, _ := bits.Sub64(i.hi, n.hi, borrow)
	return Int{
		hi: hi,
		lo: lo,
	}
}

// Sub64 returns i - n.
func (i Int) Sub64(n int64) Int {
	lo, borrow := bits.Sub64(i.lo, uint64(n), 0)
	hi := i.hi - borrow
	if n < 0 {
		hi -= math.MaxUint64
	}
	return Int{
		hi: hi,
		lo: lo,
	}
}

// Inc returns i + 1.
func (i Int) Inc() Int {
	return Int(Uint(i).Inc())
}

// Dec returns i - 1.
func (i Int) Dec() Int {
	return Int(Uint(i).Dec())
}

// Sign returns 1 if i > 0, 0 if i == 0, and -1 if i < 0.
func (i Int) Sign() int {
	switch {
	case i.hi|i.lo == 0:
		return 0
	case i.hi&signBit == 0:
		return 1
	default:
		return -1
	}
}

// Neg returns -i, except that MinInt, which has no positive counterpart, is returned unchanged.
func (i Int) Neg() Int {
	switch {
	case i.hi|i.lo == 0 || i == MinInt:
		return i
	case i.hi&signBit != 0:
		hi := ^i.hi
		lo := ^(i.lo - 1)
		if lo == 0 {
			hi++
		}
		return Int{hi: hi, lo: lo}
	default:
		hi := ^i.hi
		lo := (^i.lo) + 1
		if lo == 0 {
			hi++
		}
		return Int{hi: hi, lo: lo}
	}
}

// Abs returns the absolute value of i as an Int, except that MinInt, which has no positive counterpart, is returned
// unchanged. Use AbsUint for a magnitude that is never negative.
func (i Int) Abs() Int {
	if i.hi&signBit != 0 {
		i.hi = ^i.hi
		i.lo = ^(i.lo - 1)
		if i.lo == 0 {
			i.hi++
		}
	}
	return i
}

// AbsUint returns the absolute value of i as a Uint.
func (i Int) AbsUint() Uint {
	v := Uint(i)
	if i.hi&signBit != 0 {
		v.hi = ^i.hi
		v.lo = ^(i.lo - 1)
		if v.lo == 0 {
			v.hi++
		}
	}
	return v
}

// Cmp returns 1 if i > n, 0 if i == n, and -1 if i < n.
func (i Int) Cmp(n Int) int {
	switch {
	case i.hi == n.hi && i.lo == n.lo:
		return 0
	case i.hi&signBit == n.hi&signBit:
		if i.hi > n.hi || (i.hi == n.hi && i.lo > n.lo) {
			return 1
		}
	case i.hi&signBit == 0:
		return 1
	}
	return -1
}

// Cmp64 returns 1 if i > n, 0 if i == n, and -1 if i < n.
func (i Int) Cmp64(n int64) int {
	var nhi uint64
	nlo := uint64(n)
	if n < 0 {
		nhi = math.MaxUint64
	}
	switch {
	case i.hi == nhi && i.lo == nlo:
		return 0
	case i.hi&signBit == nhi&signBit:
		if i.hi > nhi || (i.hi == nhi && i.lo > nlo) {
			return 1
		}
	case i.hi&signBit == 0:
		return 1
	}
	return -1
}

// GreaterThan returns true if i > n.
func (i Int) GreaterThan(n Int) bool {
	switch i.hi & signBit {
	case n.hi & signBit:
		return i.hi > n.hi || (i.hi == n.hi && i.lo > n.lo)
	case 0:
		return true
	default:
		return false
	}
}

// GreaterThan64 returns true if i > n.
func (i Int) GreaterThan64(n int64) bool {
	var nhi uint64
	nlo := uint64(n)
	if n < 0 {
		nhi = math.MaxUint64
	}
	switch i.hi & signBit {
	case nhi & signBit:
		return i.hi > nhi || (i.hi == nhi && i.lo > nlo)
	case 0:
		return true
	default:
		return false
	}
}

// GreaterThanOrEqual returns true if i >= n.
func (i Int) GreaterThanOrEqual(n Int) bool {
	switch {
	case i.hi == n.hi && i.lo == n.lo:
		return true
	case i.hi&signBit == n.hi&signBit:
		return i.hi > n.hi || (i.hi == n.hi && i.lo > n.lo)
	case i.hi&signBit == 0:
		return true
	default:
		return false
	}
}

// GreaterThanOrEqual64 returns true if i >= n.
func (i Int) GreaterThanOrEqual64(n int64) bool {
	var nhi uint64
	nlo := uint64(n)
	if n < 0 {
		nhi = math.MaxUint64
	}
	switch {
	case i.hi == nhi && i.lo == nlo:
		return true
	case i.hi&signBit == nhi&signBit:
		return i.hi > nhi || (i.hi == nhi && i.lo > nlo)
	case i.hi&signBit == 0:
		return true
	default:
		return false
	}
}

// Equal returns true if i == n.
func (i Int) Equal(n Int) bool {
	return i.hi == n.hi && i.lo == n.lo
}

// Equal64 returns true if i == n.
func (i Int) Equal64(n int64) bool {
	var nhi uint64
	nlo := uint64(n)
	if n < 0 {
		nhi = math.MaxUint64
	}
	return i.hi == nhi && i.lo == nlo
}

// LessThan returns true if i < n.
func (i Int) LessThan(n Int) bool {
	switch {
	case i.hi&signBit == n.hi&signBit:
		return i.hi < n.hi || (i.hi == n.hi && i.lo < n.lo)
	case i.hi&signBit != 0:
		return true
	default:
		return false
	}
}

// LessThan64 returns true if i < n.
func (i Int) LessThan64(n int64) bool {
	var nhi uint64
	nlo := uint64(n)
	if n < 0 {
		nhi = math.MaxUint64
	}
	switch {
	case i.hi&signBit == nhi&signBit:
		return i.hi < nhi || (i.hi == nhi && i.lo < nlo)
	case i.hi&signBit != 0:
		return true
	default:
		return false
	}
}

// LessThanOrEqual returns true if i <= n.
func (i Int) LessThanOrEqual(n Int) bool {
	switch {
	case i.hi == n.hi && i.lo == n.lo:
		return true
	case i.hi&signBit == n.hi&signBit:
		return i.hi < n.hi || (i.hi == n.hi && i.lo < n.lo)
	case i.hi&signBit != 0:
		return true
	default:
		return false
	}
}

// LessThanOrEqual64 returns true if i <= n.
func (i Int) LessThanOrEqual64(n int64) bool {
	var nhi uint64
	nlo := uint64(n)
	if n < 0 {
		nhi = math.MaxUint64
	}
	switch {
	case i.hi == nhi && i.lo == nlo:
		return true
	case i.hi&signBit == nhi&signBit:
		return i.hi < nhi || (i.hi == nhi && i.lo < nlo)
	case i.hi&signBit != 0:
		return true
	default:
		return false
	}
}

// Mul returns i * n.
func (i Int) Mul(n Int) Int {
	hi, lo := bits.Mul64(i.lo, n.lo)
	return Int{
		hi: hi + i.hi*n.lo + i.lo*n.hi,
		lo: lo,
	}
}

// Mul64 returns i * n.
func (i Int) Mul64(n int64) Int {
	return i.Mul(IntFrom64(n))
}

// Div returns i / n. Panics if n == 0.
func (i Int) Div(n Int) Int {
	qSign := 1
	if i.LessThan(Int{}) {
		qSign = -1
		//goland:noinspection GoAssignmentToReceiver
		i = i.Neg()
	}
	if n.LessThan(Int{}) {
		qSign = -qSign
		n = n.Neg()
	}
	q := Int(Uint(i).Div(Uint(n)))
	if qSign < 0 {
		q = q.Neg()
	}
	return q
}

// Div64 returns i / n. Panics if n == 0.
func (i Int) Div64(n int64) Int {
	qSign := 1
	if i.LessThan(Int{}) {
		qSign = -1
		//goland:noinspection GoAssignmentToReceiver
		i = i.Neg()
	}
	if n < 0 {
		qSign = -qSign
		n = -n
	}
	q := Int(Uint(i).Div64(uint64(n)))
	if qSign < 0 {
		q = q.Neg()
	}
	return q
}

// DivMod returns i / n and i % n. Panics if n == 0.
func (i Int) DivMod(n Int) (q, r Int) {
	qSign := 1
	rSign := 1
	if i.LessThan(Int{}) {
		qSign = -1
		rSign = -1
		//goland:noinspection GoAssignmentToReceiver
		i = i.Neg()
	}
	if n.LessThan(Int{}) {
		qSign = -qSign
		n = n.Neg()
	}
	qu, ru := Uint(i).DivMod(Uint(n))
	q = Int(qu)
	r = Int(ru)
	if qSign < 0 {
		q = q.Neg()
	}
	if rSign < 0 {
		r = r.Neg()
	}
	return q, r
}

// DivMod64 returns i / n and i % n. Panics if n == 0.
func (i Int) DivMod64(n int64) (q, r Int) {
	var hi uint64
	if n < 0 {
		hi = math.MaxUint64
	}
	return i.DivMod(Int{hi: hi, lo: uint64(n)})
}

// Mod returns i % n. Panics if n == 0.
func (i Int) Mod(n Int) (r Int) {
	_, r = i.DivMod(n)
	return r
}

// Mod64 returns i % n. Panics if n == 0.
func (i Int) Mod64(n int64) (r Int) {
	_, r = i.DivMod64(n)
	return r
}

// String implements fmt.Stringer.
func (i Int) String() string {
	if i.hi == 0 {
		if i.lo == 0 {
			return "0"
		}
		return strconv.FormatUint(i.lo, 10)
	}
	return i.AsBigInt().String()
}

// Format implements fmt.Formatter, accepting the same verbs as Uint.Format.
func (i Int) Format(s fmt.State, c rune) {
	formatBig(s, c, i.AsBigInt(), "num128.Int")
}

// Scan implements fmt.Scanner, accepting the same verbs and syntax as Uint.Scan.
func (i *Int) Scan(state fmt.ScanState, verb rune) error {
	token, base, err := scanToken(state, verb)
	if err != nil {
		return err
	}
	var v Int
	if v, err = parseInt(token, base); err != nil {
		return err
	}
	*i = v
	return nil
}

// MarshalText implements encoding.TextMarshaler.
func (i Int) MarshalText() ([]byte, error) {
	return []byte(i.String()), nil
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (i *Int) UnmarshalText(text []byte) error {
	v, err := IntFromString(string(text))
	if err != nil {
		return err
	}
	*i = v
	return nil
}

// Float64 implements json.Number. It always returns an error, as Int must never be emitted as a floating point value.
func (i Int) Float64() (float64, error) {
	return 0, errNoFloat64
}

// Int64 implements json.Number.
func (i Int) Int64() (int64, error) {
	if !i.IsInt64() {
		return 0, errDoesNotFitInInt64
	}
	return i.AsInt64(), nil
}

// MarshalJSON implements json.Marshaler.
func (i Int) MarshalJSON() ([]byte, error) {
	return []byte(i.String()), nil
}

// UnmarshalJSON implements json.Unmarshaler. A JSON null leaves the value unchanged.
func (i *Int) UnmarshalJSON(in []byte) error {
	if string(in) == "null" {
		return nil
	}
	v, err := IntFromString(string(in))
	if err != nil {
		return err
	}
	*i = v
	return nil
}

// MarshalYAML implements yaml.Marshaler.
func (i Int) MarshalYAML() (any, error) {
	return i.String(), nil
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (i *Int) UnmarshalYAML(unmarshal func(any) error) error {
	var str string
	if err := unmarshal(&str); err != nil {
		return err
	}
	v, err := IntFromString(str)
	if err != nil {
		return err
	}
	*i = v
	return nil
}
