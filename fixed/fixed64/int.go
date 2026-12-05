// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package fixed64

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/fixed"
	"github.com/richardwilkes/toolbox/v2/num128"
	"github.com/richardwilkes/toolbox/v2/xmath"
	"github.com/richardwilkes/toolbox/v2/xstrings"
	"gopkg.in/yaml.v3"
)

// Int holds a fixed-point value. Values are truncated, not rounded. Values can be added and subtracted directly. For
// multiplication and division, the provided Mul() and Div() methods should be used.
type Int[T fixed.Dx] int64

// Maximum returns the maximum possible value the type can hold.
func Maximum[T fixed.Dx]() Int[T] {
	return Int[T](math.MaxInt64)
}

// Minimum returns the minimum possible value the type can hold.
func Minimum[T fixed.Dx]() Int[T] {
	return Int[T](math.MinInt64)
}

// MaxDecimalDigits returns the maximum number of digits after the decimal that will be used.
func MaxDecimalDigits[T fixed.Dx]() int {
	var t T
	return t.Places()
}

// Multiplier returns the multiplier used.
func Multiplier[T fixed.Dx]() int64 {
	var t T
	return t.Multiplier()
}

// FromInteger creates a new value. A value whose magnitude is too large for the type to hold saturates to Maximum() or
// Minimum(), as FromFloat() and FromString() do.
func FromInteger[T fixed.Dx, FROM xmath.Integer](value FROM) Int[T] {
	mult := Multiplier[T]()
	if value < 0 {
		if int64(value) < math.MinInt64/mult {
			return Minimum[T]()
		}
	} else if uint64(value) > math.MaxInt64/uint64(mult) {
		return Maximum[T]()
	}
	return Int[T](int64(value) * mult)
}

// FromFloat creates a new value. The float is first rounded to the significant decimal digits its type reliably holds
// (15 for a float64, 6 for a float32), so that representation and arithmetic noise is not truncated into the result:
// 0.29 becomes 0.29 rather than 0.28. The rounded value is then truncated, so 0.299 becomes 0.29 at two decimal places.
// A value whose magnitude is too large for the type to hold, including an infinity, saturates to Maximum() or
// Minimum(), as Mul() and Div() do when their result overflows; NaN converts to 0.
func FromFloat[T fixed.Dx, FROM xmath.Float](value FROM) Int[T] {
	f := float64(value)
	switch {
	case math.IsNaN(f):
		return 0
	case math.IsInf(f, 1):
		return Maximum[T]()
	case math.IsInf(f, -1):
		return Minimum[T]()
	}
	bits, digits := 64, 15
	if reflect.TypeFor[FROM]().Bits() == 32 {
		bits, digits = 32, 6
	}
	return FromStringForced[T](strconv.FormatFloat(f, 'g', digits, bits))
}

// saturated returns the bound an out-of-range value is clamped to.
func saturated[T fixed.Dx](neg bool) Int[T] {
	if neg {
		return Minimum[T]()
	}
	return Maximum[T]()
}

// FromString creates a new value from a string, truncating any digits beyond the type's precision. Commas are ignored
// and an exponent, as in "1.5e3", is accepted. An out-of-range value is reported as an error, with the saturated bound
// returned alongside it, so that a caller which ignores the error (such as FromStringForced) gets the nearest
// representable value rather than 0.
func FromString[T fixed.Dx](str string) (Int[T], error) {
	if str == "" {
		return 0, errs.New("empty string is not valid")
	}
	s := strings.ReplaceAll(str, ",", "")
	var neg bool
	switch {
	case strings.HasPrefix(s, "-"):
		neg = true
		s = s[1:]
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	}
	mantissa := s
	var exponent string
	hasExponent := false
	if i := strings.IndexAny(s, "Ee"); i >= 0 {
		mantissa, exponent, hasExponent = s[:i], s[i+1:], true
	}
	intPart, fracPart, _ := strings.Cut(mantissa, ".")
	if (intPart == "" && fracPart == "") || !isDigits(intPart) || !isDigits(fracPart) {
		return 0, errs.Newf("invalid value: %s", str)
	}
	if hasExponent {
		// ParseInt reports a range error without checking the characters after the overflow, so check the digits first.
		if !isDigits(strings.TrimLeft(exponent, "+-")) {
			return 0, errs.Newf("invalid value: %s", str)
		}
		// On a range error, exp is the int64 bound of the same sign, which applyExponent handles like any huge exponent.
		exp, err := strconv.ParseInt(exponent, 10, 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return 0, errs.Newf("invalid value: %s", str)
		}
		var ok bool
		if intPart, fracPart, ok = applyExponent(intPart, fracPart, exp, MaxDecimalDigits[T]()); !ok {
			return saturated[T](neg), errs.Newf("value out of range: %s", str)
		}
	}
	mult := uint64(Multiplier[T]())
	// The magnitude is accumulated as a uint64 so that overflow can be detected; the limit is one greater for negative
	// values, since Minimum() has a magnitude one greater than Maximum().
	limit := uint64(math.MaxInt64)
	if neg {
		limit++
	}
	var value uint64
	if intPart != "" {
		var err error
		// intPart holds only digits, so the only possible error is a magnitude too large for a uint64.
		if value, err = strconv.ParseUint(intPart, 10, 64); err != nil || value > limit/mult {
			return saturated[T](neg), errs.Newf("value out of range: %s", str)
		}
		value *= mult
	}
	var fraction uint64
	for i := range MaxDecimalDigits[T]() {
		fraction *= 10
		if i < len(fracPart) {
			fraction += uint64(fracPart[i] - '0')
		}
	}
	if value > limit-fraction {
		return saturated[T](neg), errs.Newf("value out of range: %s", str)
	}
	value += fraction
	if neg {
		return Int[T](-int64(value)), nil
	}
	return Int[T](int64(value)), nil
}

