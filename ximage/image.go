// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package ximage

import (
	"image"
	"math"

	"golang.org/x/image/draw"
)

// Stack a set of images on top of each other, producing a new image. The first image is on the bottom and the last on
// top. The result is as wide as the widest image and as tall as the tallest, with each image centered within it.
func Stack(images ...image.Image) image.Image {
	var width, height int
	for _, img := range images {
		bounds := img.Bounds()
		if width < bounds.Dx() {
			width = bounds.Dx()
		}
		if height < bounds.Dy() {
			height = bounds.Dy()
		}
	}
	base := image.NewRGBA(image.Rect(0, 0, width, height))
	for _, img := range images {
		bounds := img.Bounds()
		w := bounds.Dx()
		h := bounds.Dy()
		draw.Copy(base, image.Pt((width-w)/2, (height-h)/2), img, bounds, draw.Over, nil)
	}
	return base
}

// ImageAt provides storage for an image and an origin point.
type ImageAt struct {
	Image  image.Image
	Origin image.Point
}

// StackAt stacks a set of images on top of each other, producing a new image. The first image is on the bottom and the
// last on top. The result is sized to the largest area covered by each image's size plus origin. Negative origins are
// normalized so that the most negative becomes the origin of the result.
func StackAt(images ...*ImageAt) image.Image {
	var x, y, width, height int
	for _, img := range images {
		bounds := img.Image.Bounds()
		if x > img.Origin.X {
			x = img.Origin.X
		}
		if y > img.Origin.Y {
			y = img.Origin.Y
		}
		w := bounds.Dx() + img.Origin.X
		if width < w {
			width = w
		}
		h := bounds.Dy() + img.Origin.Y
		if height < h {
			height = h
		}
	}
	base := image.NewRGBA(image.Rect(0, 0, width-x, height-y))
	for _, img := range images {
		bounds := img.Image.Bounds()
		draw.Copy(base, image.Pt(img.Origin.X-x, img.Origin.Y-y), img.Image, bounds, draw.Over, nil)
	}
	return base
}

// Scale returns img scaled to the given width and height using Catmull-Rom interpolation, or img itself if it already
// has that size.
func Scale(img image.Image, width, height int) image.Image {
	bounds := img.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()
	if w == width && h == height {
		return img
	}
	scaled := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), img, bounds, draw.Over, nil)
	return scaled
}

// ScaleTo scales the image to the desired sizes. If an image cannot be scaled exactly to the desired size, it will be
// scaled proportionally and then centered within the available space.
func ScaleTo(img image.Image, sizes []image.Point) []image.Image {
	list := make([]image.Image, 0, len(sizes))
	bounds := img.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()
	for _, size := range sizes {
		w, h := ScaleProportionally(width, height, size.X, size.Y)
		scaled := Scale(img, w, h)
		if w != size.X || h != size.Y {
			scaled = StackAt(
				&ImageAt{
					Image:  image.NewRGBA(image.Rect(0, 0, size.X, size.Y)),
					Origin: image.Point{},
				},
				&ImageAt{
					Image:  scaled,
					Origin: image.Pt((size.X-w)/2, (size.Y-h)/2),
				},
			)
		}
		list = append(list, scaled)
	}
	return list
}

// ScaleProportionally returns the width and height that are closest to the desired values without distorting the size.
// A nonzero dimension stays nonzero when both desired dimensions are positive.
func ScaleProportionally(currentWidth, currentHeight, desiredWidth, desiredHeight int) (width, height int) {
	if desiredWidth != currentWidth || desiredHeight != currentHeight {
		scale := fitScale(currentWidth, currentHeight, desiredWidth, desiredHeight)
		return scaleDim(currentWidth, scale), scaleDim(currentHeight, scale)
	}
	return currentWidth, currentHeight
}

// ScaleUpProportionally returns the width and height that are closest to the desired values without distorting the
// size, but won't decrease the current values.
func ScaleUpProportionally(currentWidth, currentHeight, desiredWidth, desiredHeight int) (width, height int) {
	if desiredWidth != currentWidth || desiredHeight != currentHeight {
		if scale := fitScale(currentWidth, currentHeight, desiredWidth, desiredHeight); scale > 1 {
			return scaleDim(currentWidth, scale), scaleDim(currentHeight, scale)
		}
	}
	return currentWidth, currentHeight
}

// ScaleDownProportionally returns the width and height that are closest to the desired values without distorting the
// size, but won't increase the current values. A nonzero dimension stays nonzero when both desired dimensions are
// positive.
func ScaleDownProportionally(currentWidth, currentHeight, desiredWidth, desiredHeight int) (width, height int) {
	if desiredWidth != currentWidth || desiredHeight != currentHeight {
		if scale := fitScale(currentWidth, currentHeight, desiredWidth, desiredHeight); scale < 1 {
			return scaleDim(currentWidth, scale), scaleDim(currentHeight, scale)
		}
	}
	return currentWidth, currentHeight
}

// fitScale returns the largest factor by which the current size can be scaled to fit within the desired size. A zero
// current dimension stays zero at any factor, so it places no constraint; if both are zero, the factor is 1.
func fitScale(currentWidth, currentHeight, desiredWidth, desiredHeight int) float64 {
	switch {
	case currentWidth == 0 && currentHeight == 0:
		return 1
	case currentWidth == 0:
		return float64(desiredHeight) / float64(currentHeight)
	case currentHeight == 0:
		return float64(desiredWidth) / float64(currentWidth)
	default:
		return min(float64(desiredWidth)/float64(currentWidth), float64(desiredHeight)/float64(currentHeight))
	}
}

// scaleDim returns dim multiplied by scale and rounded, keeping a positive dim at least 1 when scale is positive.
func scaleDim(dim int, scale float64) int {
	scaled := int(math.Round(float64(dim) * scale))
	if scaled == 0 && dim > 0 && scale > 0 {
		return 1
	}
	return scaled
}
