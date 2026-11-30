package extract

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
)

// Image clean-up before recognition, in pure Go (JPEG and PNG). Measured on test
// pages (photographed, tilted, unevenly lit, sideways): a photo stored sideways with
// an EXIF orientation was unreadable (over 80 % character errors) until turned
// upright; uneven light makes tesseract split lines into false columns, which a
// local threshold removes. On clean pages the threshold changes little or makes
// things slightly worse, so it is only a second attempt for uncertain pages.

// retryBelow: a page recognized with a lower mean word confidence is tried again
// with the thresholded picture, and the more confident result is kept.
const retryBelow = 80

// exifOrientation reads the EXIF orientation (1–8) of a JPEG; 1 when there is none.
func exifOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	i := 2
	for i+4 <= len(data) {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		size := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
		if size < 2 || i+2+size > len(data) {
			return 1
		}
		seg := data[i+4 : i+2+size]
		if marker == 0xE1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return tiffOrientation(seg[6:])
		}
		if marker == 0xDA { // start of scan: no more metadata
			return 1
		}
		i += 2 + size
	}
	return 1
}

func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	off := int(bo.Uint32(t[4:8]))
	if off+2 > len(t) {
		return 1
	}
	n := int(bo.Uint16(t[off : off+2]))
	for k := 0; k < n; k++ {
		e := off + 2 + k*12
		if e+12 > len(t) {
			return 1
		}
		if bo.Uint16(t[e:e+2]) == 0x0112 {
			v := int(bo.Uint16(t[e+8 : e+10]))
			if v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

// orient turns a decoded image upright according to an EXIF orientation.
func orient(src image.Image, o int) image.Image {
	if o <= 1 || o > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var nx, ny int
			switch o {
			case 2:
				nx, ny = w-1-x, y
			case 3:
				nx, ny = w-1-x, h-1-y
			case 4:
				nx, ny = x, h-1-y
			case 5:
				nx, ny = y, x
			case 6:
				nx, ny = h-1-y, x
			case 7:
				nx, ny = h-1-y, w-1-x
			case 8:
				nx, ny = y, w-1-x
			}
			dst.Set(nx, ny, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}

// uprightJPEG returns a JPEG turned upright when its EXIF says it is not, else nil.
func uprightJPEG(data []byte) []byte {
	o := exifOrientation(data)
	if o == 1 {
		return nil
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, orient(img, o), &jpeg.Options{Quality: 85}); err != nil {
		return nil
	}
	return buf.Bytes()
}

// threshold turns a picture into black text on white with a local mean threshold
// (like ImageMagick's -lat 60x60-8%): a pixel is ink when darker than the mean of
// its neighbourhood by more than offset. Uneven light and shadows disappear.
func threshold(src image.Image) *image.Gray {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	gray := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			gray.SetGray(x, y, color.GrayModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.Gray))
		}
	}
	// Integral image for neighbourhood means in constant time.
	sum := make([]int64, (w+1)*(h+1))
	for y := 1; y <= h; y++ {
		var row int64
		for x := 1; x <= w; x++ {
			row += int64(gray.Pix[(y-1)*gray.Stride+x-1])
			sum[y*(w+1)+x] = sum[(y-1)*(w+1)+x] + row
		}
	}
	r := max(8, min(w, h)/60) // half window: about 30 px at 300 dpi
	const offset = 20         // 8 % of 255
	out := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0, y1 := max(0, y-r), min(h, y+r+1)
		for x := 0; x < w; x++ {
			x0, x1 := max(0, x-r), min(w, x+r+1)
			area := int64((x1 - x0) * (y1 - y0))
			s := sum[y1*(w+1)+x1] - sum[y0*(w+1)+x1] - sum[y1*(w+1)+x0] + sum[y0*(w+1)+x0]
			v := uint8(255)
			if int64(gray.Pix[y*gray.Stride+x])*area < s-offset*area {
				v = 0
			}
			out.Pix[y*out.Stride+x] = v
		}
	}
	return out
}

// thresholdPNG decodes a JPEG or PNG, thresholds it and returns it as PNG, or nil
// when it cannot be decoded.
func thresholdPNG(data []byte) []byte {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, threshold(img)); err != nil {
		return nil
	}
	return buf.Bytes()
}
