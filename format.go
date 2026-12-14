package rawdecode

import (
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/archeopternix/go-rawdecode/internal/tiff"
)

// Format identifies a camera RAW format or its container family.
type Format string

const (
	Unknown      Format = "unknown"
	RW2          Format = "rw2"
	PanasonicRAW Format = "panasonic-raw"
	RWL          Format = "rwl"
	DNG          Format = "dng"
	CR2          Format = "cr2"
	CR3          Format = "cr3"
	NEF          Format = "nef"
	ARW          Format = "arw"
	RAF          Format = "raf"
	ORF          Format = "orf"
	PEF          Format = "pef"
	SRW          Format = "srw"
	TIFF         Format = "tiff"
)

// Support describes whether the identified camera is a decode candidate.
type Support uint8

const (
	RecognizedOnly Support = iota
	SupportedCandidate
)

// Detection describes the evidence obtained by probing file content.
type Detection struct {
	Format      Format
	Make, Model string
	Support     Support
}

type identified struct {
	Detection
	reader *tiff.Reader
	root   tiff.Directory
}

func identify(source tiff.Source, limit uint64) (identified, error) {
	var prefix [16]byte
	header := prefix[:min(source.Size, uint64(len(prefix)))]
	found := identified{Detection: Detection{Format: Unknown}}
	if err := source.ReadAt(header, 0); err != nil {
		return found, err
	}
	if len(header) >= 4 {
		switch string(header[:4]) {
		case "IIU\x00":
			return identifyTIFF(source, header, binary.LittleEndian, RW2, limit)
		case "II*\x00", "MM\x00*":
			order := tiffOrder(header)
			return identifyTIFF(source, header, order, TIFF, limit)
		case "IIRO", "IIRS", "MMOR":
			return identifyTIFF(source, header, tiffOrder(header), ORF, limit)
		}
	}
	if string(header) == "FUJIFILMCCD-RAW " {
		detection, err := identifyRAF(source)
		return identified{Detection: detection}, err
	}
	// Most ISO BMFF images start with an ftyp box.
	if len(header) >= 8 && string(header[4:8]) == "ftyp" {
		detection, err := identifyBMFF(source, header)
		return identified{Detection: detection}, err
	}
	return found, nil
}

func tiffOrder(header []byte) binary.ByteOrder {
	if header[0] == 'M' {
		return binary.BigEndian
	}
	return binary.LittleEndian
}

func identifyTIFF(source tiff.Source, header []byte, order binary.ByteOrder, format Format, limit uint64) (identified, error) {
	found := identified{Detection: Detection{Format: format}}
	if len(header) < 8 {
		return found, fmt.Errorf("%w: incomplete %s header", ErrCorrupt, format)
	}
	first := order.Uint32(header[4:8])
	var rawIFD uint32
	if format == TIFF && len(header) >= 10 && string(header[8:10]) == "CR" {
		if len(header) < 16 || header[10] != 2 || header[11] != 0 || first < 16 {
			return found, fmt.Errorf("%w: invalid CR2 header", ErrCorrupt)
		}
		found.Format = CR2
		rawIFD = order.Uint32(header[12:16])
		if rawIFD < 16 || !source.Contains(uint64(rawIFD), 6) {
			return found, fmt.Errorf("%w: invalid CR2 RAW IFD offset %d", ErrCorrupt, rawIFD)
		}
	}
	if first < 8 {
		return found, fmt.Errorf("%w: invalid %s IFD offset %d", ErrCorrupt, found.Format, first)
	}
	reader := tiff.New(source, order, limit)
	if found.Format == RW2 {
		var root tiff.Directory
		if err := reader.ImageDirectories(first, func(dir tiff.Directory) error {
			if root.Entries == nil {
				root = dir
			}
			return nil
		}); err != nil {
			return found, err
		}
		found.reader, found.root = reader, root
		if err := readIdentity(reader, root, &found.Detection); err != nil {
			return found, err
		}
		width, _ := reader.Uint(root.Entries[tagWidth])
		height, _ := reader.Uint(root.Entries[tagHeight])
		if width == 0 || height == 0 {
			return found, fmt.Errorf("%w: invalid Panasonic sensor dimensions %dx%d", ErrCorrupt, width, height)
		}
		rawOffset, hasRawOffset := reader.Uint(root.Entries[tagRawOffset])
		if strings.EqualFold(found.Make, "Panasonic") {
			// The observed version 0200 layout describes the payload with TIFF strips.
			if version := root.Entries[tagRawVersion]; !hasRawOffset && version.Count == 4 {
				text, err := reader.Text(version)
				if err != nil {
					return found, err
				}
				if text == "0200" && hasRawStrip(reader, root) {
					found.Format = PanasonicRAW
				}
			}
			if found.Format == RW2 && lxCamera(found.Model) {
				found.Support = SupportedCandidate
			}
		} else if found.Model != "" && hasRawOffset && rawOffset >= 8 && source.Contains(uint64(rawOffset), 1) {
			makeName := strings.ToUpper(found.Make)
			rawFormat, _ := reader.Uint(root.Entries[tagRawFormat])
			if (makeName == "LEICA" || makeName == "LEICA CAMERA AG") && rawFormat != 0 {
				found.Format = RWL
			}
		}
		return found, nil
	}
	err := classifyTIFF(reader, first, rawIFD, &found.Detection)
	return found, err
}

