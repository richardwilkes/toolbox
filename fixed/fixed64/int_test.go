// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package fixed64_test

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/fixed"
	"github.com/richardwilkes/toolbox/v2/fixed/fixed128"
	"github.com/richardwilkes/toolbox/v2/fixed/fixed64"
	"gopkg.in/yaml.v3"
)

func TestConversion(t *testing.T) {
	testConversion[fixed.D1](t)
	testConversion[fixed.D2](t)
	testConversion[fixed.D3](t)
	testConversion[fixed.D4](t)
	testConversion[fixed.D5](t)
	testConversion[fixed.D6](t)
}

//nolint:goconst // Not helpful
func testConversion[T fixed.Dx](t *testing.T) {
	c := check.New(t)
	c.Equal("0.1", fixed64.FromFloat[T](0.1).String())
	c.Equal("0.2", fixed64.FromFloat[T](0.2).String())
	c.Equal("0.3", fixed64.FromStringForced[T]("0.3").String())
	c.Equal("-0.1", fixed64.FromFloat[T](-0.1).String())
	c.Equal("-0.2", fixed64.FromFloat[T](-0.2).String())
	c.Equal("-0.3", fixed64.FromStringForced[T]("-0.3").String())
	threeFill := strings.Repeat("3", fixed64.MaxDecimalDigits[T]())
	c.Equal("0."+threeFill, fixed64.FromStringForced[T]("0.33333333").String())
	c.Equal("-0."+threeFill, fixed64.FromStringForced[T]("-0.33333333").String())
	sixFill := strings.Repeat("6", fixed64.MaxDecimalDigits[T]())
	c.Equal("0."+sixFill, fixed64.FromStringForced[T]("0.66666666").String())
	c.Equal("-0."+sixFill, fixed64.FromStringForced[T]("-0.66666666").String())
	c.Equal("1", fixed64.FromFloat[T](1.0000004).String())
	c.Equal("1", fixed64.FromFloat[T](1.00000049).String())
	c.Equal("1", fixed64.FromFloat[T](1.0000005).String())
	c.Equal("1", fixed64.FromFloat[T](1.0000009).String())
	c.Equal("-1", fixed64.FromFloat[T](-1.0000004).String())
	c.Equal("-1", fixed64.FromFloat[T](-1.00000049).String())
	c.Equal("-1", fixed64.FromFloat[T](-1.0000005).String())
	c.Equal("-1", fixed64.FromFloat[T](-1.0000009).String())
	zeroFill := strings.Repeat("0", fixed64.MaxDecimalDigits[T]()-1)
	c.Equal("0."+zeroFill+"4", fixed64.FromStringForced[T]("0."+zeroFill+"405").String())
	c.Equal("-0."+zeroFill+"4", fixed64.FromStringForced[T]("-0."+zeroFill+"405").String())

	v, err := fixed64.FromString[T]("33.0")
	c.NoError(err)
	c.Equal(v, fixed64.FromInteger[T](33))

	v, err = fixed64.FromString[T]("33.00000000000000000000")
	c.NoError(err)
	c.Equal(v, fixed64.FromInteger[T](33))

	// Small source types must not wrap when scaled by the multiplier
	c.Equal(fixed64.FromInteger[T](2), fixed64.FromInteger[T](int8(2)))
	c.Equal(fixed64.FromInteger[T](-2), fixed64.FromInteger[T](int8(-2)))

	// Values too large to scale saturate rather than wrapping
	c.Equal(fixed64.Maximum[T](), fixed64.FromInteger[T](int64(math.MaxInt64)))
	c.Equal(fixed64.Minimum[T](), fixed64.FromInteger[T](int64(math.MinInt64)))
	c.Equal(fixed64.Maximum[T](), fixed64.FromInteger[T](uint64(math.MaxUint64)))
}

// TestFromFloatRoundsToFloatPrecision verifies that FromFloat rounds the float to the decimal digits its type reliably
// holds before truncating, so representation and arithmetic noise is dropped: 0.29 is held as 0.28999999999999998,
// which would truncate to 0.28. Digits beyond the fixed-point precision are still truncated rather than rounded.
func TestFromFloatRoundsToFloatPrecision(t *testing.T) {
	c := check.New(t)
	c.Equal("0.29", fixed64.FromFloat[fixed.D2](0.29).String())
	c.Equal("0.57", fixed64.FromFloat[fixed.D2](0.57).String())
	c.Equal("0.58", fixed64.FromFloat[fixed.D2](0.58).String())
	c.Equal("-0.29", fixed64.FromFloat[fixed.D2](-0.29).String())
	c.Equal("-0.58", fixed64.FromFloat[fixed.D2](-0.58).String())
	c.Equal("0.12", fixed64.FromFloat[fixed.D2](0.125).String())
	c.Equal("970.81", fixed64.FromFloat[fixed.D2](970.8198558012697).String())
	c.Equal("0.29", fixed64.FromFloat[fixed.D2](float32(0.29)).String())
	// One ulp below the decimal, as float arithmetic such as 0.3-0.1 produces.
	c.Equal("0.2", fixed64.FromFloat[fixed.D2](math.Nextafter(0.2, 0)).String())
	c.Equal("0.8", fixed64.FromFloat[fixed.D2](math.Nextafter32(0.8, 0)).String())
}

