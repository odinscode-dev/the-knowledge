package extract

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// jpegWithOrientation encodes img and inserts an EXIF segment with the orientation.
func jpegWithOrientation(t *testing.T, img image.Image, o uint16) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01")
	entry := make([]byte, 12)
	binary.BigEndian.PutUint16(entry[0:], 0x0112)
	binary.BigEndian.PutUint16(entry[2:], 3)
	binary.BigEndian.PutUint32(entry[4:], 1)
	binary.BigEndian.PutUint16(entry[8:], o)
	tiff = append(append(tiff, entry...), 0, 0, 0, 0)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	app1 := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(seg)+2))
	data := buf.Bytes()
	return append(append(append([]byte{}, data[:2]...), append(app1, seg...)...), data[2:]...)
}

func TestExifOrientationAndUpright(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 40, 20)) // wide
	for x := 0; x < 40; x++ {
		img.SetGray(x, 0, color.Gray{255})
	}
	data := jpegWithOrientation(t, img, 6)
	if o := exifOrientation(data); o != 6 {
		t.Fatalf("orientation %d, want 6", o)
	}
	up := uprightJPEG(data)
	if up == nil {
		t.Fatal("not turned")
	}
	dec, err := jpeg.Decode(bytes.NewReader(up))
	if err != nil {
		t.Fatal(err)
	}
	if b := dec.Bounds(); b.Dx() != 20 || b.Dy() != 40 {
		t.Errorf("turned size %v, want 20x40", b)
	}
	if uprightJPEG(jpegWithOrientation(t, img, 1)) != nil {
		t.Error("an upright photo was re-encoded")
	}
	if exifOrientation([]byte("not a jpeg")) != 1 {
		t.Error("garbage must read as upright")
	}
}

func TestThreshold_RemovesUnevenLight(t *testing.T) {
	// A background from light grey to dark grey, with a dark stroke on each side.
	img := image.NewGray(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			v := uint8(240 - x*120/400)
			if (x >= 50 && x < 54) || (x >= 340 && x < 344) {
				v -= 90
			}
			img.SetGray(x, y, color.Gray{v})
		}
	}
	out := threshold(img)
	if out.GrayAt(52, 100).Y != 0 || out.GrayAt(342, 100).Y != 0 {
		t.Error("strokes not kept as ink")
	}
	if out.GrayAt(10, 100).Y != 255 || out.GrayAt(390, 100).Y != 255 || out.GrayAt(200, 100).Y != 255 {
		t.Error("background not white on both the light and the dark side")
	}
}

func TestBetter(t *testing.T) {
	torn := "Gibt man zu\neiner Base\nso reagieren\nOxonium"
	whole := "Gibt man zu einer sauren Lösung eine Base, so reagieren\ndie Oxonium-Ionen mit den Hydroxid-Ionen zu Wasser."
	if !better(whole, 89, torn, 90) {
		t.Error("a connected reading of the same confidence should win")
	}
	if better(torn, 90, whole, 89) {
		t.Error("a torn reading must not win")
	}
	if !better(torn, 85, whole, 50) {
		t.Error("a much more confident reading should win")
	}
}
