// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//nolint:goconst // I'd rather have the strings inline than extracted out into a constant for the tests.
package num128_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"math/rand"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/num128"
)

const (
	maxUint64PlusOneAsStr  = "18446744073709551616"
	maxUint128AsStr        = "340282366920938463463374607431768211455"
	maxUint128PlusOneAsStr = "340282366920938463463374607431768211456"
)

var uTable = []*uInfo{
	{
		IsUint64:  true,
		IsUint128: true,
	},
	{
		Uint64:    1,
		IsUint64:  true,
		IsUint128: true,
	},
	{
		ValueAsStr: "18446744073712590000",
		IsUint128:  true,
	},
	{
		Uint64:    math.MaxUint64,
		IsUint64:  true,
		IsUint128: true,
	},
	{
		ValueAsStr: maxUint64PlusOneAsStr,
		IsUint128:  true,
	},
	{
		ValueAsStr: maxUint128AsStr,
		IsUint128:  true,
	},
	{
		ValueAsStr:              maxUint128PlusOneAsStr,
		ExpectedConversionAsStr: maxUint128AsStr,
	},
	{
		ValueAsStr:              "999999999999999999999999999999999999999999",
		ExpectedConversionAsStr: maxUint128AsStr,
	},
	{
		ValueAsStr:              "-1",
		ExpectedConversionAsStr: "0",
	},
}

type uInfo struct {
	ValueAsStr              string
	ExpectedConversionAsStr string
	Uint64                  uint64
	IsUint64                bool
	IsUint128               bool
}

func init() {
	for _, d := range uTable {
		if d.IsUint64 {
			d.ValueAsStr = strconv.FormatUint(d.Uint64, 10)
		}
		if d.ExpectedConversionAsStr == "" {
			d.ExpectedConversionAsStr = d.ValueAsStr
		}
	}
}

func bigUintFromStr(t *testing.T, one *uInfo, index int) *big.Int {
	t.Helper()
	b, ok := new(big.Int).SetString(one.ValueAsStr, 10)
	c := check.New(t)
	c.True(ok, "index %d", index)
	c.Equal(one.ValueAsStr, b.String(), "index %d", index)
	return b
}

func TestUint128FromBigInt(t *testing.T) {
	c := check.New(t)
	for i, one := range uTable {
		c.Equal(one.ExpectedConversionAsStr, num128.UintFromBigInt(bigUintFromStr(t, one, i)).String(), "index %d", i)
	}
}

func TestUint128AsBigIntAndToBigInt(t *testing.T) {
	c := check.New(t)
	var reused big.Int
	for i, one := range uTable {
		if one.IsUint128 {
			v := num128.UintFromBigInt(bigUintFromStr(t, one, i))
			c.Equal(one.ValueAsStr, v.AsBigInt().String(), "index %d", i)
			v.ToBigInt(&reused)
			c.Equal(one.ValueAsStr, reused.String(), "index %d", i)
		}
	}
}

func TestUint128From64AndAsUint64(t *testing.T) {
	c := check.New(t)
	for i, one := range uTable {
		if one.IsUint64 {
			v := num128.UintFrom64(one.Uint64)
			c.Equal(one.ExpectedConversionAsStr, v.String(), "index %d", i)
			c.Equal(one.Uint64, v.AsUint64(), "index %d", i)
		}
	}
}

func TestUint128IsUint64(t *testing.T) {
	c := check.New(t)
	for i, one := range uTable {
		if one.IsUint128 {
			c.Equal(one.IsUint64, num128.UintFromBigInt(bigUintFromStr(t, one, i)).IsUint64(), "index %d", i)
		}
	}
}

func TestUint128Inc(t *testing.T) {
	c := check.New(t)
	big1 := new(big.Int).SetInt64(1)
	for i, one := range uTable {
		if one.IsUint128 {
			b := bigUintFromStr(t, one, i)
			v := num128.UintFromBigInt(b)
			if v == num128.MaxUint {
				c.Equal(num128.Uint{}, v.Inc(), "index %d", i)
			} else {
				b.Add(b, big1)
				c.Equal(b.String(), v.Inc().AsBigInt().String(), "index %d", i)
			}
		}
	}
}

func TestUint128Dec(t *testing.T) {
	c := check.New(t)
	big1 := new(big.Int).SetInt64(1)
	for i, one := range uTable {
		if one.IsUint128 {
			b := bigUintFromStr(t, one, i)
			v := num128.UintFromBigInt(b)
			if v.IsZero() {
				c.Equal(num128.MaxUint, v.Dec(), "index %d", i)
			} else {
				b.Sub(b, big1)
				c.Equal(b.String(), v.Dec().AsBigInt().String(), "index %d", i)
			}
		}
	}
}

func TestUint128Add(t *testing.T) {
	c := check.New(t)
	c.Equal(num128.UintFrom64(0), num128.UintFrom64(0).Add(num128.UintFrom64(0)))
	c.Equal(num128.UintFrom64(120), num128.UintFrom64(22).Add(num128.UintFrom64(98)))
	c.Equal(num128.UintFromComponents(1, 0), num128.UintFromComponents(0, 0xFFFFFFFFFFFFFFFF).Add(num128.UintFrom64(1)))
	c.Equal(num128.UintFrom64(0), num128.MaxUint.Add(num128.UintFrom64(1)))
}