// TestFromFloatMatchesFixed128 verifies that fixed64.FromFloat and fixed128.FromFloat agree across precisions and many
// ordinary float inputs.
func TestFromFloatMatchesFixed128(t *testing.T) {
	checkFromFloatMatchesFixed128[fixed.D1](t)
	checkFromFloatMatchesFixed128[fixed.D2](t)
	checkFromFloatMatchesFixed128[fixed.D3](t)
	checkFromFloatMatchesFixed128[fixed.D4](t)
	checkFromFloatMatchesFixed128[fixed.D6](t)
}

func checkFromFloatMatchesFixed128[T fixed.Dx](t *testing.T) {
	t.Helper()
	c := check.New(t)
	mult := float64(fixed64.Multiplier[T]())
	for i := -1000; i <= 1000; i++ {
		// i units of the smallest representable step are terminating decimals whose float64 value often lands just
		// below an integer after scaling (e.g. 0.29), which is exactly where truncation diverged from rounding.
		v := float64(i) / mult
		c.Equal(fixed128.FromFloat[T](v).String(), fixed64.FromFloat[T](v).String(), "value %v", v)
	}
}

// TestMulDivSaturate verifies that Mul and Div saturate to Maximum/Minimum when the result overflows the int64 storage,
// rather than wrapping to a garbage value, matching the saturation behavior of Floor/Ceil/Round.
func TestMulDivSaturate(t *testing.T) {
	c := check.New(t)
	maximum := fixed64.Maximum[fixed.D2]()
	minimum := fixed64.Minimum[fixed.D2]()
	two := fixed64.FromInteger[fixed.D2](2)
	negTwo := fixed64.FromInteger[fixed.D2](-2)
	half := fixed64.FromStringForced[fixed.D2]("0.5")
	negHalf := fixed64.FromStringForced[fixed.D2]("-0.5")

	// Mul overflow saturates to the correct extreme based on sign.
	c.Equal(maximum, maximum.Mul(two))
	c.Equal(minimum, minimum.Mul(two))
	c.Equal(minimum, maximum.Mul(negTwo))
	c.Equal(maximum, minimum.Mul(negTwo))

	// Div by a magnitude < 1 magnifies and can overflow; it must saturate too.
	c.Equal(maximum, maximum.Div(half))
	c.Equal(minimum, minimum.Div(half))
	c.Equal(minimum, maximum.Div(negHalf))
	c.Equal(maximum, fixed64.FromStringForced[fixed.D2]("90000000000000000").Div(half))

	// A multiply whose int64 intermediate overflows but whose final result still fits must compute correctly, not
	// saturate (this exercises the 128-bit path without overflow).
	c.Equal("10000000000000000",
		fixed64.FromInteger[fixed.D2](100000000).Mul(fixed64.FromInteger[fixed.D2](100000000)).String())
	// With a fractional operand, the product must be divided by the multiplier only after multiplying.
	c.Equal("913113831648623",
		fixed64.FromInteger[fixed.D4](830103483316930).Mul(fixed64.FromStringForced[fixed.D4]("1.1")).String())
}

func TestAddSub(t *testing.T) {
	testAddSub[fixed.D1](t)
	testAddSub[fixed.D2](t)
	testAddSub[fixed.D3](t)
	testAddSub[fixed.D4](t)
	testAddSub[fixed.D5](t)
	testAddSub[fixed.D6](t)
}

func testAddSub[T fixed.Dx](t *testing.T) {
	oneThird := fixed64.FromStringForced[T]("0.333333")
	negTwoThirds := fixed64.FromStringForced[T]("-0.666666")
	one := fixed64.FromInteger[T](1)
	oneAndTwoThirds := fixed64.FromStringForced[T]("1.666666")
	nineThousandSix := fixed64.FromInteger[T](9006)
	two := fixed64.FromInteger[T](2)
	c := check.New(t)
	c.Equal("0."+strings.Repeat("9", fixed64.MaxDecimalDigits[T]()), (oneThird + oneThird + oneThird).String())
	c.Equal("0."+strings.Repeat("6", fixed64.MaxDecimalDigits[T]()-1)+"7", (one - oneThird).String())
	c.Equal("-1."+strings.Repeat("6", fixed64.MaxDecimalDigits[T]()), (negTwoThirds - one).String())
	c.Equal("0", (negTwoThirds - one + oneAndTwoThirds).String())
	c.Equal(fixed64.FromInteger[T](10240), fixed64.FromInteger[T](1234)+nineThousandSix)
	c.Equal("10240", (fixed64.FromInteger[T](1234) + nineThousandSix).String())
	c.Equal("-1.5", (fixed64.FromFloat[T](0.5) - two).String())
	ninetyPointZeroSix := fixed64.FromStringForced[T]("90.06")
	twelvePointThirtyFour := fixed64.FromStringForced[T]("12.34")
	var answer string
	if fixed64.MaxDecimalDigits[T]() > 1 {
		answer = "102.4"
	} else {
		answer = "102.3"
	}
	c.Equal(fixed64.FromStringForced[T](answer), twelvePointThirtyFour+ninetyPointZeroSix)
	c.Equal(answer, (twelvePointThirtyFour + ninetyPointZeroSix).String())
}

