package imageprep

import (
	"bytes"
	"encoding/binary"
)

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// pngMetadata are the PNG chunks that carry text, Exif data or a time
// stamp; they are left out of an image that is sent unchanged.
var pngMetadata = map[string]bool{"tEXt": true, "iTXt": true, "zTXt": true, "eXIf": true, "tIME": true}

// stripPNG returns the PNG without its metadata chunks, every other chunk
// byte for byte; ok is false for data that is not a well-formed chunk list.
func stripPNG(data []byte) (out []byte, ok bool) {
	if !bytes.HasPrefix(data, pngSignature) {
		return nil, false
	}
	out = append(make([]byte, 0, len(data)), pngSignature...)
	for p := len(pngSignature); p < len(data); {
		if len(data)-p < 12 {
			return nil, false
		}
		n := int(binary.BigEndian.Uint32(data[p:]))
		end := p + 12 + n
		if n < 0 || end > len(data) || end < p {
			return nil, false
		}
		typ := string(data[p+4 : p+8])
		if !pngMetadata[typ] {
			out = append(out, data[p:end]...)
		}
		p = end
		if typ == "IEND" {
			return out, true
		}
	}
	return nil, false
}

// stripJPEG returns the JPEG without Exif/XMP (APP1), IPTC (APP13) and
// comment segments; the colour profile (APP2), JFIF and Adobe segments and
// the image data stay byte for byte. ok is false for data whose segments
// cannot be followed.
func stripJPEG(data []byte) (out []byte, ok bool) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil, false
	}
	out = append(make([]byte, 0, len(data)), 0xFF, 0xD8)
	for p := 2; p+4 <= len(data); {
		if data[p] != 0xFF {
			return nil, false
		}
		marker := data[p+1]
		if marker == 0xFF { // fill byte
			p++
			continue
		}
		n := int(binary.BigEndian.Uint16(data[p+2:]))
		end := p + 2 + n
		if n < 2 || end > len(data) {
			return nil, false
		}
		if marker != 0xE1 && marker != 0xED && marker != 0xFE {
			out = append(out, data[p:end]...)
		}
		if marker == 0xDA { // start of scan: the rest is image data
			return append(out, data[end:]...), true
		}
		p = end
	}
	return nil, false
}

// jpegOrientation is the Exif orientation of a JPEG (1–8), 1 when it has
// none.
func jpegOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	for p := 2; p+4 <= len(data); {
		if data[p] != 0xFF {
			return 1
		}
		marker := data[p+1]
		if marker == 0xFF {
			p++
			continue
		}
		n := int(binary.BigEndian.Uint16(data[p+2:]))
		end := p + 2 + n
		if n < 2 || end > len(data) || marker == 0xDA {
			return 1
		}
		if marker == 0xE1 && bytes.HasPrefix(data[p+4:end], []byte("Exif\x00\x00")) {
			return exifOrientation(data[p+10 : end])
		}
		p = end
	}
	return 1
}

// exifOrientation reads the orientation tag (0x0112) of the first image
// directory of Exif (TIFF) data; 1 when it is missing or out of range.
func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	ifd := int(order.Uint32(tiff[4:]))
	if ifd < 8 || ifd+2 > len(tiff) {
		return 1
	}
	count := int(order.Uint16(tiff[ifd:]))
	for i := range count {
		e := ifd + 2 + 12*i
		if e+12 > len(tiff) {
			return 1
		}
		if order.Uint16(tiff[e:]) == 0x0112 && order.Uint16(tiff[e+2:]) == 3 {
			if v := int(order.Uint16(tiff[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

// gifFrames counts the images of a GIF (more than one: an animation); 0
// for data that is not a well-formed GIF.
func gifFrames(data []byte) int {
	if len(data) < 13 || (!bytes.HasPrefix(data, []byte("GIF87a")) && !bytes.HasPrefix(data, []byte("GIF89a"))) {
		return 0
	}
	p := 13
	if data[10]&0x80 != 0 {
		p += 3 << (data[10]&7 + 1)
	}
	// skipBlocks skips data sub-blocks up to the terminator.
	skipBlocks := func() bool {
		for p < len(data) {
			n := int(data[p])
			p++
			if n == 0 {
				return true
			}
			p += n
		}
		return false
	}
	frames := 0
	for p < len(data) {
		switch data[p] {
		case 0x3B: // trailer
			return frames
		case 0x21: // extension: label, then sub-blocks
			p += 2
			if !skipBlocks() {
				return 0
			}
		case 0x2C: // image descriptor, local colour table, LZW code size, sub-blocks
			if p+10 > len(data) {
				return 0
			}
			flags := data[p+9]
			p += 10
			if flags&0x80 != 0 {
				p += 3 << (flags&7 + 1)
			}
			p++
			if !skipBlocks() {
				return 0
			}
			frames++
		default:
			return 0
		}
	}
	return 0
}
