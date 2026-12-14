# go-rawdecode

`go-rawdecode` is a pure-Go library for identifying camera RAW files and
reading full-resolution Bayer sensor samples. The package name is `rawdecode`
and the module path is `github.com/archeopternix/go-rawdecode`. It requires
Go 1.27.3 or later and uses the standard library.

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/archeopternix/go-rawdecode"
)

func main() {
	result, err := rawdecode.DecodeFile(context.Background(), "docs/Test.RW2", rawdecode.Options{})
	if err != nil {
		log.Fatal(err)
	}
	sensor := result.Info.Sensor
	fmt.Printf("%s: %d × %d, %d-bit, %d samples\n",
		result.Info.Metadata.Model, sensor.Width, sensor.Height,
		sensor.BitsPerSample, len(result.Samples))
}
```

`DetectFile` probes file content. `ReadMetadataFile` reads sensor geometry
and metadata without decompressing samples. The corresponding `Detect`,
`ReadMetadata`, and `Decode` functions accept a caller-owned `io.ReaderAt`
and file size. Errors support `errors.Is`.

The decoded raster includes the masked sensor border. Samples are native
values in row-major order. CFA coordinates start at sensor (0,0), and
`ActiveArea` describes the half-open rectangle within that raster when known.
Pass `Options{IncludePreview: true}` to request the embedded JPEG separately.
An unavailable, oversized, or invalid preview produces a warning and leaves
the sample raster available.

| Content | Support |
| --- | --- |
| Panasonic DMC-LX10 and DMC-LX15, RAW version `0360`, RawFormat 4, compression 34316, 12-bit | Full sensor decode verified against independent reference output |
| Panasonic DMC-LX9 and other RW2 cameras | Recognition and metadata where available |
| Legacy Panasonic RAW and Leica RWL | Recognition and metadata for distinguishable layouts |
| DNG, CR2, CR3, NEF, ARW, RAF, ORF, PEF, SRW | Content recognition where the format evidence is present |

Format evidence, calibration semantics, and manual validation results are
recorded in [RW2 format and validation](docs/rw2-format.md). The future
consumer boundary is documented in [the implementation spec](docs/raw_decode_go_codex_v1.0.md#7-verified-pcdgopng-integration-seam-design-only).