func TestMulDiv(t *testing.T) {
	testMulDiv[fixed.D1](t)
	testMulDiv[fixed.D2](t)
	testMulDiv[fixed.D3](t)
	testMulDiv[fixed.D4](t)
	testMulDiv[fixed.D5](t)
	testMulDiv[fixed.D6](t)
}

func testMulDiv[T fixed.Dx](t *testing.T) {
	pointThree := fixed64.FromStringForced[T]("0.3")
	negativePointThree := fixed64.FromStringForced[T]("-0.3")
	threeFill := strings.Repeat("3", fixed64.MaxDecimalDigits[T]())
	c := check.New(t)
	c.Equal("0."+threeFill, fixed64.FromInteger[T](1).Div(fixed64.FromInteger[T](3)).String())
	c.Equal("-0."+threeFill, fixed64.FromInteger[T](1).Div(fixed64.FromInteger[T](-3)).String())
	c.Equal("0.1", pointThree.Div(fixed64.FromInteger[T](3)).String())
	c.Equal("0.9", pointThree.Mul(fixed64.FromInteger[T](3)).String())
	c.Equal("-0.9", negativePointThree.Mul(fixed64.FromInteger[T](3)).String())
	c.Equal(fixed64.Int[T](1), fixed64.Int[T](1).Mul(fixed64.FromInteger[T](1)))
	c.Panics(func() { fixed64.Int[T](0).Div(0) })
}

func TestMod(t *testing.T) {
	testMod[fixed.D1](t)
	testMod[fixed.D2](t)
	testMod[fixed.D3](t)
	testMod[fixed.D4](t)
	testMod[fixed.D5](t)
	testMod[fixed.D6](t)
}

func testMod[T fixed.Dx](t *testing.T) {
	c := check.New(t)
	c.Equal(fixed64.FromInteger[T](1), fixed64.FromInteger[T](3).Mod(fixed64.FromInteger[T](2)))
	c.Equal(fixed64.FromStringForced[T]("0.3"), fixed64.FromStringForced[T]("9.3").Mod(fixed64.FromInteger[T](3)))
	c.Equal(fixed64.FromStringForced[T]("0.1"), fixed64.FromStringForced[T]("3.1").Mod(fixed64.FromStringForced[T]("0.2")))
	// The quotient, 1e12 divided by the smallest step, does not fit the type.
	c.Equal(fixed64.Int[T](0), fixed64.FromInteger[T](1000000000000).Mod(fixed64.Int[T](1)))
}

func TestFloor(t *testing.T) {
	testFloor[fixed.D1](t)
	testFloor[fixed.D2](t)
	testFloor[fixed.D3](t)
	testFloor[fixed.D4](t)
	testFloor[fixed.D5](t)
	testFloor[fixed.D6](t)
}

func testFloor[T fixed.Dx](t *testing.T) {
	c := check.New(t)
	c.Equal(fixed64.FromInteger[T](0), fixed64.FromStringForced[T]("0.3333").Floor())
	c.Equal(fixed64.FromInteger[T](2), fixed64.FromStringForced[T]("2.6789").Floor())
	c.Equal(fixed64.FromInteger[T](3), fixed64.FromInteger[T](3).Floor())
	c.Equal(fixed64.FromInteger[T](-1), fixed64.FromStringForced[T]("-0.3333").Floor())
	c.Equal(fixed64.FromInteger[T](-3), fixed64.FromStringForced[T]("-2.6789").Floor())
	c.Equal(fixed64.FromInteger[T](-3), fixed64.FromInteger[T](-3).Floor())
}

func TestTrunc(t *testing.T) {
	testTrunc[fixed.D1](t)
	testTrunc[fixed.D2](t)
	testTrunc[fixed.D3](t)
	testTrunc[fixed.D4](t)
	testTrunc[fixed.D5](t)
	testTrunc[fixed.D6](t)
}

func testTrunc[T fixed.Dx](t *testing.T) {
	c := check.New(t)
	c.Equal(fixed64.FromInteger[T](0), fixed64.FromStringForced[T]("0.3333").Trunc())
	c.Equal(fixed64.FromInteger[T](2), fixed64.FromStringForced[T]("2.6789").Trunc())
	c.Equal(fixed64.FromInteger[T](3), fixed64.FromInteger[T](3).Trunc())
	c.Equal(fixed64.FromInteger[T](0), fixed64.FromStringForced[T]("-0.3333").Trunc())
	c.Equal(fixed64.FromInteger[T](-2), fixed64.FromStringForced[T]("-2.6789").Trunc())
	c.Equal(fixed64.FromInteger[T](-3), fixed64.FromInteger[T](-3).Trunc())
}

func TestCeil(t *testing.T) {
	testCeil[fixed.D1](t)
	testCeil[fixed.D2](t)
	testCeil[fixed.D3](t)
	testCeil[fixed.D4](t)
	testCeil[fixed.D5](t)
	testCeil[fixed.D6](t)
}

