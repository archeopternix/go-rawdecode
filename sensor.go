package rawdecode

import "image"

// Channel identifies a Bayer color filter.
type Channel uint8

const (
	Red Channel = iota + 1
	Green
	Blue
)

// CFA describes a row-major color filter pattern with its origin at sensor (0,0).
type CFA struct {
	Width, Height int
	Pattern       []Channel
}

// SensorInfo describes the full raster and its optional calibration.
type SensorInfo struct {
	Width, Height            int
	BitsPerSample            uint8
	ActiveArea               image.Rectangle // Half-open sensor coordinates.
	ActiveAreaKnown          bool
	CFA                      CFA
	BlackLevels, WhiteLevels []uint16  // Per CFA position, nil if unknown.
	WhiteBalance             []float64 // Per CFA position, green-normalized, nil if unknown.
}
