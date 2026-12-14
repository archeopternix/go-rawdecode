package rawdecode

import (
	"errors"

	"github.com/archeopternix/go-rawdecode/internal/tiff"
)

// Error classifications can be checked with errors.Is.
var (
	ErrUnknownFormat          = errors.New("unknown RAW format")
	ErrUnsupportedFormat      = errors.New("unsupported RAW format")
	ErrUnsupportedCamera      = errors.New("unsupported RAW camera")
	ErrUnsupportedCompression = errors.New("unsupported RAW compression")
	ErrCorrupt                = tiff.ErrCorrupt
	ErrLimit                  = tiff.ErrLimit
	ErrInvalidOptions         = errors.New("invalid RAW decoder options")
)