func testCeil[T fixed.Dx](t *testing.T) {
	c := check.New(t)
	c.Equal(fixed64.FromInteger[T](1), fixed64.FromStringForced[T]("0.3333").Ceil())
	c.Equal(fixed64.FromInteger[T](3), fixed64.FromStringForced[T]("2.6789").Ceil())
	c.Equal(fixed64.FromInteger[T](3), fixed64.FromInteger[T](3).Ceil())
	c.Equal(fixed64.FromInteger[T](0), fixed64.FromStringForced[T]("-0.3333").Ceil())
	c.Equal(fixed64.FromInteger[T](-2), fixed64.FromStringForced[T]("-2.6789").Ceil())
	c.Equal(fixed64.FromInteger[T](-3), fixed64.FromInteger[T](-3).Ceil())
	c.Equal(fixed64.FromInteger[T](0), fixed64.FromInteger[T](0).Ceil())
	c.Equal(fixed64.FromInteger[T](0), fixed64.FromStringForced[T]("-0.0").Ceil())
}

func TestRound(t *testing.T) {
	testRound[fixed.D1](t)
	testRound[fixed.D2](t)
	testRound[fixed.D3](t)
	testRound[fixed.D4](t)
	testRound[fixed.D5](t)
	testRound[fixed.D6](t)
}

func testRound[T fixed.Dx](t *testing.T) {
	c := check.New(t)
	c.Equal(fixed64.FromInteger[T](0), fixed64.FromStringForced[T]("0.3333").Round())
	c.Equal(fixed64.FromInteger[T](3), fixed64.FromStringForced[T]("2.6789").Round())
	c.Equal(fixed64.FromInteger[T](3), fixed64.FromInteger[T](3).Round())
	c.Equal(fixed64.FromInteger[T](0), fixed64.FromStringForced[T]("-0.3333").Round())
	c.Equal(fixed64.FromInteger[T](-3), fixed64.FromStringForced[T]("-2.6789").Round())
	c.Equal(fixed64.FromInteger[T](-3), fixed64.FromInteger[T](-3).Round())
	c.Equal(fixed64.FromInteger[T](1), fixed64.FromStringForced[T]("0.5").Round())
	c.Equal(fixed64.FromInteger[T](-1), fixed64.FromStringForced[T]("-0.5").Round())
	c.Equal(fixed64.FromInteger[T](3), fixed64.FromStringForced[T]("2.5").Round())
	c.Equal(fixed64.FromInteger[T](-3), fixed64.FromStringForced[T]("-2.5").Round())
}

func TestAbs(t *testing.T) {
	testAbs[fixed.D1](t)
	testAbs[fixed.D2](t)
	testAbs[fixed.D3](t)
	testAbs[fixed.D4](t)
	testAbs[fixed.D5](t)
	testAbs[fixed.D6](t)
}

func testAbs[T fixed.Dx](t *testing.T) {
	c := check.New(t)
	c.Equal(fixed64.FromStringForced[T]("0.3333"), fixed64.FromStringForced[T]("0.3333").Abs())
	c.Equal(fixed64.FromStringForced[T]("2.6789"), fixed64.FromStringForced[T]("2.6789").Abs())
	c.Equal(fixed64.FromInteger[T](3), fixed64.FromInteger[T](3).Abs())
	c.Equal(fixed64.FromStringForced[T]("0.3333"), fixed64.FromStringForced[T]("-0.3333").Abs())
	c.Equal(fixed64.FromStringForced[T]("2.6789"), fixed64.FromStringForced[T]("-2.6789").Abs())
	c.Equal(fixed64.FromInteger[T](3), fixed64.FromInteger[T](-3).Abs())
	c.Equal(fixed64.Maximum[T](), fixed64.Minimum[T]().Abs())
}

func TestComma(t *testing.T) {
	c := check.New(t)
	c.Equal("0.12", fixed64.FromStringForced[fixed.D2]("0.12").Comma())
	c.Equal("1,234,567,890.12", fixed64.FromStringForced[fixed.D2]("1234567890.12").Comma())
	c.Equal("91,234,567,890.12", fixed64.FromStringForced[fixed.D2]("91234567890.12").Comma())
	c.Equal("891,234,567,890.12", fixed64.FromStringForced[fixed.D2]("891234567890.12").Comma())
}

func TestJSON(t *testing.T) {
	testJSON[fixed.D1](t)
	testJSON[fixed.D2](t)
	testJSON[fixed.D3](t)
	testJSON[fixed.D4](t)
	testJSON[fixed.D5](t)
	testJSON[fixed.D6](t)
}

func testJSON[T fixed.Dx](t *testing.T) {
	for i := -25000; i < 25001; i += 13 {
		testJSONActual(t, fixed64.FromInteger[T](i))
	}
	testJSONActual(t, fixed64.Maximum[T]())
	testJSONActual(t, fixed64.Minimum[T]())

	// A null leaves the existing value in place.
	c := check.New(t)
	e := embedded[T]{Field: fixed64.FromInteger[T](3)}
	c.NoError(json.Unmarshal([]byte(`{"Field":null}`), &e))
	c.Equal(fixed64.FromInteger[T](3), e.Field)
}

type embedded[T fixed.Dx] struct {
	Field fixed64.Int[T]
}

func testJSONActual[T fixed.Dx](t *testing.T, v fixed64.Int[T]) {
	c := check.New(t)
	c.Helper()
	e1 := embedded[T]{Field: v}
	data, err := json.Marshal(&e1)
	c.NoError(err)
	var e2 embedded[T]
	err = json.Unmarshal(data, &e2)
	c.NoError(err)
	c.Equal(e1, e2)
}

