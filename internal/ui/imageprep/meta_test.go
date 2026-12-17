package imageprep

import (
	"bytes"
	"encoding/binary"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestStripPNGRemovesOnlyMetadata(t *testing.T) {
	plain := encodePNGBytes(t, picture(40, 30, false, true))
	keep := pngChunk("gAMA", []byte{0, 0, 0xB1, 0x8F})
	data := withPNGChunks(plain,
		pngChunk("tEXt", []byte("Author\x00Someone")),
		keep,
		pngChunk("iTXt", []byte("Comment\x00\x00\x00\x00\x00hello")),
		pngChunk("zTXt", []byte("Software\x00\x00x")),
		pngChunk("eXIf", []byte("MM\x00*\x00\x00\x00\x08")),
		pngChunk("tIME", []byte{0x07, 0xEA, 12, 17, 10, 0, 0}),
	)
	out, ok := stripPNG(data)
	if !ok {
		t.Fatal("well-formed PNG not taken")
	}
	if want := withPNGChunks(plain, keep); !bytes.Equal(out, want) {
		t.Fatalf("got %d bytes, want the PNG with only the gAMA chunk added (%d bytes)", len(out), len(want))
	}
	for _, typ := range []string{"tEXt", "iTXt", "zTXt", "eXIf", "tIME"} {
		if bytes.Contains(out, []byte(typ)) {
			t.Errorf("%s chunk left in", typ)
		}
	}
	if _, err := png.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("stripped PNG does not decode: %v", err)
	}
}

func TestStripPNGRefusesBrokenData(t *testing.T) {
	plain := encodePNGBytes(t, picture(10, 10, false, false))
	for name, data := range map[string][]byte{
		"no signature":   plain[1:],
		"cut in a chunk": plain[:len(plain)-20],
		"no IEND":        plain[:len(plain)-12],
		"chunk too long": append(append([]byte{}, plain[:8]...), 0x7F, 0xFF, 0xFF, 0xFF, 'I', 'H', 'D', 'R'),
	} {
		if _, ok := stripPNG(data); ok {
			t.Errorf("%s: taken", name)
		}
	}
}

func TestStripJPEGRemovesExifXMPIPTCAndComments(t *testing.T) {
	plain := encodeJPEGBytes(t, picture(40, 30, false, false), 90)
	icc := jpegSegment(0xE2, []byte("ICC_PROFILE\x00\x01\x01profile"))
	data := withJPEGSegments(plain,
		exifSegment(binary.LittleEndian, 1),
		jpegSegment(0xE1, []byte("http://ns.adobe.com/xap/1.0/\x00<x/>")),
		icc,
		jpegSegment(0xED, []byte("Photoshop 3.0\x008BIM")),
		jpegSegment(0xFE, []byte("a comment")),
	)
	out, ok := stripJPEG(data)
	if !ok {
		t.Fatal("well-formed JPEG not taken")
	}
	if want := withJPEGSegments(plain, icc); !bytes.Equal(out, want) {
		t.Fatalf("got %d bytes, want the JPEG with only the colour profile added (%d bytes)", len(out), len(want))
	}
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("stripped JPEG does not decode: %v", err)
	}
	if _, ok := stripJPEG(data[:20]); ok {
		t.Error("JPEG cut before its image data taken")
	}
}

func TestJPEGOrientation(t *testing.T) {
	plain := encodeJPEGBytes(t, picture(8, 8, false, false), 90)
	if got := jpegOrientation(plain); got != 1 {
		t.Errorf("without Exif: %d, want 1", got)
	}
	for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		for _, o := range []int{1, 3, 6, 8} {
			if got := jpegOrientation(withJPEGSegments(plain, exifSegment(order, o))); got != o {
				t.Errorf("%v orientation %d: read %d", order, o, got)
			}
		}
		if got := jpegOrientation(withJPEGSegments(plain, exifSegment(order, 9))); got != 1 {
			t.Errorf("%v orientation 9 (out of range): read %d, want 1", order, got)
		}
	}
}

func TestGIFFrames(t *testing.T) {
	if n := gifFrames(gifBytes(t, 20, 10, 1, false)); n != 1 {
		t.Errorf("still image: %d frames", n)
	}
	if n := gifFrames(gifBytes(t, 20, 10, 3, false)); n != 3 {
		t.Errorf("animation: %d frames, want 3", n)
	}
	if n := gifFrames([]byte("GIF89a not really")); n != 0 {
		t.Errorf("broken GIF: %d frames", n)
	}
}
