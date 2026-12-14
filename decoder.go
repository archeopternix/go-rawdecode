// Package rawdecode identifies camera RAW files and decodes supported files
// into native sensor samples and typed metadata.
package rawdecode

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/archeopternix/go-rawdecode/internal/tiff"
)

const (
	defaultMaxPixels        = 100_000_000
	defaultMaxMetadataBytes = 16 << 20
	defaultMaxPreviewBytes  = 64 << 20
)

// Options bounds work per call. Zero limits use the defaults documented below.
type Options struct {
	MaxPixels        uint64 // Default 100 million sensor sites.
	MaxMetadataBytes int64  // Default 16 MiB.
	MaxPreviewBytes  int64  // Default 64 MiB.
	IncludePreview   bool   // Decode may return the embedded JPEG.
}

// Result holds owned slices. Samples contain one native value per sensor site,
// in row-major order. PreviewJPEG is present only when requested and available.
type Result struct {
	Info        Info
	Samples     []uint16
	PreviewJPEG []byte
}

func (opts Options) normalized() (Options, error) {
	if opts.MaxMetadataBytes < 0 || opts.MaxPreviewBytes < 0 {
		return Options{}, fmt.Errorf("%w: negative byte limit", ErrInvalidOptions)
	}
	if opts.MaxPixels == 0 {
		opts.MaxPixels = defaultMaxPixels
	}
	if opts.MaxMetadataBytes == 0 {
		opts.MaxMetadataBytes = defaultMaxMetadataBytes
	}
	if opts.MaxPreviewBytes == 0 {
		opts.MaxPreviewBytes = defaultMaxPreviewBytes
	}
	return opts, nil
}

func newSource(ctx context.Context, r io.ReaderAt, size int64) (tiff.Source, error) {
	if ctx == nil || r == nil || size < 0 {
		return tiff.Source{}, fmt.Errorf("%w: expected a context, a reader and a nonnegative size", ErrInvalidOptions)
	}
	if err := ctx.Err(); err != nil {
		return tiff.Source{}, err
	}
	return tiff.Source{Context: ctx, Reader: r, Size: uint64(size)}, nil
}

// Detect identifies the format from content. Unknown content is a successful
// probe with Format set to Unknown. The caller retains ownership of r.
func Detect(ctx context.Context, r io.ReaderAt, size int64) (Detection, error) {
	source, err := newSource(ctx, r, size)
	if err != nil {
		return Detection{Format: Unknown}, err
	}
	found, err := identify(source, defaultMaxMetadataBytes)
	return found.Detection, err
}

// DetectFile opens path read-only and probes its content.
func DetectFile(ctx context.Context, path string) (Detection, error) {
	return readFile(ctx, path, Detection{Format: Unknown}, Detect)
}

// ReadMetadata reads identification and supported metadata without decoding samples.
func ReadMetadata(ctx context.Context, r io.ReaderAt, size int64, opts Options) (Info, error) {
	info, _, _, err := inspect(ctx, r, size, opts)
	return info, err
}

// ReadMetadataFile opens path read-only and reads its metadata.
func ReadMetadataFile(ctx context.Context, path string, opts Options) (Info, error) {
	return readFile(ctx, path, Info{}, func(ctx context.Context, r io.ReaderAt, size int64) (Info, error) {
		return ReadMetadata(ctx, r, size, opts)
	})
}

// Decode returns the original sensor mosaic. The caller retains ownership of r.
func Decode(ctx context.Context, r io.ReaderAt, size int64, opts Options) (*Result, error) {
	info, candidate, opts, err := inspect(ctx, r, size, opts)
	if err != nil {
		return nil, err
	}
	samples, err := candidate.decode(info)
	if err != nil {
		return nil, err
	}
	var preview []byte
	if opts.IncludePreview {
		preview = candidate.previewJPEG(opts.MaxPreviewBytes, &info)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &Result{Info: info, Samples: samples, PreviewJPEG: preview}, nil
}

// DecodeFile opens path read-only and decodes its sensor mosaic.
func DecodeFile(ctx context.Context, path string, opts Options) (*Result, error) {
	return readFile(ctx, path, nil, func(ctx context.Context, r io.ReaderAt, size int64) (*Result, error) {
		return Decode(ctx, r, size, opts)
	})
}

func inspect(ctx context.Context, r io.ReaderAt, size int64, opts Options) (Info, rw2File, Options, error) {
	var info Info
	var camera rw2File
	source, err := newSource(ctx, r, size)
	if err != nil {
		return info, camera, opts, err
	}
	opts, err = opts.normalized()
	if err != nil {
		return info, camera, opts, err
	}
	found, err := identify(source, uint64(opts.MaxMetadataBytes))
	info.Detection = found.Detection
	if err != nil {
		return info, camera, opts, err
	}
	switch found.Format {
	case Unknown:
		return info, camera, opts, ErrUnknownFormat
	case RW2, PanasonicRAW, RWL:
		camera, err = readRW2(found, opts, &info)
		if err == nil {
			err = ctx.Err()
		}
		return info, camera, opts, err
	default:
		return info, camera, opts, fmt.Errorf("%w: %s", ErrUnsupportedFormat, found.Format)
	}
}

func readFile[T any](ctx context.Context, path string, fallback T, read func(context.Context, io.ReaderAt, int64) (T, error)) (T, error) {
	if ctx == nil {
		return fallback, fmt.Errorf("%w: nil context", ErrInvalidOptions)
	}
	if err := ctx.Err(); err != nil {
		return fallback, err
	}
	f, err := os.Open(path)
	if err != nil {
		return fallback, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fallback, err
	}
	return read(ctx, f, info.Size())
}