func TestYAML(t *testing.T) {
	testYAML[fixed.D1](t)
	testYAML[fixed.D2](t)
	testYAML[fixed.D3](t)
	testYAML[fixed.D4](t)
	testYAML[fixed.D5](t)
	testYAML[fixed.D6](t)
}

func testYAML[T fixed.Dx](t *testing.T) {
	for i := -25000; i < 25001; i += 13 {
		testYAMLActual(t, fixed64.FromInteger[T](i))
	}
	testYAMLActual(t, fixed64.Maximum[T]())
	testYAMLActual(t, fixed64.Minimum[T]())
}

func testYAMLActual[T fixed.Dx](t *testing.T, v fixed64.Int[T]) {
	c := check.New(t)
	c.Helper()
	e1 := embedded[T]{Field: v}
	data, err := yaml.Marshal(&e1)
	c.NoError(err)
	var e2 embedded[T]
	err = yaml.Unmarshal(data, &e2)
	c.NoError(err)
	c.Equal(e1, e2)
}

func TestMinMax(t *testing.T) {
	testMinMax[fixed.D1](t)
	testMinMax[fixed.D2](t)
	testMinMax[fixed.D3](t)
	testMinMax[fixed.D4](t)
	testMinMax[fixed.D5](t)
	testMinMax[fixed.D6](t)
}

func testMinMax[T fixed.Dx](t *testing.T) {
	c := check.New(t)

	a := fixed64.FromInteger[T](5)
	b := fixed64.FromInteger[T](10)
	negativeA := fixed64.FromInteger[T](-5)

	c.Equal(a, a.Min(b))
	c.Equal(a, b.Min(a))
	c.Equal(negativeA, negativeA.Min(a))
	c.Equal(a, a.Min(a))

	c.Equal(b, a.Max(b))
	c.Equal(b, b.Max(a))
	c.Equal(a, negativeA.Max(a))
	c.Equal(a, a.Max(a))
}

func TestIncDec(t *testing.T) {
	testIncDec[fixed.D1](t)
	testIncDec[fixed.D2](t)
	testIncDec[fixed.D3](t)
	testIncDec[fixed.D4](t)
	testIncDec[fixed.D5](t)
	testIncDec[fixed.D6](t)
}

func testIncDec[T fixed.Dx](t *testing.T) {
	c := check.New(t)

	zero := fixed64.FromInteger[T](0)
	one := fixed64.FromInteger[T](1)
	negativeOne := fixed64.FromInteger[T](-1)

	c.Equal(one, zero.Inc())
	c.Equal(fixed64.FromInteger[T](2), one.Inc())
	c.Equal(zero, negativeOne.Inc())

	c.Equal(negativeOne, zero.Dec())
	c.Equal(zero, one.Dec())
	c.Equal(fixed64.FromInteger[T](-2), negativeOne.Dec())
}

func TestAs(t *testing.T) {
	testAs[fixed.D1](t)
	testAs[fixed.D2](t)
	testAs[fixed.D3](t)
	testAs[fixed.D4](t)
	testAs[fixed.D5](t)
	testAs[fixed.D6](t)

	// Above 2^53 the raw value is not exact as a float64, so converting it before dividing rounds twice.
	c := check.New(t)
	c.Equal(2.8013686100850827, fixed64.FromStringForced[fixed.D16]("2.8013686100850827").AsFloat[float64]())

	// The float64 nearest each of these lies halfway between two float32 values, so converting that float64 rounds a
	// second time, to the even neighbor rather than the nearer one.
	c.Equal(float32(17.4275), fixed64.FromStringForced[fixed.D14]("17.42750072479248").AsFloat[float32]())
	c.Equal(float32(1.3463165e13), fixed64.FromStringForced[fixed.D4]("13463165861887.9998").AsFloat[float32]())
}

func testAs[T fixed.Dx](t *testing.T) {
	c := check.New(t)

	intVal := fixed64.FromInteger[T](42)
	c.Equal(int(42), intVal.AsInteger[int]())
	c.Equal(int8(42), intVal.AsInteger[int8]())
	c.Equal(int16(42), intVal.AsInteger[int16]())
	c.Equal(int32(42), intVal.AsInteger[int32]())
	c.Equal(int64(42), intVal.AsInteger[int64]())
	c.Equal(uint(42), intVal.AsInteger[uint]())
	c.Equal(uint8(42), intVal.AsInteger[uint8]())
	c.Equal(uint16(42), intVal.AsInteger[uint16]())
	c.Equal(uint32(42), intVal.AsInteger[uint32]())
	c.Equal(uint64(42), intVal.AsInteger[uint64]())

	floatVal := fixed64.FromStringForced[T]("3.1")
	f32Result := floatVal.AsFloat[float32]()
	f64Result := floatVal.AsFloat[float64]()
	c.True(f32Result > 3.0 && f32Result < 3.2)
	c.True(f64Result > 3.0 && f64Result < 3.2)

	negVal := fixed64.FromInteger[T](-10)
	c.Equal(int(-10), negVal.AsInteger[int]())
	c.Equal(float64(-10.0), negVal.AsFloat[float64]())
}

