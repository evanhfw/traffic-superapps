package domain

// Letterbox describes the 640x640 letterbox geometry of one camera (spec §6.2).
type Letterbox struct {
	NW, NH int // scaled content size (even)
	PX, PY int // left/top padding
}

// NewLetterbox computes the letterbox for a source frame of frameW x frameH (spec §6.2).
func NewLetterbox(frameW, frameH int) Letterbox {
	panic("not implemented")
}

// Unletterbox maps a point in 640x640 pixel space to normalized 0..1 original-frame coordinates, clamped (spec §6.2).
func (l Letterbox) Unletterbox(x640, y640 float64) (x, y float64) {
	panic("not implemented")
}
