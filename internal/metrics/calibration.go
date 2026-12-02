package metrics

// Calibration corrects the weight a particular scale reports:
//
//	corrected = raw * ScaleFactor + OffsetKg
//
// Raw weights are what gets stored; every derived value, the person matcher
// and the charts use the corrected weight. The zero value is "no
// calibration" (a zero ScaleFactor means 1), so uncalibrated readings -
// manual entries, imports - can pass Calibration{}.
type Calibration struct {
	OffsetKg    float64
	ScaleFactor float64
}

// Apply returns the corrected weight for a raw weight in kg.
func (c Calibration) Apply(rawKg float64) float64 {
	f := c.ScaleFactor
	if f == 0 {
		f = 1
	}
	return rawKg*f + c.OffsetKg
}

// IsIdentity reports whether Apply returns its argument unchanged.
func (c Calibration) IsIdentity() bool {
	return c.OffsetKg == 0 && (c.ScaleFactor == 0 || c.ScaleFactor == 1)
}