func readIdentity(reader *tiff.Reader, dir tiff.Directory, detection *Detection) error {
	var err error
	if detection.Make == "" {
		detection.Make, err = reader.Text(dir.Entries[0x010f])
		if err != nil {
			return fmt.Errorf("TIFF make: %w", err)
		}
	}
	if detection.Model == "" {
		detection.Model, err = reader.Text(dir.Entries[0x0110])
		if err != nil {
			return fmt.Errorf("TIFF model: %w", err)
		}
	}
	return nil
}

func classifyTIFF(reader *tiff.Reader, first, rawIFD uint32, detection *Detection) error {
	vendors := make(map[Format]bool)
	dng := false
	samsungCFA := false
	err := reader.ImageDirectories(first, func(dir tiff.Directory) error {
		if err := readIdentity(reader, dir, detection); err != nil {
			return err
		}
		if version := dir.Entries[0xc612]; version.Type == 1 && version.Count == 4 {
			data, err := reader.Bytes(version)
			if err != nil {
				return err
			}
			dng = dng || data[0] != 0
		}
		compression, _ := reader.Uint(dir.Entries[0x0103])
		switch compression {
		case 34713:
			vendors[NEF] = true
		case 32766, 32767:
			vendors[ARW] = true
		case 65535:
			vendors[PEF] = true
		case 32770, 32772:
			vendors[SRW] = true
		case 32773:
			// This value is also standard TIFF PackBits. Require Bayer
			// structure in addition to the known Samsung model below.
			samsungCFA = samsungCFA || hasSamsungCFA(reader, dir)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if rawIFD != 0 && !reader.Visited(rawIFD) {
		if _, err := reader.Directory(rawIFD); err != nil {
			return err
		}
	}
	if detection.Format != TIFF {
		return nil
	}
	if dng {
		detection.Format = DNG
		return nil
	}
	makeName := strings.ToUpper(detection.Make)
	switch {
	case vendors[NEF] && strings.HasPrefix(makeName, "NIKON"):
		detection.Format = NEF
	case vendors[ARW] && makeName == "SONY":
		detection.Format = ARW
	case vendors[PEF] && (strings.HasPrefix(makeName, "PENTAX") || strings.HasPrefix(makeName, "RICOH")):
		detection.Format = PEF
	case strings.HasPrefix(makeName, "SAMSUNG") && (vendors[SRW] || (samsungCFA && samsungSRWV2Model(detection.Model))):
		detection.Format = SRW
	}
	return nil
}

func hasRawStrip(reader *tiff.Reader, dir tiff.Directory) bool {
	offset, validOffset := reader.Uint(dir.Entries[0x0111])
	count, validCount := reader.Uint(dir.Entries[0x0117])
	return validOffset && validCount && offset >= 8 && count != 0 && reader.Contains(uint64(offset), uint64(count))
}

func hasSamsungCFA(reader *tiff.Reader, dir tiff.Directory) bool {
	bits, _ := reader.Uint(dir.Entries[0x0102])
	repeat, pattern := dir.Entries[0x828d], dir.Entries[0x828e]
	return (bits == 12 || bits == 14) && repeat.Type == 3 && repeat.Count == 2 &&
		pattern.Type == 1 && pattern.Count == 4 && hasRawStrip(reader, dir)
}

func samsungSRWV2Model(model string) bool {
	switch strings.ToUpper(model) {
	case "NX1", "NX500":
		return true
	default:
		return false
	}
}

func identifyRAF(source tiff.Source) (Detection, error) {
	found := Detection{Format: RAF, Make: "FUJIFILM"}
	var header [108]byte
	if err := source.ReadAt(header[:], 0); err != nil {
		return found, err
	}
	model, _, _ := strings.Cut(string(header[28:60]), "\x00")
	found.Model = strings.TrimSpace(model)
	for i := 84; i < len(header); i += 8 {
		offset := uint64(binary.BigEndian.Uint32(header[i:]))
		length := uint64(binary.BigEndian.Uint32(header[i+4:]))
		if offset < uint64(len(header)) || length == 0 || !source.Contains(offset, length) {
			return found, fmt.Errorf("%w: invalid RAF section at %d (%d bytes)", ErrCorrupt, offset, length)
		}
	}
	return found, nil
}

func identifyBMFF(source tiff.Source, header []byte) (Detection, error) {
	unknown := Detection{Format: Unknown}
	canon := Detection{Format: CR3, Make: "Canon"}
	length := uint64(binary.BigEndian.Uint32(header))
	var start uint64 = 8
	switch length {
	case 0:
		length = source.Size
	case 1:
		if len(header) < 16 {
			return unknown, nil
		}
		length, start = binary.BigEndian.Uint64(header[8:]), 16
	}
	var brands [4096]byte
	isCanon := func(brand []byte) bool {
		return string(brand) == "crx "
	}
	var major [4]byte
	if !source.Contains(start, 4) {
		return unknown, nil
	}
	if err := source.ReadAt(major[:], start); err != nil {
		return unknown, err
	}
	if length < start+8 || (length-start)%4 != 0 || length > source.Size {
		if isCanon(major[:]) {
			return canon, fmt.Errorf("%w: invalid CR3 ftyp box length %d", ErrCorrupt, length)
		}
		return unknown, nil
	}
	if isCanon(major[:]) {
		return canon, nil
	}
	brandBytes := min(length-start-8, uint64(len(brands)))
	if err := source.ReadAt(brands[:brandBytes], start+8); err != nil {
		return unknown, err
	}
	for i := uint64(0); i < brandBytes; i += 4 {
		if isCanon(brands[i : i+4]) {
			return canon, nil
		}
	}
	return unknown, nil
}
