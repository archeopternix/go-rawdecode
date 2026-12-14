package rawdecode

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"strings"

	"github.com/archeopternix/go-rawdecode/internal/rw2"
	"github.com/archeopternix/go-rawdecode/internal/tiff"
)

const (
	tagRawVersion  = 0x0001
	tagWidth       = 0x0002
	tagHeight      = 0x0003
	tagCFA         = 0x0009
	tagBits        = 0x000a
	tagCompression = 0x000b
	tagRawFormat   = 0x002d
	tagPreview     = 0x002e
	tagRawOffset   = 0x0118
	tagExif        = 0x8769
)

type rw2File struct {
	reader    *tiff.Reader
	rawFormat uint32
	rawOffset uint32
	preview   tiff.Entry
}

func lxCamera(model string) bool {
	switch strings.ToUpper(model) {
	case "DMC-LX10", "DMC-LX15":
		return true
	default:
		return false
	}
}

func readRW2(found identified, opts Options, info *Info) (rw2File, error) {
	r := found.reader
	entries := found.root.Entries
	f := rw2File{reader: r, preview: entries[tagPreview]}
	if offset := entries[tagRawOffset]; offset.Type == 4 {
		f.rawOffset, _ = r.Uint(offset)
	}

	meta := &info.Metadata
	meta.Make, meta.Model = found.Make, found.Model
	if err := f.readEncoding(entries, info); err != nil {
		return f, err
	}
	if orientation, ok := r.Uint(entries[0x0112]); ok && orientation >= 1 && orientation <= 8 {
		meta.Orientation = uint16(orientation)
	}
	meta.ISO, _ = r.Uint(entries[0x0037])
	if meta.ISO == 0 {
		meta.ISO, _ = r.Uint(entries[0x0017])
	}
	if err := readRW2Exif(r, entries, meta); err != nil {
		return f, err
	}
	width, _ := r.Uint(entries[tagWidth])
	height, _ := r.Uint(entries[tagHeight])
	pixels := uint64(width) * uint64(height)
	if pixels > opts.MaxPixels || pixels > uint64(^uint(0)>>1)/2 {
		return f, fmt.Errorf("%w: RW2 sensor dimensions %dx%d", ErrLimit, width, height)
	}
	info.Sensor.Width, info.Sensor.Height = int(width), int(height)
	bitsEntry := entries[tagBits]
	candidate := found.Support == SupportedCandidate
	if bits, ok := r.Uint(bitsEntry); ok && bits >= 1 && bits <= 16 && (!candidate || bitsEntry.Type == 3) {
		info.Sensor.BitsPerSample = uint8(bits)
	} else if candidate {
		return f, fmt.Errorf("%w: invalid RW2 bit depth tag %#04x", ErrCorrupt, tagBits)
	}
	if err := readActiveArea(r, entries, info); err != nil {
		return f, err
	}
	cfa, _ := r.Uint(entries[tagCFA])
	info.Sensor.CFA = bayerPattern(cfa)
	if len(info.Sensor.CFA.Pattern) == 0 {
		if candidate {
			return f, fmt.Errorf("%w: invalid RW2 CFA code %d", ErrCorrupt, cfa)
		}
		info.Warnings = append(info.Warnings, "RW2 CFA pattern unavailable")
		return f, nil
	}
	readCalibration(r, entries, f.isV4(*info), info)
	return f, nil
}

