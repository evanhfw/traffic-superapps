package domain

import "encoding/json"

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
// Timestamp is ISO-8601 UTC with milliseconds, e.g. "2026-12-04T07:55:21.471Z" (spec §6.3).
type DetectionsMsg struct {
	CameraID  string          `json:"camera_id"`
	FrameSeq  int64           `json:"frame_seq"`
	Timestamp string          `json:"timestamp"`
	FPS       int             `json:"fps"`
	FrameW    int             `json:"frame_w"`
	FrameH    int             `json:"frame_h"`
	ROIConfig json.RawMessage `json:"roi_config"`
	Boxes     []Detection     `json:"boxes"`
}

// Track is one confirmed track in overlay.<camera_id> (spec §8.3).
type Track struct {
	TrackID      int      `json:"track_id"`
	X1           float64  `json:"x1"`
	Y1           float64  `json:"y1"`
	X2           float64  `json:"x2"`
	Y2           float64  `json:"y2"`
	Conf         float64  `json:"conf"`
	ClassName    string   `json:"class_name"`
	SpeedKmh     *float64 `json:"speed_kmh"`
	DwellSeconds *float64 `json:"dwell_seconds"`
	Alert        *string  `json:"alert"`
}

// OverlayMsg is the payload of overlay.<camera_id> (spec §8.3).
type OverlayMsg struct {
	CameraID  string         `json:"camera_id"`
	FrameSeq  int64          `json:"frame_seq"`
	Timestamp string         `json:"timestamp"`
	Occupancy map[string]int `json:"occupancy"`
	Tracks    []Track        `json:"tracks"`
}

// BBox is a normalized 0..1 box without confidence or class (spec §8.4 "bbox").
type BBox struct {
	X1 float64 `json:"x1"`
	Y1 float64 `json:"y1"`
	X2 float64 `json:"x2"`
	Y2 float64 `json:"y2"`
}

// LineCount is one counts row of analytics.<camera_id> (spec §8.4).
type LineCount struct {
	LineID       string  `json:"line_id"`
	VehicleClass string  `json:"vehicle_class"`
	InCount      int     `json:"in_count"`
	OutCount     int     `json:"out_count"`
	SpeedSum     float64 `json:"speed_sum"`
	SpeedN       int     `json:"speed_n"`
}

// ZoneOccupancy is one occupancy row of analytics.<camera_id> (spec §8.4).
type ZoneOccupancy struct {
	ZoneID       string  `json:"zone_id"`
	OccupancyAvg float64 `json:"occupancy_avg"`
	OccupancyMax int     `json:"occupancy_max"`
}

// Event is one analytics event (spec §8.4 "events" item).
type Event struct {
	ID           string         `json:"id"`
	Time         string         `json:"time"`
	FrameSeq     int64          `json:"frame_seq"`
	EventType    string         `json:"event_type"`
	ZoneID       *string        `json:"zone_id"`
	TrackID      *int           `json:"track_id"`
	VehicleClass *string        `json:"vehicle_class"`
	SpeedKmh     *float64       `json:"speed_kmh"`
	DwellSeconds *float64       `json:"dwell_seconds"`
	BBox         *BBox          `json:"bbox"`
	Metadata     map[string]any `json:"metadata"`
}

// AnalyticsMsg is the payload of analytics.<camera_id> (spec §8.4).
// WindowStart is set for window messages and null for event messages.
type AnalyticsMsg struct {
	CameraID    string          `json:"camera_id"`
	WindowStart *string         `json:"window_start"`
	Counts      []LineCount     `json:"counts"`
	Occupancy   []ZoneOccupancy `json:"occupancy"`
	Events      []Event         `json:"events"`
}