// maxIntegerDigits is the most digits the integer part of an in-range value can have: 1e19 exceeds the int64 range.
const maxIntegerDigits = 19

func isDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// applyExponent moves the decimal point of intPart.fracPart by exp places, returning the digits on either side of its
// new position. Digits more than places past the point are dropped, and ok is false if the integer part would need
// more than maxIntegerDigits digits, so the work done never depends on the size of exp.
func applyExponent(intPart, fracPart string, exp int64, places int) (newInt, newFrac string, ok bool) {
	digits := strings.TrimLeft(intPart+fracPart, "0")
	if digits == "" {
		return "", "", true
	}
	// base is where the point falls within digits before the exponent is applied.
	base := len(digits) - len(fracPart)
	if exp > int64(maxIntegerDigits-base) {
		return "", "", false
	}
	if exp < int64(-places-base) {
		return "", "", true
	}
	point := base + int(exp)
	switch {
	case point <= 0:
		return "", strings.Repeat("0", -point) + digits, true
	case point >= len(digits):
		return digits + strings.Repeat("0", point-len(digits)), "", true
	default:
		return digits[:point], digits[point:], true
	}
}

// FromStringForced creates a new value from a string, discarding any error. A malformed string yields 0, while one
// whose value is merely out of range yields the saturated bound FromString returns with the error.
func FromStringForced[T fixed.Dx](str string) Int[T] {
	f, _ := FromString[T](str) //nolint:errcheck // The value returned alongside the error is the intended result here
	return f
}

// AsInteger returns the equivalent value in the destination type.
//
// Deprecated: Use f.AsInteger[TO]() instead.
func AsInteger[T fixed.Dx, TO xmath.Integer](f Int[T]) TO {
	return f.AsInteger[TO]()
}

// AsInteger returns the equivalent value in the destination type.
func (f Int[T]) AsInteger[TO xmath.Integer]() TO {
	return TO(int64(f) / Multiplier[T]())
}

// AsFloat returns the equivalent value in the destination type.
//
// Deprecated: Use f.AsFloat[TO]() instead.
func AsFloat[T fixed.Dx, TO xmath.Float](f Int[T]) TO {
	return f.AsFloat[TO]()
}

// AsFloat returns the equivalent value in the destination type.
func (f Int[T]) AsFloat[TO xmath.Float]() TO {
	v := f.asFloat64()
	n := TO(v)
	// n differs from v only when TO is a float32, and then misses the float32 nearest the value only when v lies exactly
	// halfway between two of them, so that it rounds to even. Every nonzero value of the type is a normal float32, so v
	// is such a midpoint when, of the 29 significand bits a float32 lacks, only the highest is set.
	if float64(n) != v && math.Float64bits(v)&(1<<29-1) == 1<<28 {
		v32, _ := new(big.Rat).SetFrac64(int64(f), Multiplier[T]()).Float32()
		return TO(v32)
	}
	return n
}

// asFloat64 returns the float64 nearest the value.
func (f Int[T]) asFloat64() float64 {
	const maxExact = 1 << 53
	if f >= -maxExact && f <= maxExact {
		// Both operands convert exactly (powers of ten up to 1e22 are exact in a float64), so the division is the only
		// rounding.
		return float64(f) / float64(Multiplier[T]())
	}
	v, _ := new(big.Rat).SetFrac64(int64(f), Multiplier[T]()).Float64()
	return v
}