func (f *rw2File) readEncoding(entries map[uint16]tiff.Entry, info *Info) error {
	r := f.reader
	compression, rawFormat := entries[tagCompression], entries[tagRawFormat]
	version := entries[tagRawVersion]
	info.Metadata.Compression, _ = r.Uint(compression)
	f.rawFormat, _ = r.Uint(rawFormat)
	candidate := info.Detection.Support == SupportedCandidate
	if candidate {
		switch {
		case compression.Type != 3 || compression.Count != 1:
			return fmt.Errorf("%w: invalid RW2 compression tag %#04x", ErrCorrupt, tagCompression)
		case rawFormat.Type != 3 || rawFormat.Count != 1:
			return fmt.Errorf("%w: invalid RW2 RawFormat tag %#04x", ErrCorrupt, tagRawFormat)
		case version.Type != 7 || version.Count != 4:
			return fmt.Errorf("%w: invalid RW2 version tag %#04x", ErrCorrupt, tagRawVersion)
		}
	}
	text, err := r.Text(version)
	if err != nil {
		return fmt.Errorf("RW2 version: %w", err)
	}
	if candidate && (len(text) != 4 || strings.ContainsFunc(text, func(c rune) bool { return c < '0' || c > '9' })) {
		return fmt.Errorf("%w: invalid RW2 version %q in tag %#04x", ErrCorrupt, text, tagRawVersion)
	}
	info.Metadata.RawVersion = text
	return nil
}

func readRW2Exif(r *tiff.Reader, root map[uint16]tiff.Entry, meta *Metadata) error {
	pointer, exists := root[tagExif]
	if !exists {
		return nil
	}
	offset, valid := r.Uint(pointer)
	if !valid {
		return fmt.Errorf("%w: invalid RW2 EXIF IFD pointer", ErrCorrupt)
	}
	dir, err := r.Directory(offset)
	if err != nil {
		return fmt.Errorf("RW2 EXIF: %w", err)
	}
	if dir.Next != 0 {
		return fmt.Errorf("%w: unexpected RW2 EXIF next-IFD pointer", ErrCorrupt)
	}
	for _, field := range []struct {
		tag uint16
		to  *string
	}{
		{0x9003, &meta.CaptureTimeOriginal},
		{0x9011, &meta.CaptureOffset},
		{0xa434, &meta.Lens},
	} {
		*field.to, err = r.Text(dir.Entries[field.tag])
		if err != nil {
			return fmt.Errorf("RW2 EXIF tag %#04x: %w", field.tag, err)
		}
	}
	for _, field := range []struct {
		tag uint16
		to  *float64
	}{
		{0x829a, &meta.ExposureSeconds},
		{0x829d, &meta.Aperture},
		{0x920a, &meta.FocalLengthMM},
	} {
		*field.to, err = r.Rational(dir.Entries[field.tag])
		if err != nil {
			return fmt.Errorf("RW2 EXIF tag %#04x: %w", field.tag, err)
		}
	}
	if meta.ISO == 0 {
		meta.ISO, _ = r.Uint(dir.Entries[0x8833])
	}
	if meta.ISO == 0 {
		if iso, ok := r.Uint(dir.Entries[0x8827]); ok && iso != 65535 {
			meta.ISO = iso
		}
	}
	return nil
}

func readActiveArea(r *tiff.Reader, entries map[uint16]tiff.Entry, info *Info) error {
	var coordinates [4]uint32
	present := 0
	for i := range coordinates {
		tag := uint16(0x0004 + i)
		entry, exists := entries[tag]
		if !exists {
			continue
		}
		value, ok := r.Uint(entry)
		if !ok {
			return fmt.Errorf("%w: invalid RW2 sensor border tag %#04x", ErrCorrupt, tag)
		}
		coordinates[i] = value
		present++
	}
	if present < len(coordinates) {
		info.Warnings = append(info.Warnings, "RW2 active sensor area unavailable")
		return nil
	}
	top, left, bottom, right := coordinates[0], coordinates[1], coordinates[2], coordinates[3]
	if bottom <= top || right <= left || bottom > uint32(info.Sensor.Height) || right > uint32(info.Sensor.Width) {
		return fmt.Errorf("%w: invalid RW2 sensor borders (%d,%d)-(%d,%d)", ErrCorrupt, left, top, right, bottom)
	}
	info.Sensor.ActiveArea = image.Rect(int(left), int(top), int(right), int(bottom))
	info.Sensor.ActiveAreaKnown = true
	return nil
}

