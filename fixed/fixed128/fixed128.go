// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package fixed128

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/richardwilkes/toolbox/v3/errs"
	"github.com/richardwilkes/toolbox/v3/fixed"
	"github.com/richardwilkes/toolbox/v3/num128"
	"github.com/richardwilkes/toolbox/v3/xmath"
	"github.com/richardwilkes/toolbox/v3/xstrings"
	"go.yaml.in/yaml/v3"
)

// Int holds a fixed-point value. Values are truncated, not rounded.
type Int[T fixed.Dx] struct {
	data num128.Int
}

// Maximum returns the maximum possible value the type can hold.
func Maximum[T fixed.Dx]() Int[T] {
	return Int[T]{data: num128.MaxInt}
}

// Minimum returns the minimum possible value the type can hold.
func Minimum[T fixed.Dx]() Int[T] {
	return Int[T]{data: num128.MinInt}
}

// MaxDecimalDigits returns the maximum number of digits after the decimal that will be used.
func MaxDecimalDigits[T fixed.Dx]() int {
	var t T
	return t.Places()
}

// Multiplier returns the multiplier used.
func Multiplier[T fixed.Dx]() Int[T] {
	return Int[T]{data: multiplier[T]()}
}

func multiplier[T fixed.Dx]() num128.Int {
	var t T
	return num128.IntFrom64(t.Multiplier())
}

// FromInteger creates a new value.
func FromInteger[T fixed.Dx, FROM xmath.Integer](value FROM) Int[T] {
	// A negative value fits in an int64 and any other in a uint64; converting every value through int64 would wrap
	// unsigned values of 2^63 or more.
	v := num128.IntFromUint64(uint64(value))
	if value < 0 {
		v = num128.IntFrom64(int64(value))
	}
	return Int[T]{data: v.Mul(multiplier[T]())}
}

// FromFloat creates a new value. The float is first rounded to the significant decimal digits its type reliably holds
// (15 for a float64, 6 for a float32), so that representation noise is not truncated into the result (0.29 becomes
// 0.29, not 0.28), and then truncated. A value too large for the type, including an infinity, saturates to Maximum() or
// Minimum(); NaN converts to 0.
func FromFloat[T fixed.Dx, FROM xmath.Float](value FROM) Int[T] {
	f := float64(value)
	switch {
	case math.IsNaN(f):
		return Int[T]{}
	case math.IsInf(f, 1):
		return Maximum[T]()
	case math.IsInf(f, -1):
		return Minimum[T]()
	}
	bits, digits := 64, 15
	if reflect.TypeOf(value).Bits() == 32 {
		bits, digits = 32, 6
	}
	return FromStringForced[T](strconv.FormatFloat(f, 'g', digits, bits))
}

// maxIntegerDigits bounds the integer digits of any Int[T]: the magnitude of num128.MinInt has 39.
const maxIntegerDigits = 39