func TestUint128Sub(t *testing.T) {
	c := check.New(t)
	c.Equal(num128.UintFrom64(0), num128.UintFrom64(0).Sub(num128.UintFrom64(0)))
	c.Equal(num128.UintFromComponents(0, 0xFFFFFFFFFFFFFFFF), num128.UintFromComponents(1, 0).Sub(num128.UintFrom64(1)))
	c.Equal(num128.MaxUint, num128.UintFrom64(0).Sub(num128.UintFrom64(1)))
}

func TestUint128Cmp(t *testing.T) {
	c := check.New(t)
	c.Equal(0, num128.UintFrom64(0).Cmp(num128.UintFrom64(0)))
	c.Equal(-1, num128.UintFrom64(1).Cmp(num128.UintFrom64(2)))
	c.Equal(-1, num128.UintFrom64(22).Cmp(num128.UintFrom64(98)))
	c.Equal(1, num128.UintFromComponents(1, 0).Cmp(num128.UintFrom64(1)))
	c.Equal(1, num128.UintFromComponents(1, 2).Cmp(num128.UintFromComponents(1, 1)))
	c.Equal(-1, num128.UintFrom64(0).Cmp(num128.MaxUint))
	c.Equal(1, num128.MaxUint.Cmp(num128.UintFrom64(0)))
	c.Equal(0, num128.MaxUint.Cmp(num128.MaxUint)) //nolint:gocritic // Yes, we meant to compare the same value
}

func TestUint128GreaterThan(t *testing.T) {
	c := check.New(t)
	c.False(num128.UintFrom64(0).GreaterThan(num128.UintFrom64(0)))
	c.False(num128.UintFrom64(1).GreaterThan(num128.UintFrom64(2)))
	c.False(num128.UintFrom64(22).GreaterThan(num128.UintFrom64(98)))
	c.False(num128.UintFrom64(0).GreaterThan(num128.MaxUint))
	c.False(num128.MaxUint.GreaterThan(num128.MaxUint))
	c.True(num128.UintFromComponents(1, 0).GreaterThan(num128.UintFrom64(1)))
	c.True(num128.MaxUint.GreaterThan(num128.UintFrom64(0)))
}

func TestUint128GreaterOrEqualTo(t *testing.T) {
	c := check.New(t)
	c.True(num128.UintFrom64(0).GreaterThanOrEqual(num128.UintFrom64(0)))
	c.False(num128.UintFrom64(1).GreaterThanOrEqual(num128.UintFrom64(2)))
	c.False(num128.UintFrom64(22).GreaterThanOrEqual(num128.UintFrom64(98)))
	c.False(num128.UintFrom64(0).GreaterThanOrEqual(num128.UintFrom64(1)))
	c.False(num128.UintFrom64(0).GreaterThanOrEqual(num128.MaxUint))
	c.True(num128.MaxUint.GreaterThanOrEqual(num128.MaxUint))
	c.True(num128.UintFromComponents(1, 0).GreaterThanOrEqual(num128.UintFrom64(1)))
	c.True(num128.MaxUint.GreaterThanOrEqual(num128.UintFrom64(0)))
}

func TestUint128LessThan(t *testing.T) {
	c := check.New(t)
	c.False(num128.UintFrom64(0).LessThan(num128.UintFrom64(0)))
	c.True(num128.UintFrom64(1).LessThan(num128.UintFrom64(2)))
	c.True(num128.UintFrom64(22).LessThan(num128.UintFrom64(98)))
	c.True(num128.UintFrom64(0).LessThan(num128.UintFrom64(1)))
	c.True(num128.UintFrom64(0).LessThan(num128.MaxUint))
	c.False(num128.MaxUint.LessThan(num128.MaxUint))
	c.False(num128.UintFromComponents(1, 0).LessThan(num128.UintFrom64(1)))
	c.False(num128.MaxUint.LessThan(num128.UintFrom64(0)))
}

func TestUint128LessOrEqualTo(t *testing.T) {
	c := check.New(t)
	c.True(num128.UintFrom64(0).LessThanOrEqual(num128.UintFrom64(0)))
	c.True(num128.UintFrom64(1).LessThanOrEqual(num128.UintFrom64(2)))
	c.True(num128.UintFrom64(22).LessThanOrEqual(num128.UintFrom64(98)))
	c.True(num128.UintFrom64(0).LessThanOrEqual(num128.UintFrom64(1)))
	c.True(num128.UintFrom64(0).LessThanOrEqual(num128.MaxUint))
	c.True(num128.MaxUint.LessThanOrEqual(num128.MaxUint))
	c.False(num128.UintFromComponents(1, 0).LessThanOrEqual(num128.UintFrom64(1)))
	c.False(num128.MaxUint.LessThanOrEqual(num128.UintFrom64(0)))
}

