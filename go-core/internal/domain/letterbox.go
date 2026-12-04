package domain

import "math"

// Letterbox describes the 640x640 letterbox geometry of one camera (spec §6.2).
type Letterbox struct {
	NW, NH int // scaled content size (even)
	PX, PY int // left/top padding
}

// NewLetterbox computes the letterbox for a source frame of frameW x frameH (spec §6.2).
func NewLetterbox(frameW, frameH int) Letterbox {
	r := math.Min(640/float64(frameW), 640/float64(frameH))
	nw := roundToEven(float64(frameW) * r)
	nh := roundToEven(float64(frameH) * r)
	return Letterbox{NW: nw, NH: nh, PX: (640 - nw) / 2, PY: (640 - nh) / 2}
}

// roundToEven returns the nearest even integer to v.
func roundToEven(v float64) int {
	return int(math.Round(v/2)) * 2
}

// Unletterbox maps a point in 640x640 pixel space to normalized 0..1 original-frame coordinates, clamped (spec §6.2).
func (l Letterbox) Unletterbox(x640, y640 float64) (x, y float64) {
	x = min(1, max(0, (x640-float64(l.PX))/float64(l.NW)))
	y = min(1, max(0, (y640-float64(l.PY))/float64(l.NH)))
	return x, y
}
