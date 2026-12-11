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
	"strings"
	"testing"

	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/fixed"
	"github.com/richardwilkes/toolbox/v3/fixed/fixed64"
)

func TestFraction(t *testing.T) {
	c := check.New(t)
	c.Equal(fixed64.FromStringForced[fixed.D4]("0.3333"), fixed64.NewFraction[fixed.D4]("1/3").Value())
	c.Equal(fixed64.FromStringForced[fixed.D4]("0.3333"), fixed64.NewFraction[fixed.D4]("1 / 3").Value())
	c.Equal(fixed64.FromStringForced[fixed.D4]("0.3333"), fixed64.NewFraction[fixed.D4]("-1/-3").Value())
	c.Equal(fixed64.FromInteger[fixed.D4](0), fixed64.NewFraction[fixed.D4]("5/0").Value())
	c.Equal(fixed64.FromInteger[fixed.D4](5), fixed64.NewFraction[fixed.D4]("5/1").Value())
	c.Equal(fixed64.FromInteger[fixed.D4](-5), fixed64.NewFraction[fixed.D4]("-5/1").Value())
	c.Equal(fixed64.FromInteger[fixed.D4](-5), fixed64.NewFraction[fixed.D4]("5/-1").Value())

	// A malformed part becomes 0, which only NewFractionChecked reports.
	c.Equal(fixed64.FromInteger[fixed.D4](0), fixed64.NewFraction[fixed.D4]("1 1/2").Value())
	_, err := fixed64.NewFractionChecked[fixed.D4]("1 1/2")
	c.HasError(err)
	_, err = fixed64.NewFractionChecked[fixed.D4]("1/x")
	c.HasError(err)
	f, err := fixed64.NewFractionChecked[fixed.D4]("-1/-3")
	c.NoError(err)
	c.Equal(fixed64.NewFraction[fixed.D4]("-1/-3"), f)
}

func TestFractionFunctions(t *testing.T) {
	testFractionFunctions[fixed.D1](t)
	testFractionFunctions[fixed.D2](t)
	testFractionFunctions[fixed.D3](t)
	testFractionFunctions[fixed.D4](t)
	testFractionFunctions[fixed.D5](t)
	testFractionFunctions[fixed.D6](t)
}

func testFractionFunctions[T fixed.Dx](t *testing.T) {
	c := check.New(t)

	frac := fixed64.NewFraction[T]("3/4")
	result := frac.Value().String()
	c.True(strings.HasPrefix(result, "0.7")) // 0.75, or 0.7 for D1

	frac2 := fixed64.NewFraction[T]("6/-8")
	frac2.Normalize()
	c.Equal("-6/8", frac2.String()) // Normalize doesn't reduce fractions, just fixes sign

	frac3 := fixed64.NewFraction[T]("6/8")
	frac3.Normalize()
	c.Equal("6/8", frac3.String())

	posFrac := fixed64.NewFraction[T]("1/2")
	c.Equal("+1/2", posFrac.StringWithSign())

	negFrac := fixed64.NewFraction[T]("-1/2")
	c.Equal("-1/2", negFrac.StringWithSign())

	wholeFrac := fixed64.NewFraction[T]("5")
	c.Equal("5", wholeFrac.String())
	c.Equal("+5", wholeFrac.StringWithSign())

	data, err := json.Marshal(posFrac)
	c.NoError(err)
	c.Equal(`"1/2"`, string(data))

	var unmarshaled fixed64.Fraction[T]
	err = json.Unmarshal(data, &unmarshaled)
	c.NoError(err)
	c.Equal(posFrac, unmarshaled)

	c.HasError(unmarshaled.UnmarshalJSON([]byte("invalid json")))

	// A malformed fraction and a null both leave the existing value in place.
	c.HasError(json.Unmarshal([]byte(`"abc"`), &unmarshaled))
	c.Equal(posFrac, unmarshaled)
	c.NoError(json.Unmarshal([]byte(`null`), &unmarshaled))
	c.Equal(posFrac, unmarshaled)
}

func TestFractionArithmeticAndSimplify(t *testing.T) {
	testFractionArithmeticAndSimplify[fixed.D1](t)
	testFractionArithmeticAndSimplify[fixed.D2](t)
	testFractionArithmeticAndSimplify[fixed.D3](t)
	testFractionArithmeticAndSimplify[fixed.D4](t)
	testFractionArithmeticAndSimplify[fixed.D5](t)
	testFractionArithmeticAndSimplify[fixed.D6](t)
}

// nolint:gocritic // The comments aren't "commented out code"
func testFractionArithmeticAndSimplify[T fixed.Dx](t *testing.T) {
	c := check.New(t)

	frac1 := fixed64.NewFraction[T]("1/2")
	frac2 := fixed64.NewFraction[T]("1/3")

	// Add: 1/2 + 1/3 = (3+2)/6 = 5/6
	sum := frac1.Add(frac2)
	c.Equal("5/6", sum.Simplify().String())

	// Sub: 1/2 - 1/3 = (3-2)/6 = 1/6
	diff := frac1.Sub(frac2)
	c.Equal("1/6", diff.Simplify().String())

	// Mul: 1/2 * 1/3 = 1/6
	prod := frac1.Mul(frac2)
	c.Equal("1/6", prod.Simplify().String())

	// Div: (1/2) / (1/3) = (1*3)/(2*1) = 3/2
	quot := frac1.Div(frac2)
	c.Equal("3/2", quot.Simplify().String())

	// A numerator past the type's range saturates, as Mul does, rather than wrapping.
	one := fixed64.NewFraction[T]("1")
	maxFrac := fixed64.Fraction[T]{Numerator: fixed64.Maximum[T](), Denominator: fixed64.FromInteger[T](1)}
	c.Equal(maxFrac, maxFrac.Add(one))
	minFrac := fixed64.Fraction[T]{Numerator: fixed64.Minimum[T](), Denominator: fixed64.FromInteger[T](1)}
	c.Equal(minFrac, minFrac.Sub(one))

	simple := fixed64.NewFraction[T]("2/4").Simplify()
	c.Equal("1/2", simple.String())

	simple2 := fixed64.NewFraction[T]("10/100").Simplify()
	c.Equal("1/10", simple2.String())

	simple3 := fixed64.NewFraction[T]("7/13").Simplify()
	c.Equal("7/13", simple3.String())
}
