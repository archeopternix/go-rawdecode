// Package rw2 implements the verified Panasonic RW2 sensor encoding.
package rw2

import (
	"fmt"

	"github.com/archeopternix/go-rawdecode/internal/tiff"
)

const (
	v4BlockBytes    = 0x4000
	v4SectionSplit  = 0x1ff8
	v4PacketBytes   = 16
	v4PacketSamples = 14
)

// DecodeV4 decodes the 12-bit split-block variant of Panasonic RawFormat 4.
func DecodeV4(source *tiff.Reader, offset uint64, width, height int) ([]uint16, error) {
	if width <= 0 || height <= 0 || width%v4PacketSamples != 0 {
		return nil, fmt.Errorf("%w: invalid RW2 V4 dimensions %dx%d", tiff.ErrCorrupt, width, height)
	}
	count := width * height
	packetCount := uint64(count / v4PacketSamples)
	blocks := (packetCount*v4PacketBytes + v4BlockBytes - 1) / v4BlockBytes
	length := blocks * v4BlockBytes
	if !source.Contains(offset, length) {
		return nil, fmt.Errorf("%w: incomplete RW2 V4 payload at offset %d", tiff.ErrCorrupt, offset)
	}
	if source.MetadataOverlaps(offset, length) {
		return nil, fmt.Errorf("%w: RW2 V4 payload at offset %d overlaps metadata", tiff.ErrCorrupt, offset)
	}

	samples := make([]uint16, count)
	remaining := samples
	var block [v4BlockBytes]byte
	const secondSectionBytes = v4BlockBytes - v4SectionSplit
	for blockIndex := uint64(0); blockIndex < blocks; blockIndex++ {
		start := offset + blockIndex*v4BlockBytes
		// The second physical section comes first in logical packet order.
		if err := source.ReadAt(block[secondSectionBytes:], start); err != nil {
			return nil, err
		}
		if err := source.ReadAt(block[:secondSectionBytes], start+v4SectionSplit); err != nil {
			return nil, err
		}
		for pos := 0; pos < len(block) && len(remaining) != 0; pos += v4PacketBytes {
			if err := decodeV4Packet(block[pos:pos+v4PacketBytes], remaining[:v4PacketSamples]); err != nil {
				return nil, fmt.Errorf("RW2 V4 block at %d, logical packet %d: %w", start, pos/v4PacketBytes, err)
			}
			remaining = remaining[v4PacketSamples:]
		}
	}
	return samples, nil
}

type packetBits struct {
	packet []byte
	used   int
}

func (b *packetBits) take(n int) int {
	// Each 16-byte packet is read most significant bit first, from its last
	// byte to its first. The layout consumes 14 eight-bit codes, four
	// two-bit shifts and one four-bit suffix per predictor.
	index := len(b.packet) - 1 - b.used/8
	shift := 16 - b.used%8 - n
	value := uint16(b.packet[index]) << 8
	if shift < 8 {
		value |= uint16(b.packet[index-1])
	}
	b.used += n
	return int(value>>shift) & ((1 << n) - 1)
}

func decodeV4Packet(packet []byte, output []uint16) error {
	bits := packetBits{packet: packet}
	var predictor [2]int
	var seeded [2]bool
	shift := 0
	for i := range output {
		if i%3 == 2 {
			shift = [...]int{0, 1, 2, 4}[bits.take(2)]
		}
		lane := i % 2
		code := bits.take(8)
		switch {
		case !seeded[lane]:
			if code != 0 || i >= 12 {
				predictor[lane] = code<<4 | bits.take(4)
				seeded[lane] = true
			}
		case code != 0:
			base := predictor[lane] - (128 << shift)
			if base < 0 || shift == 4 {
				base &= (1 << shift) - 1
			}
			predictor[lane] = base + (code << shift)
		}
		if predictor[lane] > 4095 {
			return fmt.Errorf("%w: V4 sample %d out of 12-bit range (%d)", tiff.ErrCorrupt, i, predictor[lane])
		}
		output[i] = uint16(predictor[lane])
	}
	return nil
}