func TestUint128Mul(t *testing.T) {
	c := check.New(t)
	bigMax64 := new(big.Int).SetInt64(math.MaxInt64)
	c.Equal(num128.UintFrom64(0), num128.UintFrom64(0).Mul(num128.UintFrom64(0)))
	c.Equal(num128.UintFrom64(4), num128.UintFrom64(2).Mul(num128.UintFrom64(2)))
	c.Equal(num128.UintFrom64(0), num128.UintFrom64(1).Mul(num128.UintFrom64(0)))
	c.Equal(num128.UintFrom64(1176), num128.UintFrom64(12).Mul(num128.UintFrom64(98)))
	c.Equal(num128.UintFromBigInt(new(big.Int).Mul(bigMax64, bigMax64)), num128.UintFrom64(math.MaxInt64).Mul(num128.UintFrom64(math.MaxInt64)))
}

func TestUint128Div(t *testing.T) {
	c := check.New(t)
	left, _ := new(big.Int).SetString("170141183460469231731687303715884105728", 10)
	result, _ := new(big.Int).SetString("17014118346046923173168730371588410", 10)
	c.Equal(num128.UintFrom64(0), num128.UintFrom64(1).Div(num128.UintFrom64(2)))
	c.Equal(num128.UintFrom64(3), num128.UintFrom64(11).Div(num128.UintFrom64(3)))
	c.Equal(num128.UintFrom64(4), num128.UintFrom64(12).Div(num128.UintFrom64(3)))
	c.Equal(num128.UintFrom64(1), num128.UintFrom64(10).Div(num128.UintFrom64(10)))
	c.Equal(num128.UintFrom64(1), num128.UintFromComponents(1, 0).Div(num128.UintFromComponents(1, 0)))
	c.Equal(num128.UintFrom64(2), num128.UintFromComponents(246, 0).Div(num128.UintFromComponents(123, 0)))
	c.Equal(num128.UintFrom64(2), num128.UintFromComponents(246, 0).Div(num128.UintFromComponents(122, 0)))
	c.Equal(num128.UintFromBigInt(result), num128.UintFromBigInt(left).Div(num128.UintFrom64(10000)))
}

func TestUint128Json(t *testing.T) {
	c := check.New(t)
	for i, one := range uTable {
		if !one.IsUint128 {
			continue
		}
		in := num128.UintFromStringNoCheck(one.ValueAsStr)
		data, err := json.Marshal(in)
		c.NoError(err, "index %d", i)
		var out num128.Uint
		c.NoError(json.Unmarshal(data, &out), "index %d", i)
		c.Equal(in, out, "index %d", i)
	}

	// A JSON null leaves the value unchanged.
	holder := struct{ U num128.Uint }{U: num128.UintFrom64(5)}
	c.NoError(json.Unmarshal([]byte(`{"U":null}`), &holder))
	c.Equal(num128.UintFrom64(5), holder.U)
}

func TestUint128Yaml(t *testing.T) {
	c := check.New(t)
	for i, one := range uTable {
		if !one.IsUint128 {
			continue
		}
		in := num128.UintFromStringNoCheck(one.ValueAsStr)
		data, err := yaml.Marshal(in)
		c.NoError(err, "index %d", i)
		var out num128.Uint
		c.NoError(yaml.Unmarshal(data, &out), "index %d", i)
		c.Equal(in, out, "index %d", i)
	}
}

func TestUintFromFloat64(t *testing.T) {
	c := check.New(t)

	c.Equal(num128.Uint{}, num128.UintFromFloat64(0))
	c.Equal(num128.Uint{}, num128.UintFromFloat64(-1))
	c.Equal(num128.Uint{}, num128.UintFromFloat64(-math.MaxFloat64))
	c.Equal(num128.Uint{}, num128.UintFromFloat64(math.NaN()))

	c.Equal(num128.UintFrom64(1), num128.UintFromFloat64(1.0))
	c.Equal(num128.UintFrom64(42), num128.UintFromFloat64(42.5)) // truncation

	// float64(math.MaxUint64) rounds up to 2^64, so the result is MaxUint64+1.
	maxUint64Float := float64(math.MaxUint64)
	result := num128.UintFromFloat64(maxUint64Float)
	c.True(result.GreaterThanOrEqual64(math.MaxUint64))

	largeFloat := float64(math.MaxUint64) * 2
	result = num128.UintFromFloat64(largeFloat)
	c.True(result.GreaterThan64(math.MaxUint64))

	c.Equal(num128.MaxUint, num128.UintFromFloat64(math.MaxFloat64))
	c.Equal(num128.MaxUint, num128.UintFromFloat64(math.Inf(1)))
}

