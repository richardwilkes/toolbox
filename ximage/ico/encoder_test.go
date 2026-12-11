// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package ico_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"slices"
	"testing"

	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/ximage/ico"
)

// TestEncodeDoesNotReorderCallerSlice ensures Encode sorts a copy of the variadic images rather than the caller's
// backing array: supplied in ascending-width order, an in-place sort would reverse them.
func TestEncodeDoesNotReorderCallerSlice(t *testing.T) {
	c := check.New(t)
	images := []image.Image{
		image.NewNRGBA(image.Rect(0, 0, 16, 16)),
		image.NewNRGBA(image.Rect(0, 0, 32, 32)),
		image.NewNRGBA(image.Rect(0, 0, 64, 64)),
	}
	widthsBefore := widths(images)
	var buf bytes.Buffer
	c.NoError(ico.Encode(&buf, images...))
	c.Equal(widthsBefore, widths(images))
}

// TestEncodeRejectsTooManyImages ensures Encode fails rather than writing a header count that disagrees with the
// directory, as the count is 16 bits.
func TestEncodeRejectsTooManyImages(t *testing.T) {
	c := check.New(t)
	images := slices.Repeat([]image.Image{image.NewNRGBA(image.Rect(0, 0, 1, 1))}, math.MaxUint16+1)
	var buf bytes.Buffer
	c.HasError(ico.Encode(&buf, images...))
}

// TestEncodePreservesTranslucentColor ensures images store non-premultiplied color exactly, rather than round-tripping
// translucent pixels through 8-bit premultiplied RGBA.
func TestEncodePreservesTranslucentColor(t *testing.T) {
	c := check.New(t)
	want := color.NRGBA{R: 200, G: 100, B: 50, A: 3}
	for _, img := range []draw.Image{
		image.NewNRGBA(image.Rect(0, 0, 16, 16)),
		image.NewNRGBA64(image.Rect(0, 0, 16, 16)),
	} {
		img.Set(0, 0, want)
		var buf bytes.Buffer
		c.NoError(ico.Encode(&buf, img))
		decoded, err := png.Decode(bytes.NewReader(pngData(buf.Bytes())))
		c.NoError(err)
		c.Equal(want, color.NRGBAModel.Convert(decoded.At(0, 0)), "%T", img)
	}
}

// TestEncodePNGMatchesDeclaredBitDepth ensures the PNG data has the bits per pixel its directory entry declares, even
// for a fully opaque image, which png.Encode would otherwise write as 24-bit RGB.
func TestEncodePNGMatchesDeclaredBitDepth(t *testing.T) {
	c := check.New(t)
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	draw.Draw(img, img.Bounds(), image.Opaque, image.Point{}, draw.Src)
	var buf bytes.Buffer
	c.NoError(ico.Encode(&buf, img))
	data := buf.Bytes()
	p := pngData(data)
	// The IHDR bit depth and color type follow the signature, chunk length, chunk type, width and height.
	channels := map[byte]int{0: 1, 2: 3, 3: 1, 4: 2, 6: 4}[p[25]]
	c.Equal(int(binary.LittleEndian.Uint16(data[12:14])), int(p[24])*channels)
}

// pngData returns the PNG data of the first image in an encoded .ico.
func pngData(data []byte) []byte {
	return data[binary.LittleEndian.Uint32(data[18:22]):]
}

func widths(images []image.Image) []int {
	result := make([]int, len(images))
	for i, img := range images {
		result[i] = img.Bounds().Dx()
	}
	return result
}
