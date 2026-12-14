# go-rawdecode — Codex implementation specification
Version 1.0 | 2026-12-14 | Decoder only

See [RW2 format and validation](rw2-format.md) for the implemented variant,
sample comparisons, and current coverage.

## 1. Mission and boundaries
Build a standalone, idiomatic Go module `github.com/archeopternix/go-rawdecode` with package `rawdecode` that identifies camera RAW formats from file content and decodes Panasonic RW2 into original sensor samples and typed metadata. First release targets Panasonic DMC-LX10, DMC-LX15 and DMC-LX9. Expand Panasonic coverage only after sample-based validation. Recognition of other formats does not imply decoding support.

No GUI, CLI, PNG export, demosaicing, white balance application, exposure adjustment, denoising, geometric corrections, AI, filter pipeline or modifications to pcdgopng in this delivery. Do not register with image.RegisterFormat: a Bayer mosaic is not a developed RGB image. Never substitute an embedded JPEG for sensor data.

Use Go 1.27.3 to align with the inspected consumer. Pure Go, CGO_ENABLED=0, no subprocesses, native DLLs, WASM or Python at runtime. Prefer standard library, concrete structs and small functions; no reflection, DI, dynamic plugins or global mutable registry. Follow repository AGENTS.md. Do not create unit or integration tests without explicit authorization; validation activities below are manual acceptance procedures, not instructions to add test files.

Proposed license GPL-2.0-only to align with pcdgopng, subject to owner approval and provenance audit. Do not copy incompatible GPL-3-only or LGPL code into this module; even reference implementation data and camera tables require license review. Record sources, versions and notices. Independently implement format facts when license compatibility is unclear.

## 2. Package structure

```text
go-rawdecode/
  go.mod
  LICENSE
  NOTICE
  README.md
  format.go         # Format, detection and support status
  decoder.go        # public entry points, validation, dispatch
  sensor.go         # sensor buffer, CFA and calibration types
  metadata.go       # typed metadata
  errors.go         # error classification
  internal/tiff/    # bounded TIFF-like reader, directory traversal
  rw2.go            # Panasonic tag, metadata and payload interpretation
  internal/rw2/     # Panasonic sensor compression decoder
  docs/             # format notes, support matrix, provenance
```

Avoid cyclic dependencies: internal packages return their own minimal parsed structures; root maps those into public types. Alternatively keep RW2 dispatch in root if that removes redundant data types. No generic decoder interface until a second decoder needs one. A switch on Format is sufficient.

## 3. Public API contract

```go
package rawdecode

import (
    "context"
    "image"
    "io"
)

type Format string
const (
    Unknown Format = "unknown"
    RW2 Format = "rw2"
    PanasonicRAW Format = "panasonic-raw"
    RWL Format = "rwl"
    DNG Format = "dng"
    CR2 Format = "cr2"
    CR3 Format = "cr3"
    NEF Format = "nef"
    ARW Format = "arw"
    RAF Format = "raf"
    ORF Format = "orf"
    PEF Format = "pef"
    SRW Format = "srw"
    TIFF Format = "tiff"
)

type Support uint8
const (
    RecognizedOnly Support = iota
    SupportedCandidate
)

type Detection struct {
    Format Format
    Make, Model string
    Support Support
}

type Options struct {
    MaxPixels uint64  // zero: default 100 million
    MaxMetadataBytes int64 // zero: default 16 MiB
    MaxPreviewBytes int64 // zero: default 64 MiB
    IncludePreview bool
}

type Channel uint8
const (
    Red Channel = iota + 1
    Green
    Blue
)

type CFA struct {
    Width, Height int
    Pattern []Channel // row-major, origin at sensor (0,0)
}

type SensorInfo struct {
    Width, Height int
    BitsPerSample uint8
    ActiveArea image.Rectangle // half-open, sensor coordinates
    ActiveAreaKnown bool
    CFA CFA
    BlackLevels, WhiteLevels []uint16 // per CFA position if known
    WhiteBalance []float64 // per CFA position, green-normalized if known
}

type Metadata struct {
    Make, Model, Lens string
    Orientation uint16 // EXIF 1..8; 0 unknown
    ISO uint32
    ExposureSeconds, Aperture, FocalLengthMM float64
    CaptureTimeOriginal string // preserve timezone-less EXIF text
    CaptureOffset string
    Compression uint32
    RawVersion string
}

type Info struct {
    Detection Detection
    Sensor SensorInfo
    Metadata Metadata
    Warnings []string
}

type Result struct {
    Info Info
    Samples []uint16 // one unscaled sample per sensor site, row-major
    PreviewJPEG []byte // optional embedded JPEG, never sensor output
}

func Detect(ctx context.Context, r io.ReaderAt, size int64) (Detection, error)
func DetectFile(ctx context.Context, path string) (Detection, error)
func ReadMetadata(ctx context.Context, r io.ReaderAt, size int64, opts Options) (Info, error)
func ReadMetadataFile(ctx context.Context, path string, opts Options) (Info, error)
func Decode(ctx context.Context, r io.ReaderAt, size int64, opts Options) (*Result, error)
func DecodeFile(ctx context.Context, path string, opts Options) (*Result, error)
```

