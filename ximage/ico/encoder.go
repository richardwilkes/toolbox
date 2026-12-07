// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package ico

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"image"
	"image/draw"
	"image/png"
	"io"
	"math"
	"slices"

	"github.com/richardwilkes/toolbox/v2/errs"
)

// See https://en.wikipedia.org/wiki/ICO_(file_format) for information on the .ico file format.

type header struct {
	Reserved  uint16
	ImageType uint16
	Count     uint16
}

type entry struct {
	Width       uint8
	Height      uint8
	Colors      uint8
	Reserved    uint8
	Planes      uint16
	BitPerPixel uint16
	Size        uint32
	Offset      uint32
}

// translucent makes png.Encode write an alpha channel even for a fully opaque image, so the PNG data has the 32 bits
// per pixel its directory entry declares.
type translucent struct {
	image.Image
}

// Opaque implements the interface png.Encode checks before scanning pixels for opacity.
func (translucent) Opaque() bool {
	return false
}

// Encode one or more images into an .ico. From 1 to 65535 images must be provided and no image may have a width or
// height greater than 256 pixels. Encoding fails if an image's data would start beyond the 4 GiB a 32-bit offset can
// address. Windows recommends providing 256x256, 48x48, 32x32, and 16x16 icons.
func Encode(w io.Writer, images ...image.Image) error {
	if len(images) == 0 {
		return errs.New("must supply at least 1 image")
	}
	if len(images) > math.MaxUint16 {
		return errs.New("too many images - .ico has a 65535 image limit")
	}
	// Sort a copy so the caller's slice isn't reordered.
	images = slices.Clone(images)
	slices.SortFunc(images, func(a, b image.Image) int {
		return cmp.Compare(b.Bounds().Dx(), a.Bounds().Dx())
	})
	list := make([][]byte, 0, len(images))
	start := 6 + uint64(len(images))*16
	for _, img := range images {
		bounds := img.Bounds()
		if bounds.Dx() > 256 || bounds.Dy() > 256 {
			return errs.New("image too large - .ico has a 256x256 size limit")
		}
		if start > math.MaxUint32 {
			return errs.New("too much image data - .ico image offsets are limited to 32 bits")
		}
		switch img.(type) {
		case *image.RGBA, *image.NRGBA:
		default:
			// Convert to non-premultiplied, as PNG stores, so translucent pixels don't lose color precision.
			m := image.NewNRGBA(bounds)
			draw.Draw(m, bounds, img, bounds.Min, draw.Src)
			img = m
		}
		var buffer bytes.Buffer
		if err := png.Encode(&buffer, translucent{Image: img}); err != nil {
			return errs.Wrap(err)
		}
		list = append(list, buffer.Bytes())
		start += uint64(buffer.Len())
	}
	if err := binary.Write(w, binary.LittleEndian, header{
		ImageType: 1,
		Count:     uint16(len(images)),
	}); err != nil {
		return errs.Wrap(err)
	}
	offset := 6 + uint32(len(images))*16
	for i, img := range images {
		bounds := img.Bounds()
		width := bounds.Dx()
		if width > 255 {
			width = 0
		}
		height := bounds.Dy()
		if height > 255 {
			height = 0
		}
		e := entry{
			Width:       uint8(width),
			Height:      uint8(height),
			Planes:      1,
			BitPerPixel: 32,
			Size:        uint32(len(list[i])),
			Offset:      offset,
		}
		if err := binary.Write(w, binary.LittleEndian, e); err != nil {
			return errs.Wrap(err)
		}
		offset += e.Size
	}
	for _, data := range list {
		if _, err := w.Write(data); err != nil {
			return errs.Wrap(err)
		}
	}
	return nil
}