func TestCheckedAs(t *testing.T) {
	testCheckedAs[fixed.D1](t)
	testCheckedAs[fixed.D2](t)
	testCheckedAs[fixed.D3](t)
	testCheckedAs[fixed.D4](t)
	testCheckedAs[fixed.D5](t)
	testCheckedAs[fixed.D6](t)
}

func testCheckedAs[T fixed.Dx](t *testing.T) {
	c := check.New(t)

	intVal := fixed64.FromInteger[T](42)
	result, err := intVal.AsIntegerChecked[int]()
	c.NoError(err)
	c.Equal(int(42), result)

	floatResult, err := intVal.AsFloatChecked[float64]()
	c.NoError(err)
	c.Equal(float64(42.0), floatResult)

	fracVal := fixed64.FromStringForced[T]("42.5")
	_, err = fracVal.AsIntegerChecked[int]()
	c.HasError(err)

	floatResult, err = fracVal.AsFloatChecked[float64]()
	c.NoError(err)
	c.True(floatResult > 42.4 && floatResult < 42.6)

	// Values whose shortest float representation uses an exponent should still convert
	million := fixed64.FromInteger[T](1000000)
	floatResult, err = million.AsFloatChecked[float64]()
	c.NoError(err)
	c.Equal(float64(1000000), floatResult)

	// 2^24+1 is the smallest positive integer a float32 cannot represent exactly.
	_, err = fixed64.FromInteger[T](16777217).AsFloatChecked[float32]()
	c.HasError(err)

	// 2^27 is exact in a float32, though its shortest decimal form is 134217730.
	f32Result, err := fixed64.FromInteger[T](134217728).AsFloatChecked[float32]()
	c.NoError(err)
	c.Equal(float32(134217728), f32Result)

	// 0.1 has no exact binary representation.
	_, err = fixed64.FromStringForced[T]("0.1").AsFloatChecked[float64]()
	c.HasError(err)

	smallResult, err := fixed64.FromInteger[T](100).AsIntegerChecked[int8]()
	c.NoError(err)
	c.Equal(int8(100), smallResult)

	_, err = fixed64.FromInteger[T](200).AsIntegerChecked[int8]()
	c.HasError(err)

	_, err = fixed64.FromInteger[T](-5).AsIntegerChecked[uint]()
	c.HasError(err)
}

func TestStringWithSign(t *testing.T) {
	testStringWithSign[fixed.D1](t)
	testStringWithSign[fixed.D2](t)
	testStringWithSign[fixed.D3](t)
	testStringWithSign[fixed.D4](t)
	testStringWithSign[fixed.D5](t)
	testStringWithSign[fixed.D6](t)
}

func testStringWithSign[T fixed.Dx](t *testing.T) {
	c := check.New(t)

	positive := fixed64.FromInteger[T](42)
	negative := fixed64.FromInteger[T](-42)
	zero := fixed64.FromInteger[T](0)

	c.Equal("+42", positive.StringWithSign())
	c.Equal("-42", negative.StringWithSign())
	c.Equal("+0", zero.StringWithSign())

	positiveFrac := fixed64.FromStringForced[T]("3.1")
	negativeFrac := fixed64.FromStringForced[T]("-3.1")

	c.Equal("+3.1", positiveFrac.StringWithSign())
	c.Equal("-3.1", negativeFrac.StringWithSign())
}

func TestCommaWithSign(t *testing.T) {
	testCommaWithSign[fixed.D1](t)
	testCommaWithSign[fixed.D2](t)
	testCommaWithSign[fixed.D3](t)
	testCommaWithSign[fixed.D4](t)
	testCommaWithSign[fixed.D5](t)
	testCommaWithSign[fixed.D6](t)
}

func testCommaWithSign[T fixed.Dx](t *testing.T) {
	c := check.New(t)

	large := fixed64.FromStringForced[T]("1234567.8")
	largenegative := fixed64.FromStringForced[T]("-1234567.8")
	zero := fixed64.FromInteger[T](0)

	c.Equal("+1,234,567.8", large.CommaWithSign())
	c.Equal("-1,234,567.8", largenegative.CommaWithSign())
	c.Equal("+0", zero.CommaWithSign())
}

func TestMarshalText(t *testing.T) {
	testMarshalText[fixed.D1](t)
	testMarshalText[fixed.D2](t)
	testMarshalText[fixed.D3](t)
	testMarshalText[fixed.D4](t)
	testMarshalText[fixed.D5](t)
	testMarshalText[fixed.D6](t)
}

func testMarshalText[T fixed.Dx](t *testing.T) {
	c := check.New(t)

	val := fixed64.FromStringForced[T]("123.4")

	data, err := val.MarshalText()
	c.NoError(err)
	c.Equal("123.4", string(data))

	var unmarshaled fixed64.Int[T]
	err = unmarshaled.UnmarshalText(data)
	c.NoError(err)
	c.Equal(val, unmarshaled)

	err = unmarshaled.UnmarshalText([]byte(`"123.4"`))
	c.NoError(err)
	c.Equal(val, unmarshaled)
}

