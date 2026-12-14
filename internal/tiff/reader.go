// Package tiff reads bounded classic TIFF directories and related RAW containers.
package tiff

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

var (
	ErrCorrupt = errors.New("corrupt RAW container")
	ErrLimit   = errors.New("RAW resource limit exceeded")
)

const (
	maxDirectories = 64
	maxEntries     = 4096
	maxDepth       = 16
)

// Source is a read-only, file-relative view.
type Source struct {
	Context context.Context
	Reader  io.ReaderAt
	Size    uint64
}

func (s Source) Contains(offset, length uint64) bool {
	return offset <= s.Size && length <= s.Size-offset
}

func (s Source) ReadAt(buf []byte, offset uint64) error {
	if err := s.Context.Err(); err != nil {
		return err
	}
	if !s.Contains(offset, uint64(len(buf))) {
		return fmt.Errorf("%w: %d bytes at offset %d outside file", ErrCorrupt, len(buf), offset)
	}
	if len(buf) == 0 {
		return nil
	}
	n, err := s.Reader.ReadAt(buf, int64(offset))
	if ctxErr := s.Context.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return fmt.Errorf("read at offset %d: %w", offset, err)
	}
	if n != len(buf) {
		return fmt.Errorf("%w: short read at offset %d: %w", ErrCorrupt, offset, io.ErrUnexpectedEOF)
	}
	return nil
}

type Reader struct {
	Source
	Order     binary.ByteOrder
	remaining uint64
	metadata  []metadataRange
	seen      map[uint32]bool
}

type metadataRange struct{ start, end uint64 }

func New(source Source, order binary.ByteOrder, metadataLimit uint64) *Reader {
	return &Reader{Source: source, Order: order, remaining: metadataLimit, seen: make(map[uint32]bool)}
}

// MetadataOverlaps reports whether a validated, nonempty file span overlaps
// a directory or an out-of-line metadata value read so far.
func (r *Reader) MetadataOverlaps(offset, length uint64) bool {
	end := offset + length
	for _, span := range r.metadata {
		if offset < span.end && span.start < end {
			return true
		}
	}
	return false
}

func (r *Reader) Visited(offset uint32) bool {
	return r.seen[offset]
}

type Directory struct {
	Entries map[uint16]Entry
	Next    uint32
}

type Entry struct {
	Type  uint16
	Count uint32
	field [4]byte
}

func (r *Reader) reserve(size uint64) error {
	if size > r.remaining {
		return fmt.Errorf("%w: TIFF metadata bytes", ErrLimit)
	}
	r.remaining -= size
	return nil
}

func (r *Reader) Directory(offset uint32) (Directory, error) {
	var dir Directory
	start := uint64(offset)
	if offset < 8 || r.seen[offset] {
		return dir, fmt.Errorf("%w: invalid or repeated IFD offset %d", ErrCorrupt, offset)
	}
	if len(r.seen) >= maxDirectories {
		return dir, fmt.Errorf("%w: more than %d TIFF directories", ErrLimit, maxDirectories)
	}
	var countBytes [2]byte
	if err := r.reserve(2); err != nil {
		return dir, err
	}
	if err := r.ReadAt(countBytes[:], start); err != nil {
		return dir, err
	}
	count := int(r.Order.Uint16(countBytes[:]))
	if count > maxEntries {
		return dir, fmt.Errorf("%w: %d entries at IFD offset %d", ErrLimit, count, offset)
	}
	length := uint64(count*12 + 4)
	if !r.Contains(start+2, length) {
		return dir, fmt.Errorf("%w: incomplete IFD at offset %d", ErrCorrupt, offset)
	}
	if err := r.reserve(length); err != nil {
		return dir, err
	}
	data := make([]byte, int(length))
	if err := r.ReadAt(data, start+2); err != nil {
		return dir, err
	}
	r.seen[offset] = true
	r.metadata = append(r.metadata, metadataRange{start, start + 2 + length})
	dir.Entries = make(map[uint16]Entry, count)
	for i := 0; i < count; i++ {
		field := data[i*12 : (i+1)*12]
		tag := r.Order.Uint16(field)
		if _, exists := dir.Entries[tag]; exists {
			return Directory{}, fmt.Errorf("%w: duplicate TIFF tag %#04x in IFD at %d", ErrCorrupt, tag, offset)
		}
		dir.Entries[tag] = Entry{r.Order.Uint16(field[2:]), r.Order.Uint32(field[4:]), [4]byte(field[8:])}
	}
	dir.Next = r.Order.Uint32(data[count*12:])
	return dir, nil
}

