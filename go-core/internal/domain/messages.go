package domain

// Detection is one box in normalized 0..1 coordinates (spec §8.2 "boxes" item).
type Detection struct {
	X1        float64 `json:"x1"`
	Y1        float64 `json:"y1"`
	X2        float64 `json:"x2"`
	Y2        float64 `json:"y2"`
	Conf      float64 `json:"conf"`
	ClassID   int     `json:"class_id"`
	ClassName string  `json:"class_name"`
}

// DetectionsMsg is the payload of detections.<camera_id> (spec §8.2).
// TODO: fields per §8.2; timestamps must marshal as ISO-8601 UTC with milliseconds.
type DetectionsMsg struct{}

// OverlayMsg is the payload of overlay.<camera_id> (spec §8.3).
// TODO: fields per §8.3.
type OverlayMsg struct{}

// AnalyticsMsg is the payload of analytics.<camera_id> (spec §8.4).
// TODO: fields per §8.4.
type AnalyticsMsg struct{}