// FromString creates a new value from a string. An out-of-range value returns an error along with the saturated bound,
// so a caller that ignores the error (such as FromStringForced) still gets the nearest representable value. An exponent
// is applied exactly before the value is truncated.
func FromString[T fixed.Dx](str string) (Int[T], error) {
	if str == "" {
		return Int[T]{}, errs.New("empty string is not valid")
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
	mantissa, exponent, hasExponent := s, "", false
	if i := strings.IndexAny(s, "Ee"); i >= 0 {
		mantissa, exponent, hasExponent = s[:i], s[i+1:], true
	}
	intPart, fracPart, _ := strings.Cut(mantissa, ".")
	// ParseInt reports a range error without checking the characters after the overflow, so check the exponent first.
	if (intPart == "" && fracPart == "") || !isDigits(intPart) || !isDigits(fracPart) ||
		(hasExponent && !isDigits(strings.TrimLeft(exponent, "+-"))) {
		return Int[T]{}, errs.Newf("invalid value: %s", str)
	}
	places := MaxDecimalDigits[T]()
	var tooBig bool
	if hasExponent {
		// On a range error, exp is the int64 bound of the same sign, which shiftDecimal handles like any huge exponent.
		exp, err := strconv.ParseInt(exponent, 10, 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return Int[T]{}, errs.Newf("invalid value: %s", str)
		}
		intPart, fracPart, tooBig = shiftDecimal(intPart, fracPart, exp, places)
	}
	// Bound the length before big.Int, whose parsing is quadratic, sees the integer part.
	intPart = strings.TrimLeft(intPart, "0")
	if tooBig || len(intPart) > maxIntegerDigits {
		if neg {
			return Minimum[T](), errs.Newf("value out of range: %s", str)
		}
		return Maximum[T](), errs.Newf("value out of range: %s", str)
	}
	value := new(big.Int)
	if intPart != "" {
		if _, ok := value.SetString(intPart, 10); !ok {
			return Int[T]{}, errs.Newf("invalid value: %s", str)
		}
	}
	var fraction int64
	for i := range places {
		fraction *= 10
		if i < len(fracPart) {
			fraction += int64(fracPart[i] - '0')
		}
	}
	value.Mul(value, multiplier[T]().AsBigInt()).Add(value, big.NewInt(fraction))
	if neg {
		value.Neg(value)
	}
	// num128.IntFromBigInt saturates silently, so check the range first to report it.
	if value.Cmp(num128.MaxInt.AsBigInt()) > 0 || value.Cmp(num128.MinInt.AsBigInt()) < 0 {
		return Int[T]{data: num128.IntFromBigInt(value)}, errs.Newf("value out of range: %s", str)
	}
	return Int[T]{data: num128.IntFromBigInt(value)}, nil
}

func isDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// shiftDecimal returns the integer and fractional digits of intPart.fracPart × 10^exp, where both parts hold only
// digits. tooBig reports a value with more than maxIntegerDigits integer digits. Neither the work nor the result grows
// with exp: a value too large is only reported, and one too small to show in places digits becomes 0.
func shiftDecimal(intPart, fracPart string, exp int64, places int) (newInt, newFrac string, tooBig bool) {
	digits := strings.TrimLeft(intPart+fracPart, "0")
	if digits == "" {
		return "", "", false
	}
	// The value is 0.digits × 10^point.
	point := len(digits) - len(fracPart)
	switch {
	case exp > int64(maxIntegerDigits-point):
		return "", "", true
	case exp <= int64(-places-point):
		return "", "", false
	}
	point += int(exp)
	switch {
	case point <= 0:
		return "", strings.Repeat("0", -point) + digits, false
	case point >= len(digits):
		return digits + strings.Repeat("0", point-len(digits)), "", false
	default:
		return digits[:point], digits[point:], false
	}
}

// FromStringForced creates a new value from a string, discarding any error. A malformed string yields 0, while an
// out-of-range one yields the saturated bound.
func FromStringForced[T fixed.Dx](str string) Int[T] {
	f, _ := FromString[T](str) //nolint:errcheck // The value returned alongside the error is the intended result here
	return f
}

// AsInteger returns the value, truncated toward zero, in the destination type. A whole part outside the destination
// type's range wraps, as a Go integer conversion does; use AsIntegerChecked() to detect that.
//
// Deprecated: Use f.AsInteger[TO]() instead.
func AsInteger[T fixed.Dx, TO xmath.Integer](f Int[T]) TO {
	return f.AsInteger[TO]()
}

// AsInteger returns the value, truncated toward zero, in the destination type. A whole part outside the destination
// type's range wraps, as a Go integer conversion does; use AsIntegerChecked() to detect that.
func (f Int[T]) AsInteger[TO xmath.Integer]() TO {
	return TO(f.data.Div(multiplier[T]()).AsInt64())
}

// AsFloat returns the equivalent value in the destination type.
//
// Deprecated: Use f.AsFloat[TO]() instead.
func AsFloat[T fixed.Dx, TO xmath.Float](f Int[T]) TO {
	return f.AsFloat[TO]()
}

// AsFloat returns the equivalent value in the destination type.
func (f Int[T]) AsFloat[TO xmath.Float]() TO {
	var t T
	// Rounding the quotient to 128 bits never changes which float32 or float64 is nearest it.
	q := new(big.Float).SetPrec(128).Quo(f.data.AsBigFloat(),
		new(big.Float).SetPrec(128).SetInt(big.NewInt(t.Multiplier())))
	if reflect.TypeFor[TO]().Bits() == 32 {
		// Going through a float64 would round twice, and can miss the nearest float32.
		f32, _ := q.Float32()
		return TO(f32)
	}
	f64, _ := q.Float64()
	return TO(f64)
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
	n := TO(f.data.Div(multiplier[T]()).AsInt64())
	if FromInteger[T](n) != f {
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
	n := f.AsFloat[TO]()
	exact := new(big.Rat).SetFrac(f.data.AsBigInt(), multiplier[T]().AsBigInt())
	if r := new(big.Rat).SetFloat64(float64(n)); r == nil || r.Cmp(exact) != 0 {
		return 0, fixed.ErrDoesNotFitInRequestedType
	}
	return n, nil
}

// Add adds this value to the passed-in value, returning a new value. A result too large for the type saturates to
// Maximum() or Minimum().
func (f Int[T]) Add(value Int[T]) Int[T] {
	sum := f.data.Add(value.data)
	// The sum wraps only when both operands have the same sign and the sum does not.
	if neg := f.data.Sign() < 0; neg == (value.data.Sign() < 0) && neg != (sum.Sign() < 0) {
		return saturated[T](neg)
	}
	return Int[T]{data: sum}
}

// Sub subtracts the passed-in value from this value, returning a new value. A result too large for the type saturates
// to Maximum() or Minimum().
func (f Int[T]) Sub(value Int[T]) Int[T] {
	diff := f.data.Sub(value.data)
	// The difference wraps only when the operands have different signs and the difference's sign is not f's.
	if neg := f.data.Sign() < 0; neg != (value.data.Sign() < 0) && neg != (diff.Sign() < 0) {
		return saturated[T](neg)
	}
	return Int[T]{data: diff}
}

// saturated returns the bound an out-of-range value is clamped to.
func saturated[T fixed.Dx](neg bool) Int[T] {
	if neg {
		return Minimum[T]()
	}
	return Maximum[T]()
}

// Mul multiplies this value by the passed-in value, returning a new value. A result too large for the type saturates to
// Maximum() or Minimum().
func (f Int[T]) Mul(value Int[T]) Int[T] {
	// The product cannot wrap when both operands fit in 64 bits, so only larger ones need big.Int.
	if fitsInInt64(f.data) && fitsInInt64(value.data) {
		return Int[T]{data: f.data.Mul(value.data).Div(multiplier[T]())}
	}
	product := new(big.Int).Mul(f.data.AsBigInt(), value.data.AsBigInt())
	return saturatedFromBig[T](product.Quo(product, multiplier[T]().AsBigInt()))
}

// Div divides this value by the passed-in value, returning a new value. A result too large for the type saturates to
// Maximum() or Minimum().
func (f Int[T]) Div(value Int[T]) Int[T] {
	// f.data*multiplier cannot wrap when f fits in 64 bits (multiplier < 2^54), so only a larger f needs big.Int.
	if fitsInInt64(f.data) {
		return Int[T]{data: f.data.Mul(multiplier[T]()).Div(value.data)}
	}
	scaled := new(big.Int).Mul(f.data.AsBigInt(), multiplier[T]().AsBigInt())
	return saturatedFromBig[T](scaled.Quo(scaled, value.data.AsBigInt()))
}

// Range bounds for the Mul/Div overflow handling. The big.Int values are only ever read, so sharing them is safe.
var (
	maxInt64As128  = num128.IntFrom64(math.MaxInt64)
	minInt64As128  = num128.IntFrom64(math.MinInt64)
	maxInt128AsBig = num128.MaxInt.AsBigInt()
	minInt128AsBig = num128.MinInt.AsBigInt()
)

// fitsInInt64 reports whether v is within the signed 64-bit range.
func fitsInInt64(v num128.Int) bool {
	return !v.GreaterThan(maxInt64As128) && !v.LessThan(minInt64As128)
}

// saturatedFromBig converts v to an Int[T], clamping to Maximum()/Minimum() when it does not fit in 128 bits.
func saturatedFromBig[T fixed.Dx](v *big.Int) Int[T] {
	if v.Cmp(maxInt128AsBig) > 0 {
		return Maximum[T]()
	}
	if v.Cmp(minInt128AsBig) < 0 {
		return Minimum[T]()
	}
	return Int[T]{data: num128.IntFromBigInt(v)}
}

// Mod returns the remainder after subtracting all full multiples of the passed-in value. The result has the sign of
// this value, as with Go's % operator.
func (f Int[T]) Mod(value Int[T]) Int[T] {
	return Int[T]{data: f.data.Mod(value.data)}
}

// Neg negates this value, returning a new value. Because Minimum() has no positive counterpart, its negation saturates
// to Maximum().
func (f Int[T]) Neg() Int[T] {
	if f.data == num128.MinInt {
		return Maximum[T]()
	}
	return Int[T]{data: f.data.Neg()}
}

// Abs returns the absolute value of this value. Because Minimum() has no positive counterpart, its absolute value
// saturates to Maximum().
func (f Int[T]) Abs() Int[T] {
	if f.data == num128.MinInt {
		return Maximum[T]()
	}
	return Int[T]{data: f.data.Abs()}
}

// Cmp returns 1 if f > n, 0 if f == n, and -1 if f < n.
func (f Int[T]) Cmp(n Int[T]) int {
	return f.data.Cmp(n.data)
}

// GreaterThan returns true if f > n.
func (f Int[T]) GreaterThan(n Int[T]) bool {
	return f.data.GreaterThan(n.data)
}

// GreaterThanOrEqual returns true if f >= n.
func (f Int[T]) GreaterThanOrEqual(n Int[T]) bool {
	return f.data.GreaterThanOrEqual(n.data)
}

// Equal returns true if f == n.
func (f Int[T]) Equal(n Int[T]) bool {
	return f.data.Equal(n.data)
}

// LessThan returns true if f < n.
func (f Int[T]) LessThan(n Int[T]) bool {
	return f.data.LessThan(n.data)
}

// LessThanOrEqual returns true if f <= n.
func (f Int[T]) LessThanOrEqual(n Int[T]) bool {
	return f.data.LessThanOrEqual(n.data)
}

// Trunc returns the value with the fractional portion removed, truncating toward zero.
func (f Int[T]) Trunc() Int[T] {
	m := multiplier[T]()
	return Int[T]{data: f.data.Div(m).Mul(m)}
}

// Floor returns the value rounded down to the nearest whole number. Because the floor of values just above Minimum()
// is not representable, this saturates to Minimum() in those cases.
func (f Int[T]) Floor() Int[T] {
	v := f.Trunc()
	if f.LessThan(Int[T]{}) && f != v {
		mult := Multiplier[T]()
		if v.LessThan(Minimum[T]().Add(mult)) {
			return Minimum[T]()
		}
		v = v.Sub(mult)
	}
	return v
}

// Ceil returns the value rounded up to the nearest whole number. Because the ceiling of values just below Maximum()
// is not representable, this saturates to Maximum() in those cases.
func (f Int[T]) Ceil() Int[T] {
	v := f.Trunc()
	if f.GreaterThan(Int[T]{}) && f != v {
		mult := Multiplier[T]()
		if v.GreaterThan(Maximum[T]().Sub(mult)) {
			return Maximum[T]()
		}
		v = v.Add(mult)
	}
	return v
}

// Round returns the nearest integer, rounding half away from zero. Because the result near Minimum() or Maximum() is
// not always representable, this saturates to Minimum() or Maximum() in those cases.
func (f Int[T]) Round() Int[T] {
	one := Multiplier[T]()
	half := Int[T]{data: one.data.Div(num128.IntFrom64(2))}
	value := f.Trunc()
	rem := f.Sub(value)
	if rem.GreaterThanOrEqual(half) {
		if value.GreaterThan(Maximum[T]().Sub(one)) {
			return Maximum[T]()
		}
		value = value.Add(one)
	} else if rem.LessThanOrEqual(half.Neg()) {
		if value.LessThan(Minimum[T]().Add(one)) {
			return Minimum[T]()
		}
		value = value.Sub(one)
	}
	return value
}

// Min returns the minimum of this value or its argument.
func (f Int[T]) Min(value Int[T]) Int[T] {
	if f.data.LessThan(value.data) {
		return f
	}
	return value
}

// Max returns the maximum of this value or its argument.
func (f Int[T]) Max(value Int[T]) Int[T] {
	if f.data.GreaterThan(value.data) {
		return f
	}
	return value
}

// Inc returns the value incremented by 1, saturating to Maximum().
func (f Int[T]) Inc() Int[T] {
	return f.Add(Multiplier[T]())
}

// Dec returns the value decremented by 1, saturating to Minimum().
func (f Int[T]) Dec() Int[T] {
	return f.Sub(Multiplier[T]())
}

// CommaWithSign returns the same as Comma(), but prefixes the value with a '+' if it is not negative.
func (f Int[T]) CommaWithSign() string {
	if f.data.Sign() >= 0 {
		return "+" + f.Comma()
	}
	return f.Comma()
}

// Comma returns the same as String(), but with thousands separators.
func (f Int[T]) Comma() string {
	return xstrings.CommaFromStringNum(f.String())
}

// StringWithSign returns the same as String(), but prefixes the value with a '+' if it is not negative.
func (f Int[T]) StringWithSign() string {
	if f.data.Sign() >= 0 {
		return "+" + f.String()
	}
	return f.String()
}

// String implements fmt.Stringer.
func (f Int[T]) String() string {
	mult := multiplier[T]()
	integer := f.data.Div(mult)
	iStr := integer.String()
	fraction := f.data.Sub(integer.Mul(mult))
	if fraction.IsZero() {
		return iStr
	}
	if fraction.Sign() < 0 {
		fraction = fraction.Neg()
	}
	fStr := fraction.Add(mult).String()
	for i := len(fStr) - 1; i > 0; i-- {
		if fStr[i] != '0' {
			fStr = fStr[1 : i+1]
			break
		}
	}
	var neg string
	if integer.IsZero() && f.data.Sign() < 0 {
		neg = "-"
	} else {
		neg = ""
	}
	return fmt.Sprintf("%s%s.%s", neg, iStr, fStr)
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