File wrappers open read-only, stat, defer close, and call ReaderAt variants. Caller owns supplied reader; do not close or retain it. `Decode` is synchronous and context-aware; callers may schedule goroutines. Return owned slices, immutable by convention, no shared buffers. Zero options yield safe defaults. Negative limits invalid. Detect returns Unknown for unrecognized content, typed corruption for a recognized but invalid header; RecognizedOnly is not an error until Decode. SupportedCandidate means dispatch is available for the identified model, not that every file is guaranteed supported. ReadMetadata does not decompress pixels; other formats may return detection plus ErrUnsupportedFormat. No partial sensor result on failure. Preserve native code values; no stretching to 16 bits, no black subtraction, crop or rotation. Missing calibration stays nil, never invented. ActiveAreaKnown distinguishes unknown crop; use full bounds only as explicit fallback for consumers. Validate pattern phase if a later consumer crops. Unknown or invalid mandatory CFA is an error for supported Bayer decode. Document exact calibration semantics and warnings.

Future formats may require multi-plane, non-Bayer, or linear RAW; do not claim current Result supports them. Evolve API explicitly before implementing them.

## 4. Format identification

Use bounded header reads, then structural evidence. Extension is a hint for applications, not a decoding decision. Implement recognition only with documented evidence; ambiguous TIFF-derived files remain TIFF or Unknown rather than being guessed from make alone.

| Format | Evidence | v1 |
|---|---|---|
| Panasonic RW2 / older RAW / Leica RWL | TIFF-like Panasonic magic (little-endian 0x55), validated IFD and make/model/version; shared container may not permit unique subtype identification | RW2 decode for validated LX family; shared variants recognized where distinguishable |
| DNG | TIFF structure and DNGVersion tag in valid directory | recognition |
| Canon CR2 | TIFF header plus CR2 marker at offset 8 and valid structure | recognition |
| Canon CR3 | bounded ISO BMFF box parsing, Canon CR3 brand evidence | recognition |
| Nikon NEF, Sony ARW, Pentax PEF, Samsung SRW | TIFF plus manufacturer and RAW-specific structural/tag evidence | recognition when unambiguous |
| Fujifilm RAF | Fujifilm RAW signature and valid header | recognition |
| Olympus ORF | documented ORF header variants and valid offsets | recognition |
| Generic TIFF, JPEG, PNG, HEIF | do not classify as camera RAW without positive evidence | no decode |

Do not label Leica RWL or legacy Panasonic RAW by filename alone; return RW2 family if subtype cannot be proven. Document exact detection evidence and unsupported variants. Inspect DNG before vendor-based TIFF classification. Do not treat all BMFF files as CR3. Read only bounded metadata, never scan complete files for arbitrary strings. Add new recognition functions without changing existing contracts. Unknown/ambiguous is preferable to false positives.

## 5. Panasonic implementation

### 5.1 Container and tag parsing
Panasonic uses TIFF-like directories with a different version marker (commonly `49 49 55 00`). Parse byte order, first directory offset, entry count, type, count, inline values versus referenced payloads, and next/sub-directory offsets. Use uint64 checked arithmetic before converting to int or int64. Respect the format-specific offset base. Never assume a standard TIFF decoder understands Panasonic tags. Bound visited directories (e.g. 64), entries (e.g. 4096 per IFD), recursion (e.g. 16), metadata bytes and preview size; detect cycles. Do not load entire source into memory.

Initial tag map to verify against current documentation and real files: sensor width/height 0x0002/0x0003; borders 0x0004–0x0007; CFA 0x0009; bit depth 0x000a; compression 0x000b; black levels 0x001c–0x001e; WB levels 0x0024–0x0026; preview 0x002e; make/model 0x010f/0x0110; orientation 0x0112; strip offsets/counts 0x0111/0x0117; RAW offset 0x0118; EXIF pointer 0x8769. Values and meanings can vary by generation; confirm crop boundary convention and offset rules. CFA code 1/2/3/4 corresponds to RGGB/GRBG/GBRG/BGGR as documented; do not hardcode BGGR. Validate against sample and preserve original sensor phase. Read EXIF exposure and capture data, preserve unknown timezone rather than assigning UTC. White levels are not necessarily (1<<bits)-1; distinguish documented saturation from linearity limit. Do not interpret undocumented tags as known values.