// AsIntegerChecked is the same as AsInteger(), except that it returns an error if the value cannot be represented
// exactly in the requested destination type.
//
// Deprecated: Use f.AsIntegerChecked[TO]() instead.
func AsIntegerChecked[T fixed.Dx, TO xmath.Integer](f Int[T]) (TO, error) {
	return f.AsIntegerChecked[TO]()
}

// AsIntegerChecked is the same as AsInteger(), except that it returns an error if the value cannot be represented
// exactly in the requested destination type.
func (f Int[T]) AsIntegerChecked[TO xmath.Integer]() (TO, error) {
	mult := Multiplier[T]()
	whole := int64(f) / mult
	n := TO(whole)
	if whole*mult != int64(f) || int64(n) != whole || (n < 0) != (whole < 0) {
		return 0, fixed.ErrDoesNotFitInRequestedType
	}
	return n, nil
}

// AsFloatChecked is the same as AsFloat(), except that it returns an error if the value cannot be represented exactly
// in the requested destination type.
//
// Deprecated: Use f.AsFloatChecked[TO]() instead.
func AsFloatChecked[T fixed.Dx, TO xmath.Float](f Int[T]) (TO, error) {
	return f.AsFloatChecked[TO]()
}

// AsFloatChecked is the same as AsFloat(), except that it returns an error if the value cannot be represented exactly
// in the requested destination type.
func (f Int[T]) AsFloatChecked[TO xmath.Float]() (TO, error) {
	n := TO(f.asFloat64())
	// n is finite, since every value of the type is within the float32 range, so SetFloat64 cannot return nil.
	if new(big.Rat).SetFloat64(float64(n)).Cmp(big.NewRat(int64(f), Multiplier[T]())) != 0 {
		return 0, fixed.ErrDoesNotFitInRequestedType
	}
	return n, nil
}

// Add returns this value plus the passed-in value. It exists only to make text templates easier to use, since Int[T]
// values can be added directly.
func (f Int[T]) Add(value Int[T]) Int[T] {
	return f + value
}

// Sub returns this value minus the passed-in value. It exists only to make text templates easier to use, since Int[T]
// values can be subtracted directly.
func (f Int[T]) Sub(value Int[T]) Int[T] {
	return f - value
}

// Mul multiplies this value by the passed-in value, returning a new value.
func (f Int[T]) Mul(value Int[T]) Int[T] {
	return f.mul64(value, Int[T](Multiplier[T]()))
}

func (f Int[T]) mul64(value, div Int[T]) Int[T] {
	// The overflow test below divides by value, which only Mul can pass as 0, and Mul's div is never 0. f is not tested,
	// so that 0.Div(0) still panics like any other division by zero.
	if value == 0 {
		return 0
	}
	result := f * value
	if f != math.MinInt64 && value != math.MinInt64 && result/value == f {
		return result / div
	}
	// The product overflowed int64, so compute it exactly in 128-bit space. The final value may still exceed the int64
	// range, in which case saturate to Maximum()/Minimum() rather than letting AsInt64() wrap.
	r := num128.IntFrom64(int64(f)).Mul(num128.IntFrom64(int64(value))).Div(num128.IntFrom64(int64(div)))
	if r.GreaterThan(num128.IntFrom64(math.MaxInt64)) {
		return Maximum[T]()
	}
	if r.LessThan(num128.IntFrom64(math.MinInt64)) {
		return Minimum[T]()
	}
	return Int[T](r.AsInt64())
}

// Div divides this value by the passed-in value, returning a new value.
func (f Int[T]) Div(value Int[T]) Int[T] {
	return f.mul64(Int[T](Multiplier[T]()), value)
}

// Mod returns the remainder after subtracting all full multiples of the passed-in value. The result has the same sign
// as this value, matching the behavior of Go's % operator.
func (f Int[T]) Mod(value Int[T]) Int[T] {
	return f % value
}

// Abs returns the absolute value of this value. Because the absolute value of Minimum() is not representable, it
// saturates to Maximum().
func (f Int[T]) Abs() Int[T] {
	if f < 0 {
		if f == Minimum[T]() {
			return Maximum[T]()
		}
		return -f
	}
	return f
}

// Trunc returns the value with the fractional portion removed, truncating toward zero.
func (f Int[T]) Trunc() Int[T] {
	mult := Int[T](Multiplier[T]())
	return f / mult * mult
}

// Floor returns the value rounded down to the nearest whole number. Because the whole-number floor of values just above
// Minimum() is not representable, this saturates to Minimum() rather than overflowing in those cases.
func (f Int[T]) Floor() Int[T] {
	v := f.Trunc()
	if f < 0 && f != v {
		mult := Int[T](Multiplier[T]())
		if v < Minimum[T]()+mult {
			return Minimum[T]()
		}
		v -= mult
	}
	return v
}