func TestUintFromString(t *testing.T) {
	c := check.New(t)

	cases := []struct {
		input    string
		expected num128.Uint
	}{
		{"0", num128.UintFrom64(0)},
		{"1", num128.UintFrom64(1)},
		{"42", num128.UintFrom64(42)},
		{"18446744073709551615", num128.UintFrom64(math.MaxUint64)}, // MaxUint64
		{"0x10", num128.UintFrom64(16)},                             // hex
		{"0b1010", num128.UintFrom64(10)},                           // binary
		{"010", num128.UintFrom64(8)},                               // octal
		{"0X20", num128.UintFrom64(32)},
		{"0xff", num128.UintFrom64(255)},
		{"0XFF", num128.UintFrom64(255)},
		{"0xDEADBEEFDEADBEEFDEADBEEFDEADBEEF", num128.UintFromComponents(0xDEADBEEFDEADBEEF, 0xDEADBEEFDEADBEEF)},
		{"0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFE", num128.UintFromComponents(math.MaxUint64, math.MaxUint64-1)},
		{"1e28", num128.UintFromComponents(0x204FCE5E, 0x3E25026110000000)},
		{"-0", num128.Uint{}},
	}

	for i, tc := range cases {
		result, err := num128.UintFromString(tc.input)
		c.NoError(err, "index %d", i)
		c.Equal(tc.expected, result, "index %d", i)
	}

	result, err := num128.UintFromString("1e2")
	c.NoError(err)
	c.Equal(num128.UintFrom64(100), result)

	result, err = num128.UintFromString("1.5e2")
	c.NoError(err)
	c.Equal(num128.UintFrom64(150), result)

	invalidInputs := []string{
		"",
		"abc",
		"12.5", // non-integer float without exponent
		"1.5e0.5",
		"not a number",
		" ",
		"123abc",
		"--123",
		"++123",
		"0x", // incomplete hex
		"0b", // incomplete binary
		"0xGHI",
	}

	for i, input := range invalidInputs {
		_, err = num128.UintFromString(input)
		c.HasError(err, "index %d", i)
	}

	// A long input is abbreviated in the error on a rune boundary.
	_, err = num128.UintFromString("a" + strings.Repeat("é", 100))
	c.True(utf8.ValidString(err.Error()), "%q", err)

	// Out-of-range input returns an error along with the saturated bound.
	for i, tc := range []struct {
		input    string
		expected num128.Uint
	}{
		{"-1", num128.Uint{}},
		{maxUint128PlusOneAsStr, num128.MaxUint},
		{"1e39", num128.MaxUint},
	} {
		result, err = num128.UintFromString(tc.input)
		c.HasError(err, "index %d", i)
		c.Equal(tc.expected, result, "index %d", i)
	}
}

func TestUintFromStringAllocationIsBounded(t *testing.T) {
	c := check.New(t)
	for i, input := range []string{"1e646456992", strings.Repeat("9", 1<<20), strings.Repeat("9", 1<<20) + "e1"} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, _ = num128.UintFromString(input) //nolint:errcheck // Only the allocation matters here
		runtime.ReadMemStats(&after)
		allocated := after.TotalAlloc - before.TotalAlloc
		c.True(allocated < 64<<10, "index %d: %d bytes allocated", i, allocated)
	}
}

func TestUintFromStringNoCheck(t *testing.T) {
	c := check.New(t)

	c.Equal(num128.UintFrom64(42), num128.UintFromStringNoCheck("42"))

	c.Equal(num128.Uint{}, num128.UintFromStringNoCheck("invalid"))
	c.Equal(num128.Uint{}, num128.UintFromStringNoCheck(""))
	c.Equal(num128.Uint{}, num128.UintFromStringNoCheck("-1"))
}

func TestUintFromComponents(t *testing.T) {
	c := check.New(t)

	testCases := []struct { //nolint:govet // Don't care about optimal pointer bytes in tests
		hi, lo   uint64
		expected string
	}{
		{0, 0, "0"},
		{0, 1, "1"},
		{1, 0, "18446744073709551616"}, // 2^64
		{math.MaxUint64, math.MaxUint64, maxUint128AsStr},
	}

	for i, tc := range testCases {
		result := num128.UintFromComponents(tc.hi, tc.lo)
		high, low := result.Components()
		c.Equal(tc.hi, high, "index %d", i)
		c.Equal(tc.lo, low, "index %d", i)
		c.Equal(tc.expected, result.String(), "index %d", i)
	}
}

func TestUintFromRand(t *testing.T) {
	c := check.New(t)

	source := rand.New(rand.NewSource(42)) //nolint:gosec // Fixed seed for reproducibility

	values := make(map[string]bool)
	for range 100 {
		result := num128.UintFromRand(source)
		str := result.String()
		c.False(values[str], "Random values should be unique: %s", str)
		values[str] = true
	}
}

func TestIsZero(t *testing.T) {
	c := check.New(t)

	c.True(num128.Uint{}.IsZero())
	c.True(num128.UintFrom64(0).IsZero())
	c.False(num128.UintFrom64(1).IsZero())
	c.False(num128.UintFromComponents(0, 1).IsZero())
	c.False(num128.UintFromComponents(1, 0).IsZero())
	c.False(num128.MaxUint.IsZero())
}

func TestAsBigFloat(t *testing.T) {
	c := check.New(t)

	testCases := []num128.Uint{
		num128.UintFrom64(0),
		num128.UintFrom64(1),
		num128.UintFrom64(42),
		num128.MaxUint,
	}

	for i, tc := range testCases {
		c.Equal(tc.String(), tc.AsBigFloat().Text('f', 0), "index %d", i)
	}
}

