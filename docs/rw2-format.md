# RW2 format and validation

## Verified encoding

The decoder accepts the Panasonic DMC-LX10 and DMC-LX15 with compression
34316, PanasonicRawVersion `0360`, RawFormat 4, and 12-bit samples.
DMC-LX9 coverage is recognition and metadata. For an RW2 decode candidate,
malformed or missing encoding tags return `ErrCorrupt`. A well-formed
encoding outside the verified combination returns `ErrUnsupportedCompression`.
Decode requests for other RW2 camera models return `ErrUnsupportedCamera`.

The container starts with `49 49 55 00`. Its first directory pointer and
referenced values use little-endian, file-relative offsets. The compressed
payload starts at tag `0x0118`. Both verified files have a sentinel
StripOffsets value of `0xffffffff` and StripByteCounts of zero.
Directory traversal follows next-IFD links and SubIFDs, including the root's
SubIFDs, under the TIFF directory count, depth, and byte limits.

The payload is divided into 16,384-byte blocks. Logical packet order starts
at physical byte 8,184 of each block, runs to its end, then wraps to its
first 8,184 bytes. Each 16-byte packet describes 14 samples. Fields run from
the high bit of the last byte toward the low bit of the first byte. Separate
predictors for even and odd sites reset at each packet. A two-bit field
selects the delta shift at sites 2, 5, 8, and 11 within the packet, counting
from zero. Rows contain complete packets. The final physical block is
padded to 16,384 bytes and the decoder stops at the declared sample count.
The sample and dispatch references distinguish this layout from the other
formats that share compression tag 34316. [Panasonic container notes](https://libopenraw.pages.freedesktop.org/formats/rw2/) · [RawSpeed dispatch](https://github.com/darktable-org/rawspeed/blob/develop/src/librawspeed/decoders/Rw2Decoder.cpp) · [RawSpeed V4 format evidence](https://github.com/darktable-org/rawspeed/blob/develop/src/librawspeed/decompressors/PanasonicV4Decompressor.cpp)

## Metadata

- `ActiveArea` uses sensor borders `0x0004` through `0x0007` as half-open
  coordinates. The camera's selected aspect crop can be smaller. The
  LX10 16:9 sample, for example, has an active sensor area of
  `(8,8)-(5480,3656)` and separately records a crop of `(8,292)-(5480,3372)`.
- CFA codes 1 through 4 correspond to RGGB, GRBG, GBRG, and BGGR. Calibration
  slices follow the four CFA sites in row-major order. Both verified files
  use GBRG.
- The verified encoding's black level is the stored per-channel value
  plus 15 in decoded sample coordinates. Both green sites use the same
  recorded green value. Samples retain their original code values.
- As-shot gains divide each recorded channel level by the recorded green
  level. `WhiteLevels` is nil for these files. The tags at `0x000e` through
  `0x0010` describe linearity limits, so saturation remains unspecified.
- Standard EXIF provides exposure, lens model, and the original capture
  time and offset when present. Optional JPEG checks cover its file span,
  byte limit, readable JPEG header, and end-of-image marker.

[Panasonic tag definitions](https://exiftool.sourceforge.net/TagNames/PanasonicRaw.html) · [RawSpeed metadata interpretation](https://github.com/darktable-org/rawspeed/blob/develop/src/librawspeed/decoders/Rw2Decoder.cpp)

## Recognition evidence

| Result | Evidence | Manually probed sample |
| --- | --- | --- |
| Panasonic RAW | Panasonic header and make, version `0200`, valid strip range without the modern RAW offset | Panasonic DMC-LX1 |
| Leica RWL | Panasonic-style header, Leica make and model, RawFormat, and an in-bounds RAW offset | Leica D-LUX 5 |
| DNG | Classic TIFF image directory with a four-byte DNGVersion and nonzero major version | Nikon D80 DNG |
| CR2 | TIFF header with the Canon CR2 version marker and a valid RAW directory | Canon EOS 40D |
| CR3 | ISO BMFF `ftyp` with `crx ` as a major or compatible brand | Canon EOS R6 |
| NEF, ARW, PEF | Matching make and a vendor-specific RAW compression tag | Nikon D70, Sony ILCE-7S, Pentax K10D |
| SRW | Samsung make plus compression 32770 or 32772. For NX1 or NX500 with 32773, also require a 12- or 14-bit CFA directory and an in-bounds strip | Samsung NX500 |
| RAF | Fujifilm signature and in-bounds sections for preview, metadata, and RAW data | Fujifilm FinePix S5000 |
| ORF | Olympus TIFF magic and a valid image directory | Olympus E-10 |

Other TIFF variants can be reported as `TIFF` where distinguishing
evidence is absent. JPEG, PNG, and non-Canon HEIF probes return `Unknown`.
The identification checks use file content. [Canon CR2 layout](https://libopenraw.pages.freedesktop.org/formats/cr2/) · [Canon CR3 layout](https://libopenraw.pages.freedesktop.org/formats/cr3/) · [TIFF compression identifiers](https://github.com/exiftool/exiftool/blob/master/lib/Image/ExifTool/Exif.pm) · [Fujifilm RAF layout](https://libopenraw.pages.freedesktop.org/formats/raf/) · [Olympus ORF layout](https://libopenraw.pages.freedesktop.org/formats/orf/) · [CC0 sample catalog](https://raw.pixls.us/)

## Manual validation

The reference was Dave Coffin's dcraw 9.28 from Debian source package
`9.28-8`. The temporary Windows build omitted the POSIX network header and
disabled the call to `remove_zeroes()` after decoding. The stock document
mode interpolated 78 zero-valued sites in the LX15 image. The comparison
used `dcraw -E -4 -j -t 0 -P empty-pixel-map.txt sample.rw2` with an empty
defect map. It read the resulting PGM as big-endian uint16 and compared
each value with `Result.Samples` at the same sensor coordinate. No scaling
or cropping was applied to either raster. [dcraw 9.28 source](https://sources.debian.org/src/dcraw/9.28-8/dcraw.c)

| Sample | Source SHA-256 | Raster size | Differing samples |
| --- | --- | --- | --- |
| [docs/Test.RW2](Test.RW2), DMC-LX15 | `f4b82be409dda0112f650a9a880859f564d01cacba6a0a8ce0fc68cd5733fefa` | 5488 × 3664, 20,108,032 samples | 0 |
| [raw.pixls.us CC0 sample 955](https://raw.pixls.us/getfile.php/955/nice/Panasonic%20-%20DMC-LX10%20-%2016%3A9.RW2), DMC-LX10 | `7c63ca645b22ce5914b3c223e44c6b18e293e0c3c052a1206636dfbfb6c9a65e` | 5488 × 3664, 20,108,032 samples | 0 |

For `docs/Test.RW2` the comparison confirmed GBRG, 12-bit sensor data,
ISO 125, 1/125 s, f/1.4, and 8.8 mm. The file records normal orientation
and an active area of `(8,8)-(5480,3656)`. dcraw reported the same recorded
as-shot channel levels of R 547, G 256, and B 634 before normalization.
The SHA-256 of the row-major uint16 raster serialized in big-endian order
was `1d50090b285467bdd84142a374533ffdbb30ec9b1a833930232db53721354384`.
The optional JPEG matched all 596,731 bytes from the file. The source
SHA-256 was unchanged after verification.

A renamed copy decoded by content. The checks also covered malformed
offsets, truncated headers and payloads, unverified compression, pixel
and metadata limits, cancellation during a payload read, and an expired
deadline. A corrupt or oversized preview produced a warning and left the
raster available. Two concurrent calls with separate readers produced
identical samples in separate buffers. One Windows amd64 measurement
observed about 111 ms with preview extraction and 42.6 MiB peak process
working set in a separate run without preview.

Go 1.27.3 verification passed with `CGO_ENABLED=0`. The library built on
Windows amd64 and cross-built for Linux amd64 and macOS arm64.
`gofmt -l`, `go vet ./...`, and `go mod verify` reported no problems.

The follow-up manual check used in-memory copies of `docs/Test.RW2` to
exercise nested SubIFDs, cycles, bounds, directory limits, and a directory
overlapping the sensor payload. A valid nested directory after the raster
preserved metadata and all samples. Missing or malformed encoding tags
returned `ErrCorrupt`. Well-formed alternative RAW versions, compression
values, RawFormat values, and bit depths returned `ErrUnsupportedCompression`.
Both full-raster comparisons still matched the references, and the requested
LX15 preview still matched the embedded JPEG byte for byte.
