package hls

import "time"

// BrowserSegment is a segment already decoded and handed to the batcher.
type BrowserSegment struct {
	Seq           int64
	Duration      float64
	PDT           time.Time // canonical PDT
	InitID        int
	Ext           string // "mp4" or "ts"
	Discontinuity bool
}

// BuildBrowserPlaylist renders /hls/<cameraID>/index.m3u8 (spec §9.2.10) from
// processed segments in ascending seq order; only the last 6 are listed.
func BuildBrowserPlaylist(cameraID string, targetDuration int, segs []BrowserSegment) string {
	panic("not implemented")
}
