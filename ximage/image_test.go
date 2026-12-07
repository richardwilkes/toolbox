// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package ximage_test

import (
	"image"
	"image/color"
	"image/draw"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/ximage"
)

func TestStackAtNormalizesNegativeOrigins(t *testing.T) {
	c := check.New(t)
	red := color.RGBA{R: 255, A: 255}
	blue := color.RGBA{B: 255, A: 255}
	result := ximage.StackAt(
		&ximage.ImageAt{Image: solid(10, 10, red), Origin: image.Pt(-10, 0)},
		&ximage.ImageAt{Image: solid(10, 10, blue), Origin: image.Pt(0, 0)},
	)
	c.Equal(image.Rect(0, 0, 20, 10), result.Bounds())
	c.Equal(color.Color(red), result.At(0, 0))
	c.Equal(color.Color(blue), result.At(19, 9))
}

func solid(width, height int, clr color.Color) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(clr), image.Point{}, draw.Src)
	return img
}

func TestScaleProportionally(t *testing.T) {
	for _, tc := range []struct {
		fn                     func(currentWidth, currentHeight, desiredWidth, desiredHeight int) (int, int)
		name                   string
		current, desired, want image.Point
	}{
		{ximage.ScaleProportionally, "rounds scaled size", image.Pt(49, 49), image.Pt(16, 16), image.Pt(16, 16)},
		{ximage.ScaleUpProportionally, "up rounds scaled size", image.Pt(47, 47), image.Pt(48, 48), image.Pt(48, 48)},
		{ximage.ScaleDownProportionally, "down rounds scaled size", image.Pt(49, 49), image.Pt(16, 16), image.Pt(16, 16)},
		{ximage.ScaleProportionally, "empty stays empty", image.Pt(0, 0), image.Pt(16, 16), image.Pt(0, 0)},
		{ximage.ScaleUpProportionally, "up empty stays empty", image.Pt(0, 0), image.Pt(16, 16), image.Pt(0, 0)},
		{ximage.ScaleProportionally, "zero width scales by height", image.Pt(0, 10), image.Pt(0, 20), image.Pt(0, 20)},
		{ximage.ScaleProportionally, "thin dimension stays nonzero", image.Pt(100, 1), image.Pt(16, 16), image.Pt(16, 1)},
		{ximage.ScaleDownProportionally, "down thin dimension stays nonzero", image.Pt(1, 100), image.Pt(16, 16), image.Pt(1, 16)},
		{ximage.ScaleProportionally, "zero desired width yields zero", image.Pt(100, 1), image.Pt(0, 16), image.Pt(0, 0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, h := tc.fn(tc.current.X, tc.current.Y, tc.desired.X, tc.desired.Y)
			check.New(t).Equal(tc.want, image.Pt(w, h))
		})
	}
}
