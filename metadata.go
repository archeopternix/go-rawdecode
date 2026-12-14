package rawdecode

// Metadata contains camera and exposure fields. Missing values are zero or empty.
type Metadata struct {
	Make, Model, Lens                        string
	Orientation                              uint16 // EXIF 1 through 8.
	ISO                                      uint32
	ExposureSeconds, Aperture, FocalLengthMM float64
	CaptureTimeOriginal, CaptureOffset       string
	Compression                              uint32
	RawVersion                               string
}

// Info combines identification, sensor layout, and metadata.
type Info struct {
	Detection Detection
	Sensor    SensorInfo
	Metadata  Metadata
	Warnings  []string
}
