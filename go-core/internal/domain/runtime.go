package domain

import (
	"encoding/json"
	"time"
)

// Frame is one decoded 640x640 rgb24 letterboxed frame (spec §9.2.5). Immutable after creation.
type Frame struct {
	CameraID  string
	Seq       int64
	Timestamp time.Time
	FPS       int
	FrameW    int
	FrameH    int
	RGB       []byte
}

// Camera is one row of the cameras table (spec §7).
type Camera struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	StreamURL   string            `json:"stream_url"`
	Headers     map[string]string `json:"headers"`
	TargetFPS   int               `json:"target_fps"`
	SourceFPS   int               `json:"source_fps"`
	FrameWidth  int               `json:"frame_width"`
	FrameHeight int               `json:"frame_height"`
	ROIConfig   json.RawMessage   `json:"roi_config"`
	IsActive    bool              `json:"is_active"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
}