// ImageDirectories visits the main, next and SubIFD image directories.
func (r *Reader) ImageDirectories(first uint32, visit func(Directory) error) error {
	return r.walk(first, 0, visit)
}

func (r *Reader) walk(offset uint32, depth int, visit func(Directory) error) error {
	if depth >= maxDepth {
		return fmt.Errorf("%w: TIFF SubIFD depth", ErrLimit)
	}
	for offset != 0 {
		dir, err := r.Directory(offset)
		if err != nil {
			return err
		}
		if err := visit(dir); err != nil {
			return err
		}
		if entry, ok := dir.Entries[0x014a]; ok {
			if (entry.Type != 4 && entry.Type != 13) || entry.Count == 0 {
				return fmt.Errorf("%w: invalid SubIFD field at %d", ErrCorrupt, offset)
			}
			if entry.Count > maxDirectories {
				return fmt.Errorf("%w: TIFF SubIFD count", ErrLimit)
			}
			data, err := r.Bytes(entry)
			if err != nil {
				return err
			}
			for i := 0; i < len(data); i += 4 {
				if err := r.walk(r.Order.Uint32(data[i:]), depth+1, visit); err != nil {
					return err
				}
			}
		}
		offset = dir.Next
	}
	return nil
}

func (e Entry) byteCount() uint64 {
	switch e.Type {
	case 1, 2, 6, 7:
		return uint64(e.Count)
	case 3, 8:
		return 2 * uint64(e.Count)
	case 4, 9, 11, 13:
		return 4 * uint64(e.Count)
	case 5, 10, 12:
		return 8 * uint64(e.Count)
	default:
		return 0
	}
}

func (r *Reader) Span(e Entry) (offset, length uint64, external bool) {
	length = e.byteCount()
	if length <= 4 {
		return 0, length, false
	}
	return uint64(r.Order.Uint32(e.field[:])), length, true
}

func (r *Reader) Bytes(e Entry) ([]byte, error) {
	offset, length, external := r.Span(e)
	if !external {
		return e.field[:length], nil
	}
	if offset < 8 || !r.Contains(offset, length) {
		return nil, fmt.Errorf("%w: invalid TIFF value at offset %d (%d bytes)", ErrCorrupt, offset, length)
	}
	if length > uint64(^uint(0)>>1) {
		return nil, fmt.Errorf("%w: TIFF value too large", ErrLimit)
	}
	if err := r.reserve(length); err != nil {
		return nil, err
	}
	data := make([]byte, int(length))
	if err := r.ReadAt(data, offset); err != nil {
		return nil, err
	}
	r.metadata = append(r.metadata, metadataRange{offset, offset + length})
	return data, nil
}

func (r *Reader) Uint(e Entry) (uint32, bool) {
	if e.Count != 1 {
		return 0, false
	}
	switch e.Type {
	case 3:
		return uint32(r.Order.Uint16(e.field[:])), true
	case 4, 13:
		return r.Order.Uint32(e.field[:]), true
	default:
		return 0, false
	}
}

func (r *Reader) Text(e Entry) (string, error) {
	if e.Type != 2 && e.Type != 7 {
		return "", nil
	}
	data, err := r.Bytes(e)
	if err != nil {
		return "", err
	}
	value, _, _ := strings.Cut(string(data), "\x00")
	return strings.TrimSpace(value), nil
}

func (r *Reader) Rational(e Entry) (float64, error) {
	if e.Type != 5 || e.Count != 1 {
		return 0, nil
	}
	data, err := r.Bytes(e)
	if err != nil {
		return 0, err
	}
	denominator := r.Order.Uint32(data[4:])
	if denominator == 0 {
		return 0, nil
	}
	return float64(r.Order.Uint32(data)) / float64(denominator), nil
}