func TestUnmarshalErrors(t *testing.T) {
	testUnmarshalErrors[fixed.D1](t)
	testUnmarshalErrors[fixed.D2](t)
	testUnmarshalErrors[fixed.D3](t)
	testUnmarshalErrors[fixed.D4](t)
	testUnmarshalErrors[fixed.D5](t)
	testUnmarshalErrors[fixed.D6](t)
}

func testUnmarshalErrors[T fixed.Dx](t *testing.T) {
	c := check.New(t)

	var val fixed64.Int[T]

	err := val.UnmarshalJSON([]byte("invalid"))
	c.HasError(err)

	err = val.UnmarshalText([]byte("invalid"))
	c.HasError(err)

	err = val.UnmarshalYAML(func(any) error {
		return fmt.Errorf("test error")
	})
	c.HasError(err)
}

func TestFromStringEdgeCases(t *testing.T) {
	testFromStringEdgeCases[fixed.D1](t)
	testFromStringEdgeCases[fixed.D2](t)
	testFromStringEdgeCases[fixed.D3](t)
	testFromStringEdgeCases[fixed.D4](t)
	testFromStringEdgeCases[fixed.D5](t)
	testFromStringEdgeCases[fixed.D6](t)
}

func testFromStringEdgeCases[T fixed.Dx](t *testing.T) {
	c := check.New(t)

	_, err := fixed64.FromString[T]("")
	c.HasError(err)

	val, err := fixed64.FromString[T]("1,234.5")
	c.NoError(err)
	c.Equal("1234.5", val.String())

	val, err = fixed64.FromString[T]("1.23e2")
	c.NoError(err)
	c.Equal("123", val.String())

	val, err = fixed64.FromString[T]("-1.23E2")
	c.NoError(err)
	c.Equal("-123", val.String())

	_, err = fixed64.FromString[T]("1.23ez")
	c.HasError(err)

	_, err = fixed64.FromString[T]("abc.123")
	c.HasError(err)

	_, err = fixed64.FromString[T]("123.abc")
	c.HasError(err)

	// Junk past the type's precision is still rejected.
	_, err = fixed64.FromString[T]("1.23abc")
	c.HasError(err)

	// Errors quote the caller's input.
	_, err = fixed64.FromString[T]("12.x3")
	c.HasError(err)
	c.Contains(err.Error(), "12.x3")
	_, err = fixed64.FromString[T]("-abc")
	c.HasError(err)
	c.Contains(err.Error(), "-abc")

	val, err = fixed64.FromString[T]("-0")
	c.NoError(err)
	c.Equal("0", val.String())

	val, err = fixed64.FromString[T]("-0.000")
	c.NoError(err)
	c.Equal("0", val.String())

	val, err = fixed64.FromString[T](".5")
	c.NoError(err)
	c.Equal("0.5", val.String())

	val, err = fixed64.FromString[T]("-.5")
	c.NoError(err)
	c.Equal("-0.5", val.String())

	val, err = fixed64.FromString[T]("0.123456789012345678901234567890")
	c.NoError(err)
	// Just verify it doesn't panic and produces a reasonable result
	c.NotEqual("", val.String())
	c.HasPrefix(val.String(), "0.1")

	// Integers that overflow once scaled by the multiplier
	_, err = fixed64.FromString[T]("9223372036854775807")
	c.HasError(err)
	_, err = fixed64.FromString[T]("-9223372036854775807")
	c.HasError(err)

	// The extremes round-trip
	val, err = fixed64.FromString[T](fixed64.Maximum[T]().String())
	c.NoError(err)
	c.Equal(fixed64.Maximum[T](), val)
	val, err = fixed64.FromString[T](fixed64.Minimum[T]().String())
	c.NoError(err)
	c.Equal(fixed64.Minimum[T](), val)
}

func TestFloorCeilRoundExtremes(t *testing.T) {
	testFloorCeilRoundExtremes[fixed.D1](t)
	testFloorCeilRoundExtremes[fixed.D2](t)
	testFloorCeilRoundExtremes[fixed.D3](t)
	testFloorCeilRoundExtremes[fixed.D4](t)
	testFloorCeilRoundExtremes[fixed.D5](t)
	testFloorCeilRoundExtremes[fixed.D6](t)
}

func testFloorCeilRoundExtremes[T fixed.Dx](t *testing.T) {
	c := check.New(t)
	zero := fixed64.FromInteger[T](0)
	// The whole-number floor of Minimum() and ceiling of Maximum() are not representable, so these saturate rather than
	// overflowing into a wrapped-around value.
	c.Equal(fixed64.Minimum[T](), fixed64.Minimum[T]().Floor())
	c.Equal(fixed64.Maximum[T](), fixed64.Maximum[T]().Ceil())
	// The extreme that already rounds toward zero stays representable.
	c.True(fixed64.Minimum[T]().Ceil() > fixed64.Minimum[T]())
	c.True(fixed64.Maximum[T]().Floor() < fixed64.Maximum[T]())
	// Whether Round() of an extreme saturates depends on the precision's fractional bits, but it must never wrap around
	// to the opposite sign or out of range.
	c.True(fixed64.Minimum[T]().Round() < zero)
	c.True(fixed64.Minimum[T]().Round() >= fixed64.Minimum[T]())
	c.True(fixed64.Maximum[T]().Round() > zero)
	c.True(fixed64.Maximum[T]().Round() <= fixed64.Maximum[T]())
}