### 5.2 Compression dispatch and implementation gate
Panasonic compression identifiers include 34316, 34826, 34828 and 34830 in public tag documentation. They are not sufficient by themselves to determine every bitstream revision. Before writing decompression code, inspect actual LX10/LX15/LX9 RAW headers and the reference decoder dispatch for matching model, RAW version, compression, payload offsets, packing and bit depth. Record the evidence in docs/rw2-format.md. A genuine LX-family RW2 sample is mandatory to claim support. If unavailable, implement parser/probe and return ErrUnsupportedCompression until verified; do not fabricate a codec mapping.

Implement only verified LX variant(s) first, with a specific internal function per encoding. Derive block layout, bit ordering, predictor resets, signed delta handling, row/block alignment, payload padding and tail behavior from documented format facts or compatible references. Keep bitreader bounded and explicit. Validate sample range, exact sample count and complete rows; legal padding must be documented. Unsupported generation returns typed error including model, compression and RAW version. Never route a newer compression to a legacy decoder speculatively. Add older unpacked/packed Panasonic or newer compressed variants only after obtaining relevant samples. No claim of broad RW2 support until support matrix is proven.

### 5.3 Metadata and calibration
Preserve full sensor dimensions including masked borders where encoded, active rectangle, original orientation, native bit depth, CFA, black/white levels and as-shot gains. Map channel calibration to CFA sites only when justified; two green sites may have independent levels. Do not derive camera color matrices or lens profiles without provenance. Optional missing metadata generates warnings if relevant, not invented defaults. For preview extraction, validate offset/length and JPEG structure, return bytes only on explicit request; corrupt optional preview generates warning without substituting it for RAW.

## 6. Reliability and performance

Provide sentinel errors ErrUnknownFormat, ErrUnsupportedFormat, ErrUnsupportedCamera, ErrUnsupportedCompression, ErrCorrupt, ErrLimit, ErrInvalidOptions. Wrap using %w and add format, tag, block or offset diagnostics. Preserve context cancellation/deadline errors. Check context at entry, each directory and block/row loop; cancellation is cooperative and cannot interrupt arbitrary blocking ReaderAt. No background goroutine or unbounded queue. Check width*height and byte size for overflow and limits before allocation. Allocate one uint16 raster, reuse small scratch buffers, decode strips/blocks directly into destination. A 20 MP mosaic uses about 40 MB plus bounded scratch/metadata; a 100 MP limit implies up to 200 MB for samples alone. Host application owns concurrency and memory budget. No unsafe or SIMD in v1. Reject invalid offsets, truncated data, impossible dimensions, overlapping regions where prohibited, invalid CFA, and malformed mandatory metadata. Never panic on malformed input. No writes to source or filesystem except caller-managed file opens.

## 7. Verified pcdgopng integration seam (design only)

Inspected main branch via GitHub on 2026-12-14. README and go.mod confirm shared CLI/GUI conversion, Go 1.27.3, GPL-2.0-only, and pcd_decode_go pinned at 139d06b8a445. The current public-to-app boundary is internal/convert/convert.go:

```go
func Decode(ctx context.Context, source string, cfg Options) (*pcd.Result, error)
```

It calls `pcd.DecodeFile(ctx, source, pcd.Options{Resolution: cfg.Resolution, BitDepth: cfg.Depth, Strict: cfg.Strict, ColorSpace: pcd.SRGB, WhiteBalance: pcd.D65})`. It validates resolution, color space and concrete image type (`*image.NRGBA64` or `*image.NRGBA`). The consumer needs a developed RGB image here. Keep go-rawdecode independent of pcdgopng and pcd_decode_go.

Future integration should insert a format dispatcher at this boundary, backed by an independently implemented RAW developer. Proposed consumer-owned neutral result:

```go
// In pcdgopng/internal/convert, future phase only.
type DecodedImage struct {
    Image image.Image // developed, oriented sRGB/D65
    Depth int
    Format string
    PCD *pcd.Result // optional compatibility metadata, not used for RAW
    RAW *rawdecode.Info // source metadata
    Warnings []string
}
```

Prefer PCD metadata plus resolution fields instead of retaining the entire pcd.Result if that simplifies ownership. Keep PCD behavior unchanged. The RAW route starts with `rawdecode.DetectFile` or a probe of a shared file handle, then calls `rawdecode.Decode`. A future RAW developer applies black correction, demosaicing, color transform, white balance, tone mapping, crop and orientation before supplying NRGBA64 or NRGBA to the consumer. Apply the sRGB/D65 PNG tag after color transformation. Preserve the original RW2 separately.