// TestAsFloat64SingleRounding verifies that AsFloat64 rounds the true 128-bit value once, matching big.Int.Float64,
// rather than double-rounding float64(hi) and float64(lo).
func TestAsFloat64SingleRounding(t *testing.T) {
	c := check.New(t)

	for _, tc := range []struct {
		hi, lo uint64
	}{
		// The hi == 0 fast path.
		{hi: 0, lo: 0},
		{hi: 0, lo: 1},
		{hi: 0, lo: 42},
		{hi: 0, lo: math.MaxUint64},
		{hi: 1, lo: 0}, // 2^64
		// Values found to land 1 ULP off under the old double-rounding implementation.
		{hi: 4336635309391699200, lo: 17908815611234327373},
		{hi: 129007619635537288, lo: 10901813878762727394},
		{hi: 55833241962612916, lo: 10426898480789762980},
	} {
		u := num128.UintFromComponents(tc.hi, tc.lo)
		want, _ := u.AsBigInt().Float64()
		c.Equal(want, u.AsFloat64(), "hi=%d lo=%d", tc.hi, tc.lo)
	}

	// Deterministic sweep, including the negative Int range.
	r := rand.New(rand.NewSource(1)) //nolint:gosec // deterministic generator is intentional for reproducible tests
	for range 200000 {
		u := num128.UintFromComponents(r.Uint64(), r.Uint64())
		want, _ := u.AsBigInt().Float64()
		c.Equal(want, u.AsFloat64(), "uint %s", u.String())

		i := num128.IntFromComponents(r.Uint64(), r.Uint64())
		iWant, _ := i.AsBigInt().Float64()
		c.Equal(iWant, i.AsFloat64(), "int %s", i.String())
	}
}

func TestIsIntAndAsInt(t *testing.T) {
	c := check.New(t)

	c.True(num128.UintFrom64(0).IsInt())
	c.True(num128.UintFrom64(1).IsInt())
	c.True(num128.UintFrom64(math.MaxInt64).IsInt())

	signBitSet := num128.UintFromComponents(0x8000000000000000, 0)
	c.False(signBitSet.IsInt())

	val := num128.UintFrom64(42)
	intVal := val.AsInt()
	c.Equal("42", intVal.String())
}

func TestAdd64(t *testing.T) {
	c := check.New(t)

	c.Equal(num128.UintFrom64(5), num128.UintFrom64(2).Add64(3))

	maxUint64 := num128.UintFrom64(math.MaxUint64)
	result := maxUint64.Add64(1)
	c.Equal(num128.UintFromComponents(1, 0), result)

	highVal := num128.UintFromComponents(1, 0)
	result = highVal.Add64(42)
	c.Equal(num128.UintFromComponents(1, 42), result)
}

func TestSub64(t *testing.T) {
	c := check.New(t)

	c.Equal(num128.UintFrom64(2), num128.UintFrom64(5).Sub64(3))

	highVal := num128.UintFromComponents(1, 0)
	result := highVal.Sub64(1)
	c.Equal(num128.UintFrom64(math.MaxUint64), result)

	result = num128.UintFrom64(0).Sub64(1)
	expected := num128.UintFromComponents(math.MaxUint64, math.MaxUint64)
	c.Equal(expected, result)
}

func TestCmp64(t *testing.T) {
	c := check.New(t)

	c.Equal(0, num128.UintFrom64(42).Cmp64(42))

	c.Equal(-1, num128.UintFrom64(1).Cmp64(2))

	c.Equal(1, num128.UintFrom64(5).Cmp64(3))

	c.Equal(1, num128.UintFromComponents(1, 0).Cmp64(math.MaxUint64))
}

func TestComparison64Methods(t *testing.T) {
	c := check.New(t)

	val42 := num128.UintFrom64(42)
	highVal := num128.UintFromComponents(1, 0)

	c.True(val42.GreaterThan64(41))
	c.False(val42.GreaterThan64(42))
	c.False(val42.GreaterThan64(43))
	c.True(highVal.GreaterThan64(math.MaxUint64))

	c.True(val42.GreaterThanOrEqual64(41))
	c.True(val42.GreaterThanOrEqual64(42))
	c.False(val42.GreaterThanOrEqual64(43))
	c.True(highVal.GreaterThanOrEqual64(0))

	c.True(val42.Equal64(42))
	c.False(val42.Equal64(41))
	c.False(highVal.Equal64(0))

	c.False(val42.LessThan64(41))
	c.False(val42.LessThan64(42))
	c.True(val42.LessThan64(43))
	c.False(highVal.LessThan64(math.MaxUint64))

	c.False(val42.LessThanOrEqual64(41))
	c.True(val42.LessThanOrEqual64(42))
	c.True(val42.LessThanOrEqual64(43))
	c.False(highVal.LessThanOrEqual64(0))
}

func TestBitLen(t *testing.T) {
	c := check.New(t)

	c.Equal(0, num128.UintFrom64(0).BitLen())
	c.Equal(1, num128.UintFrom64(1).BitLen())
	c.Equal(2, num128.UintFrom64(2).BitLen())
	c.Equal(3, num128.UintFrom64(4).BitLen())
	c.Equal(64, num128.UintFrom64(math.MaxUint64).BitLen())
	c.Equal(65, num128.UintFromComponents(1, 0).BitLen())
	c.Equal(128, num128.MaxUint.BitLen())
}