// TestOutOfRangeSaturates verifies that a value too large for the type to hold converts to Maximum/Minimum rather than
// to 0.
func TestOutOfRangeSaturates(t *testing.T) {
	testOutOfRangeSaturates[fixed.D1](t)
	testOutOfRangeSaturates[fixed.D2](t)
	testOutOfRangeSaturates[fixed.D3](t)
	testOutOfRangeSaturates[fixed.D4](t)
	testOutOfRangeSaturates[fixed.D5](t)
	testOutOfRangeSaturates[fixed.D6](t)
}

func testOutOfRangeSaturates[T fixed.Dx](t *testing.T) {
	c := check.New(t)
	maximum := fixed64.Maximum[T]()
	minimum := fixed64.Minimum[T]()

	// The float just past the top of the range, and one far beyond it, both saturate.
	beyond := maximum.AsFloat[float64]() * 1.1
	c.Equal(maximum, fixed64.FromFloat[T](beyond))
	c.Equal(minimum, fixed64.FromFloat[T](-beyond))
	c.Equal(maximum, fixed64.FromFloat[T](math.MaxFloat64))
	c.Equal(minimum, fixed64.FromFloat[T](-math.MaxFloat64))

	// Infinities saturate to the matching extreme rather than becoming 0.
	c.Equal(maximum, fixed64.FromFloat[T](math.Inf(1)))
	c.Equal(minimum, fixed64.FromFloat[T](math.Inf(-1)))

	// NaN has no meaningful extreme to saturate toward, so it becomes 0. It must not panic: big.Float.SetFloat64,
	// which the conversion routes through, panics on a NaN.
	c.NotPanics(func() { c.Equal(fixed64.Int[T](0), fixed64.FromFloat[T](math.NaN())) })

	// A value that fits is unaffected by any of the above.
	c.Equal(fixed64.FromInteger[T](3), fixed64.FromFloat[T](3.0))
}

// TestFromStringOutOfRangeReportsAndSaturates verifies that FromString reports an out-of-range value while still
// handing back the saturated bound, so that FromStringForced — which discards the error — is left with the nearest
// representable value instead of 0. It also covers the exponent path.
func TestFromStringOutOfRangeReportsAndSaturates(t *testing.T) {
	c := check.New(t)
	maximum := fixed64.Maximum[fixed.D4]()
	minimum := fixed64.Minimum[fixed.D4]()

	for _, tc := range []struct {
		str  string
		want fixed64.Int[fixed.D4]
	}{
		{str: "1e300", want: maximum},                  // exponent form, beyond the range
		{str: "-1e300", want: minimum},                 //
		{str: "1e400", want: maximum},                  // beyond float64 itself, so ParseFloat reports a range error
		{str: "-1e400", want: minimum},                 //
		{str: "1000000000000000", want: maximum},       // plain decimal, overflows once scaled
		{str: "-1000000000000000", want: minimum},      //
		{str: "999999999999999999999", want: maximum},  // too large for even a uint64
		{str: "-999999999999999999999", want: minimum}, //
		{str: "1000000000000000.5", want: maximum},     // overflows via the fractional path
		{str: "-1000000000000000.5", want: minimum},    //
		{str: "1e99999999999999999999", want: maximum}, // exponent too large for an int64
	} {
		v, err := fixed64.FromString[fixed.D4](tc.str)
		c.HasError(err, "%q should be reported as out of range", tc.str)
		c.Equal(tc.want, v, "%q", tc.str)
		c.Equal(tc.want, fixed64.FromStringForced[fixed.D4](tc.str), "%q forced", tc.str)
	}

	// A malformed string is a different failure: there is no nearest value, so it stays 0.
	for _, str := range []string{"abc", "1.2.3", "", "1e99999999999999999999x", "-", "+", ".", "-.", ","} {
		v, err := fixed64.FromString[fixed.D4](str)
		c.HasError(err, "%q should be rejected", str)
		c.Equal(fixed64.Int[fixed.D4](0), v, "%q", str)
		c.Equal(fixed64.Int[fixed.D4](0), fixed64.FromStringForced[fixed.D4](str), "%q forced", str)
	}

	// Values within range are unaffected, including the exponent form and the extremes themselves.
	for _, tc := range []struct {
		str  string
		want fixed64.Int[fixed.D4]
	}{
		{str: "1e5", want: fixed64.FromInteger[fixed.D4](100000)},
		{str: "-1.5e2", want: fixed64.FromStringForced[fixed.D4]("-150")},
		// The exponent form is parsed exactly and truncated, as the plain form is.
		{str: "0.1299999e0", want: fixed64.FromStringForced[fixed.D4]("0.1299")},
		{str: "123456789012345.6789e0", want: fixed64.FromStringForced[fixed.D4]("123456789012345.6789")},
		{str: "0.001e1", want: fixed64.FromStringForced[fixed.D4]("0.01")},
		{str: "1e-99999999999999999999", want: 0},
		{str: maximum.String(), want: maximum},
		{str: minimum.String(), want: minimum},
	} {
		v, err := fixed64.FromString[fixed.D4](tc.str)
		c.NoError(err, "%q", tc.str)
		c.Equal(tc.want, v, "%q", tc.str)
	}
}