// Ceil returns the value rounded up to the nearest whole number. Because the whole-number ceiling of values just below
// Maximum() is not representable, this saturates to Maximum() rather than overflowing in those cases.
func (f Int[T]) Ceil() Int[T] {
	v := f.Trunc()
	if f > 0 && f != v {
		mult := Int[T](Multiplier[T]())
		if v > Maximum[T]()-mult {
			return Maximum[T]()
		}
		v += mult
	}
	return v
}

// Round returns the nearest integer, rounding half away from zero. Because the rounded result near Minimum() or
// Maximum() is not always representable, this saturates to Minimum() or Maximum() rather than overflowing in those
// cases.
func (f Int[T]) Round() Int[T] {
	one := Int[T](Multiplier[T]())
	value := f.Trunc()
	rem := f - value
	if rem >= one/2 {
		if value > Maximum[T]()-one {
			return Maximum[T]()
		}
		value += one
	} else if rem <= -(one / 2) {
		if value < Minimum[T]()+one {
			return Minimum[T]()
		}
		value -= one
	}
	return value
}

// Min returns the minimum of this value or its argument.
func (f Int[T]) Min(value Int[T]) Int[T] {
	if f < value {
		return f
	}
	return value
}

// Max returns the maximum of this value or its argument.
func (f Int[T]) Max(value Int[T]) Int[T] {
	if f > value {
		return f
	}
	return value
}

// Inc returns the value incremented by 1.
func (f Int[T]) Inc() Int[T] {
	return f + Int[T](Multiplier[T]())
}

// Dec returns the value decremented by 1.
func (f Int[T]) Dec() Int[T] {
	return f - Int[T](Multiplier[T]())
}

// CommaWithSign returns the same as Comma(), but prefixes the value with a '+' if it is not negative.
func (f Int[T]) CommaWithSign() string {
	if f >= 0 {
		return "+" + f.Comma()
	}
	return f.Comma()
}

// Comma returns the same as String(), but with commas separating thousands in the integer portion.
func (f Int[T]) Comma() string {
	return xstrings.CommaFromStringNum(f.String())
}

// StringWithSign returns the same as String(), but prefixes the value with a '+' if it is not negative.
func (f Int[T]) StringWithSign() string {
	if f >= 0 {
		return "+" + f.String()
	}
	return f.String()
}

func (f Int[T]) String() string {
	mult := Int[T](Multiplier[T]())
	integer := f / mult
	fraction := f % mult
	if fraction == 0 {
		return strconv.FormatInt(int64(integer), 10)
	}
	if fraction < 0 {
		fraction = -fraction
	}
	fraction += mult
	fStr := strconv.FormatInt(int64(fraction), 10)
	for i := len(fStr) - 1; i > 0; i-- {
		if fStr[i] != '0' {
			fStr = fStr[1 : i+1]
			break
		}
	}
	var neg string
	if integer == 0 && f < 0 {
		neg = "-"
	} else {
		neg = ""
	}
	return fmt.Sprintf("%s%d.%s", neg, integer, fStr)
}

// MarshalText implements the encoding.TextMarshaler interface.
func (f Int[T]) MarshalText() ([]byte, error) {
	return []byte(f.String()), nil
}

// UnmarshalText implements the encoding.TextUnmarshaler interface.
func (f *Int[T]) UnmarshalText(text []byte) error {
	f1, err := FromString[T](xstrings.Unquote(string(text)))
	if err != nil {
		return err
	}
	*f = f1
	return nil
}

// MarshalJSON implements json.Marshaler.
func (f Int[T]) MarshalJSON() ([]byte, error) {
	return []byte(f.String()), nil
}

// UnmarshalJSON implements json.Unmarshaler. A JSON null leaves the value unchanged.
func (f *Int[T]) UnmarshalJSON(in []byte) error {
	if string(in) == "null" {
		return nil
	}
	v, err := FromString[T](xstrings.Unquote(string(in)))
	if err != nil {
		return err
	}
	*f = v
	return nil
}

// MarshalYAML implements yaml.Marshaler.
func (f Int[T]) MarshalYAML() (any, error) {
	return yaml.Node{
		Kind:  yaml.ScalarNode,
		Value: f.String(),
	}, nil
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (f *Int[T]) UnmarshalYAML(unmarshal func(any) error) error {
	var str string
	if err := unmarshal(&str); err != nil {
		return err
	}
	v, err := FromString[T](str)
	if err != nil {
		return err
	}
	*f = v
	return nil
}