func TestOnesCount(t *testing.T) {
	c := check.New(t)

	c.Equal(0, num128.UintFrom64(0).OnesCount())
	c.Equal(1, num128.UintFrom64(1).OnesCount())
	c.Equal(2, num128.UintFrom64(3).OnesCount()) // 0b11
	c.Equal(64, num128.UintFrom64(math.MaxUint64).OnesCount())

	c.Equal(1, num128.UintFromComponents(1, 0).OnesCount()) // Only one bit set in high part
	c.Equal(2, num128.UintFromComponents(1, 1).OnesCount()) // One bit set in each half
	c.Equal(128, num128.UintFromComponents(math.MaxUint64, math.MaxUint64).OnesCount())
}

func TestBitOperations(t *testing.T) {
	c := check.New(t)

	val := num128.UintFrom64(5) // 0b101

	c.Equal(uint(1), val.Bit(0)) // LSB
	c.Equal(uint(0), val.Bit(1))
	c.Equal(uint(1), val.Bit(2))
	c.Equal(uint(0), val.Bit(3))

	c.Equal(uint(0), val.Bit(-1))
	c.Equal(uint(0), val.Bit(128))

	edges := num128.UintFromComponents(0x8000000000000001, 0x8000000000000001)
	c.Equal(uint(1), edges.Bit(63))
	c.Equal(uint(1), edges.Bit(64))
	c.Equal(uint(1), edges.Bit(127))

	result := val.SetBit(1, 1) // Set bit 1
	c.Equal(uint(1), result.Bit(1))
	c.Equal(num128.UintFrom64(7), result) // 0b111

	result = val.SetBit(0, 0) // Clear bit 0
	c.Equal(uint(0), result.Bit(0))
	c.Equal(num128.UintFrom64(4), result) // 0b100

	result = val.SetBit(65, 1) // Set bit 65 (in high part)
	c.Equal(uint(1), result.Bit(65))

	result = num128.UintFromComponents(0xFF, 0).SetBit(66, 0)
	c.Equal(num128.UintFromComponents(0xFB, 0), result)

	result = val.SetBit(-1, 1)
	c.Equal(val, result)
	result = val.SetBit(128, 1)
	c.Equal(val, result)
}

func TestBitwiseOperations(t *testing.T) {
	c := check.New(t)

	val1 := num128.UintFrom64(0b1010) // 10
	val2 := num128.UintFrom64(0b1100) // 12

	notVal1 := val1.Not()
	c.Equal(uint(0), notVal1.Bit(1)) // Was 1, now 0
	c.Equal(uint(1), notVal1.Bit(0)) // Was 0, now 1

	c.Equal(num128.UintFrom64(0b1000), val1.And(val2)) // 8

	c.Equal(num128.UintFrom64(0b1000), val1.And64(0b1100))

	c.Equal(num128.UintFrom64(0b0010), val1.AndNot(val2)) // 2

	// AndNot64 keeps the high bits, since the 64-bit operand has none to clear them with.
	c.Equal(num128.UintFrom64(0b0010), val1.AndNot64(0b1100))
	c.Equal(num128.UintFromComponents(5, 0b0010), num128.UintFromComponents(5, 0b1010).AndNot64(0b1100))

	c.Equal(num128.UintFrom64(0b1110), val1.Or(val2)) // 14

	c.Equal(num128.UintFrom64(0b1110), val1.Or64(0b1100))

	c.Equal(num128.UintFrom64(0b0110), val1.Xor(val2)) // 6

	c.Equal(num128.UintFrom64(0b0110), val1.Xor64(0b1100))
}

func TestZeroCount(t *testing.T) {
	c := check.New(t)

	c.Equal(uint(128), num128.UintFrom64(0).LeadingZeros())
	c.Equal(uint(127), num128.UintFrom64(1).LeadingZeros())
	c.Equal(uint(64), num128.UintFrom64(math.MaxUint64).LeadingZeros())
	c.Equal(uint(63), num128.UintFromComponents(1, 0).LeadingZeros())
	c.Equal(uint(0), num128.MaxUint.LeadingZeros())

	c.Equal(uint(128), num128.UintFrom64(0).TrailingZeros())
	c.Equal(uint(0), num128.UintFrom64(1).TrailingZeros())
	c.Equal(uint(1), num128.UintFrom64(2).TrailingZeros())
	c.Equal(uint(2), num128.UintFrom64(4).TrailingZeros())

	highOnly := num128.UintFromComponents(1, 0)
	c.Equal(uint(64), highOnly.TrailingZeros())
}

func TestShiftOperations(t *testing.T) {
	c := check.New(t)

	val := num128.UintFrom64(5) // 0b101

	c.Equal(val, val.LeftShift(0)) // No shift
	c.Equal(num128.UintFrom64(10), val.LeftShift(1))
	c.Equal(num128.UintFrom64(20), val.LeftShift(2))

	result := val.LeftShift(64)
	c.Equal(num128.UintFromComponents(5, 0), result)

	result = val.LeftShift(65)
	c.Equal(num128.UintFromComponents(10, 0), result)

	large := num128.UintFromComponents(5, 0)
	c.Equal(large, large.RightShift(0)) // No shift

	result = large.RightShift(64)
	c.Equal(num128.UintFrom64(5), result)

	result = large.RightShift(65)
	c.Equal(num128.UintFrom64(2), result) // 5 >> 1 = 2
}