| Verified consumer location | Future action, not this implementation |
|---|---|
| internal/convert/convert.go: Decode, writeJob, SaveEdited, OutputImage, imageHasDepth, ItemResult | neutral result and format-aware depth/resolution validation; preserve atomic publication, warnings and cancellation |
| internal/convert/batch.go: Options, Process, ProcessWithStart | keep PCD resolution/strict semantics scoped to PCD, add RAW development options only later; maintain worker limits |
| internal/convert/discovery.go: Discover, isPCD, PlanBatch | include candidate RAW extensions for discovery, content validation before decode; retain PHOTO_CD/IPE behavior and case-insensitive output collision detection |
| internal/convert/metadata.go: writeJSONMetadata | add format-aware source metadata, preserve existing PCD schema/compatibility; omit inapplicable resolution instead of inventing it |
| internal/convert/png.go: encodePNG, pngTextEntries | accept neutral metadata; preserve sRGB tagging only for developed image |
| cmd/cli/main.go: printInfo, printMetadata, parseFlags | route info to rawdecode.ReadMetadataFile; keep dry-run and PCD flags intact |
| cmd/pcdgui/editor.go: loadEditorSource | future migration of result and PCD-specific preview resolution; no GUI changes now |

A directory with identical basenames .PCD and .RW2 must still trigger existing output collision policy. Do not silently overwrite. Future mixed-format discovery must avoid conventional Photo CD directory shortcuts hiding RAW files. Do not change any consumer source during decoder implementation.

## 8. Codex execution sequence

1. Inspect target repository and AGENTS.md, confirm module name and license, document dependency/provenance decisions. Create minimal package skeleton and public contracts.
2. Implement bounded header and directory reader, format identification and file wrappers. Document ambiguity and error rules.
3. Implement Panasonic metadata and payload selection. Acquire legally usable LX10/LX15/LX9 samples and document verified codec facts. If none are available, stop at metadata and report blocker honestly.
4. Implement exact verified decompressor, raw sample raster, calibration mapping and optional preview extraction. Validate cancellation and limits.
5. Add recognition-only formats from positive evidence. Document support matrix by camera/variant and known limitations.
6. Run gofmt, go build ./..., go vet ./..., go mod verify with CGO_ENABLED=0. Cross-build package for Windows amd64, Linux amd64 and macOS arm64. Do not add test files without explicit permission. Report commands and actual results; do not claim success for unrun commands.
7. Deliver standalone library, README with example usage, format notes, provenance/NOTICE and future integration document. No binaries, no GUI, no pcdgopng commits.

## 9. Manual acceptance criteria

Begin with [docs/Test.RW2](Test.RW2) in the working copy. Verify detection
on the original and a renamed copy, compare its full sensor raster with
uncropped reference output, and check its metadata and exact embedded JPEG
bytes. Record the source checksum before and after the comparison. The
[validation record](rw2-format.md#manual-validation) records the configuration
and findings.

Use genuine RAW samples with documented permission, preferably user-provided. Include LX-family aliases where available, exposure and ISO variations, supported aspect modes and orientation. For each sample compare native dimensions, active area, CFA phase, bit depth, calibration and sample values against a trusted reference configured for equivalent unprocessed, uncropped sensor output. Compare the entire raster where representation is equivalent; otherwise explicitly document differences in scaling/cropping and normalize only for comparison. Record sample SHA-256, reference version and comparison outcome. External tools may be used independently by a human for reference validation, never as runtime dependencies. Do not report unverified aliases as tested.

Manually exercise renamed files, normal TIFF/JPEG/PNG, recognized unsupported formats, truncated header/payload, invalid offsets, limits and context cancellation. Confirm source checksum unchanged and no file writes. Measure elapsed time and peak memory for a real 20 MP sample, and concurrent calls with separate readers; no arbitrary performance guarantee. Acceptance requires exact verified sensor samples, no silent JPEG fallback, typed unsupported errors, successful pure-Go build and clear support matrix. If sample-based verification is unavailable, release status must be experimental, not production-ready.

## 10. References and open decisions

- Consumer source: https://github.com/archeopternix/pcdgopng/blob/main/internal/convert/convert.go and sibling batch.go, discovery.go, metadata.go, png.go; cmd/cli/main.go; cmd/pcdgui/editor.go; README.md; go.mod; AGENTS.md. Inspected main on 2026-12-14; branch may change. Recheck before integration.
- Panasonic container notes: https://libopenraw.pages.freedesktop.org/formats/rw2/
- Panasonic tag reference: https://exiftool.sourceforge.net/TagNames/PanasonicRaw.html
- RawSpeed camera support (lists LX15 and LX9/LX10 aliases): https://darktable-org.github.io/rawspeed/CameraSupport.html
- Reference implementation candidates for further inspection and license audit: https://github.com/darktable-org/rawspeed and https://github.com/LibRaw/LibRaw . Their existence does not establish a license-compatible port or exact LX codec mapping.

The [implementation record](rw2-format.md) tracks verified encoding and recognition evidence. A genuine DMC-LX9 sample, saturation calibration, and the final module license designation remain open.