func bayerPattern(code uint32) CFA {
	patterns := [4][4]Channel{
		{Red, Green, Green, Blue},
		{Green, Red, Blue, Green},
		{Green, Blue, Red, Green},
		{Blue, Green, Green, Red},
	}
	if code < 1 || code > uint32(len(patterns)) {
		return CFA{}
	}
	return CFA{Width: 2, Height: 2, Pattern: patterns[code-1][:]}
}

func readCalibration(r *tiff.Reader, entries map[uint16]tiff.Entry, verifiedV4 bool, info *Info) {
	var black, balance [3]uint32
	haveBlack := verifiedV4 && info.Detection.Support == SupportedCandidate
	haveBalance := true
	for i := range black {
		value, valid := r.Uint(entries[0x001c+uint16(i)])
		// In the verified V4 layout the recorded black value is 15 below
		// the calibration level in decoded sample coordinates.
		black[i] = value + 15
		haveBlack = haveBlack && valid && value < 4096-15
		value, valid = r.Uint(entries[0x0024+uint16(i)])
		balance[i] = value
		haveBalance = haveBalance && valid && value != 0
	}
	if haveBlack {
		for _, color := range info.Sensor.CFA.Pattern {
			info.Sensor.BlackLevels = append(info.Sensor.BlackLevels, uint16(black[color-1]))
		}
	} else {
		info.Warnings = append(info.Warnings, "RW2 black-level calibration unavailable")
	}
	if haveBalance {
		green := float64(balance[Green-1])
		for _, color := range info.Sensor.CFA.Pattern {
			info.Sensor.WhiteBalance = append(info.Sensor.WhiteBalance, float64(balance[color-1])/green)
		}
	}
}

func (f rw2File) isV4(info Info) bool {
	return info.Metadata.Compression == 34316 && f.rawFormat == 4 &&
		info.Metadata.RawVersion == "0360" && info.Sensor.BitsPerSample == 12
}

func (f rw2File) decode(info Info) ([]uint16, error) {
	if info.Detection.Format != RW2 {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedFormat, info.Detection.Format)
	}
	if info.Detection.Support != SupportedCandidate {
		return nil, fmt.Errorf("%w: %s %s", ErrUnsupportedCamera, info.Detection.Make, info.Detection.Model)
	}
	if !f.isV4(info) {
		return nil, fmt.Errorf("%w: %s, compression %d, RAW version %q, RawFormat %d, %d bits",
			ErrUnsupportedCompression, info.Metadata.Model, info.Metadata.Compression, info.Metadata.RawVersion, f.rawFormat, info.Sensor.BitsPerSample)
	}
	if f.rawOffset < 8 {
		return nil, fmt.Errorf("%w: invalid RW2 payload offset tag %#04x", ErrCorrupt, tagRawOffset)
	}
	return rw2.DecodeV4(f.reader, uint64(f.rawOffset), info.Sensor.Width, info.Sensor.Height)
}

func (f rw2File) previewJPEG(maxBytes int64, info *Info) []byte {
	if f.preview.Count == 0 {
		info.Warnings = append(info.Warnings, "RW2 embedded JPEG unavailable")
		return nil
	}
	offset, length, external := f.reader.Span(f.preview)
	if !external || f.preview.Type != 7 || offset < 8 ||
		!f.reader.Contains(offset, length) || offset+length > uint64(f.rawOffset) {
		info.Warnings = append(info.Warnings, "invalid RW2 embedded JPEG range")
		return nil
	}
	if length > uint64(maxBytes) || length > uint64(^uint(0)>>1) {
		info.Warnings = append(info.Warnings, "RW2 embedded JPEG exceeds the preview byte limit")
		return nil
	}
	data := make([]byte, int(length))
	if err := f.reader.ReadAt(data, offset); err != nil {
		info.Warnings = append(info.Warnings, fmt.Sprintf("RW2 embedded JPEG: %v", err))
		return nil
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil || !bytes.HasSuffix(data, []byte{0xff, 0xd9}) {
		info.Warnings = append(info.Warnings, "invalid RW2 embedded JPEG")
		return nil
	}
	return data
}