func TestMul64(t *testing.T) {
	c := check.New(t)

	c.Equal(num128.UintFrom64(15), num128.UintFrom64(3).Mul64(5))

	large := num128.UintFrom64(math.MaxUint32 + 1)
	result := large.Mul64(math.MaxUint32 + 1)
	c.True(result.GreaterThan64(math.MaxUint64))

	withHigh := num128.UintFromComponents(1, 0)
	result = withHigh.Mul64(2)
	c.Equal(num128.UintFromComponents(2, 0), result)
}

func TestDivisionByZeroPanics(t *testing.T) {
	c := check.New(t)

	val := num128.UintFrom64(42)

	c.Panics(func() {
		val.Div(num128.Uint{})
	})

	c.Panics(func() {
		val.Div64(0)
	})

	c.Panics(func() {
		val.DivMod(num128.Uint{})
	})

	c.Panics(func() {
		val.DivMod64(0)
	})

	c.Panics(func() {
		val.Mod(num128.Uint{})
	})

	c.Panics(func() {
		val.Mod64(0)
	})
}

func TestDivisionEdgeCases(t *testing.T) {
	c := check.New(t)

	val := num128.UintFrom64(42)

	c.Equal(val, val.Div64(1))
	c.Equal(val, val.Div(num128.UintFrom64(1)))

	c.Equal(num128.UintFrom64(1), val.Div64(42))
	c.Equal(num128.UintFrom64(1), val.Div(val))

	// A power-of-2 divisor takes the right-shift path.
	c.Equal(num128.UintFrom64(10), num128.UintFrom64(80).Div64(8)) // 8 = 2^3

	c.Equal(num128.UintFrom64(2), num128.UintFrom64(42).Mod64(5))
	c.Equal(num128.Uint{}, num128.UintFrom64(42).Mod64(1)) // mod 1 = 0

	q, r := num128.UintFrom64(42).DivMod64(5)
	c.Equal(num128.UintFrom64(8), q)
	c.Equal(num128.UintFrom64(2), r)
}

func TestUintDivisionEdgeCases(t *testing.T) {
	c := check.New(t)
	for i, tc := range []struct {
		u, q, r num128.Uint
		n       uint64
	}{
		{
			u: num128.UintFromComponents(0x8000000000000000, 0),
			q: num128.UintFromComponents(0x4000000000000000, 0),
			n: 2,
		},
		{
			u: num128.UintFromComponents(0x123456789ABCDEF0, 0xFEDCBA9876543210),
			q: num128.UintFromComponents(0x000123456789ABCD, 0xEF0FEDCBA9876543),
			r: num128.UintFrom64(0x210),
			n: 0x1000,
		},
	} {
		n := num128.UintFrom64(tc.n)
		c.Equal(tc.q, tc.u.Div(n), "index %d", i)
		q, r := tc.u.DivMod(n)
		c.Equal(tc.q, q, "index %d", i)
		c.Equal(tc.r, r, "index %d", i)
		c.Equal(tc.r, tc.u.Mod(n), "index %d", i)

		c.Equal(tc.q, tc.u.Div64(tc.n), "index %d", i)
		q, r = tc.u.DivMod64(tc.n)
		c.Equal(tc.q, q, "index %d", i)
		c.Equal(tc.r, r, "index %d", i)
		c.Equal(tc.r, tc.u.Mod64(tc.n), "index %d", i)
	}
}

func TestUintEqual(t *testing.T) {
	c := check.New(t)

	a := num128.UintFrom64(42)
	b := num128.UintFrom64(42)
	different := num128.UintFrom64(24)

	c.True(a.Equal(b))
	c.False(a.Equal(different))
	c.True(num128.Uint{}.Equal(num128.Uint{})) //nolint:gocritic // Yes, we know this is pointless, but we need to test it
}

func TestUintModSpecialCases(t *testing.T) {
	c := check.New(t)

	dividend := num128.UintFrom64(12345)
	divisorOne := num128.UintFrom64(1)

	mod := dividend.Mod(divisorOne)
	c.Equal(num128.Uint{}, mod)

	dividend2 := num128.UintFrom64(12345)
	divisor2 := num128.UintFrom64(100)

	mod2 := dividend2.Mod(divisor2)
	expected2 := num128.UintFrom64(12345 % 100)
	c.Equal(expected2, mod2)

	dividend3 := num128.UintFromComponents(0x123456789ABCDEF0, 0xFEDCBA9876543210)
	divisor3 := num128.UintFromComponents(0x100000000000000, 0) // Single bit at position 56

	mod3 := dividend3.Mod(divisor3)
	c.True(mod3.LessThan(divisor3))

	small := num128.UintFrom64(42)
	large := num128.UintFromComponents(1, 0)

	mod4 := small.Mod(large)
	c.Equal(small, mod4)
}

func TestDivMod128Functions(t *testing.T) {
	c := check.New(t)

	dividend := num128.UintFromComponents(0x123456789ABCDEF0, 0xFEDCBA9876543210)
	divisor := num128.UintFromComponents(0x1000000000000000, 0)

	q, r := dividend.DivMod(divisor)

	result := q.Mul(divisor).Add(r)
	c.Equal(dividend, result)
	c.True(r.LessThan(divisor))

	divisor2 := num128.UintFromComponents(0x123456789ABCDEF, 0x1000000000000000)
	q2, r2 := dividend.DivMod(divisor2)

	result2 := q2.Mul(divisor2).Add(r2)
	c.Equal(dividend, result2)
	c.True(r2.LessThan(divisor2))

	smallDividend := num128.UintFrom64(100)
	largeDivisor := num128.UintFromComponents(1, 0)
	q3, r3 := smallDividend.DivMod(largeDivisor)
	c.Equal(num128.Uint{}, q3)
	c.Equal(smallDividend, r3)

	q4, r4 := dividend.DivMod(dividend)
	c.Equal(num128.UintFrom64(1), q4)
	c.Equal(num128.Uint{}, r4)

	powerOf2 := num128.UintFromComponents(0x100000000000000, 0) // 2^56
	q5, r5 := dividend.DivMod(powerOf2)

	result5 := q5.Mul(powerOf2).Add(r5)
	c.Equal(dividend, result5)
	c.True(r5.LessThan(powerOf2))

	mod1 := dividend.Mod(divisor)
	c.Equal(r, mod1)

	mod2 := dividend.Mod(divisor2)
	c.Equal(r2, mod2)

	mod3 := smallDividend.Mod(largeDivisor)
	c.Equal(smallDividend, mod3)

	mod4 := dividend.Mod(dividend)
	c.Equal(num128.Uint{}, mod4)
}

func TestUintFormatAndScan(t *testing.T) {
	c := check.New(t)

	u := num128.UintFrom64(42)
	formatted := fmt.Sprintf("%d", u)
	c.Equal("42", formatted)

	formatted = fmt.Sprintf("%x", u)
	c.Equal("2a", formatted)

	formatted = fmt.Sprintf("%X", u)
	c.Equal("2A", formatted)

	bigU := num128.UintFromComponents(0x123456789ABCDEF0, 0xFEDCBA9876543210)
	formatted = fmt.Sprintf("%d", bigU)
	expected := bigU.String()
	c.Equal(expected, formatted)

	var scanned num128.Uint
	n, err := fmt.Sscanf("123", "%v", &scanned)
	c.NoError(err)
	c.Equal(1, n)
	c.Equal(num128.UintFrom64(123), scanned)

	var bigScanned num128.Uint
	n, err = fmt.Sscanf(maxUint128AsStr, "%v", &bigScanned)
	c.NoError(err)
	c.Equal(1, n)
	c.Equal(num128.MaxUint, bigScanned)

	n, err = fmt.Sscanf("10", "%x", &scanned)
	c.NoError(err)
	c.Equal(1, n)
	c.Equal(num128.UintFrom64(16), scanned)

	var first, second num128.Uint
	n, err = fmt.Sscanf("(12,34)", "(%v,%v)", &first, &second)
	c.NoError(err)
	c.Equal(2, n)
	c.Equal(num128.UintFrom64(12), first)
	c.Equal(num128.UintFrom64(34), second)

	boom := errors.New("boom")
	n, err = fmt.Fscan(io.MultiReader(strings.NewReader("12"), iotest.ErrReader(boom)), &scanned)
	c.True(errors.Is(err, boom), "n=%d, err=%v", n, err)

	c.Equal("{N:5 U:5}", fmt.Sprintf("%+v", struct {
		N int
		U num128.Uint
	}{5, num128.UintFrom64(5)}))
	c.Equal("+42", fmt.Sprintf("%+d", u))
	c.Equal("%!q(num128.Uint=42)", fmt.Sprintf("%q", u))
}

func TestUintTextMarshaling(t *testing.T) {
	c := check.New(t)

	u := num128.UintFrom64(12345)
	text, err := u.MarshalText()
	c.NoError(err)
	c.Equal("12345", string(text))

	var unmarshaled num128.Uint
	err = unmarshaled.UnmarshalText([]byte("12345"))
	c.NoError(err)
	c.Equal(u, unmarshaled)

	text, err = num128.MaxUint.MarshalText()
	c.NoError(err)
	c.Equal(maxUint128AsStr, string(text))

	err = unmarshaled.UnmarshalText([]byte(maxUint128AsStr))
	c.NoError(err)
	c.Equal(num128.MaxUint, unmarshaled)

	zero := num128.Uint{}
	text, err = zero.MarshalText()
	c.NoError(err)
	c.Equal("0", string(text))

	err = unmarshaled.UnmarshalText([]byte("0"))
	c.NoError(err)
	c.Equal(zero, unmarshaled)
}

func TestUintJSONNumberInterface(t *testing.T) {
	u := num128.UintFrom64(42)
	_, err := u.Float64()
	if err == nil {
		t.Error("Expected Float64() to return an error")
	}

	val, err := u.Int64()
	if err != nil {
		t.Errorf("Expected Int64() to succeed for small number, got error: %v", err)
	}
	if val != 42 {
		t.Errorf("Expected 42, got %d", val)
	}

	tooLarge := num128.UintFromComponents(1, 0)
	_, err = tooLarge.Int64()
	if err == nil {
		t.Error("Expected Int64() to return an error for too large number")
	}

	_, err = num128.MaxUint.Int64()
	if err == nil {
		t.Error("Expected Int64() to return an error for MaxUint")
	}
}
