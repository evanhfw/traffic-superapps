package hls

import (
	"net/url"
	"time"
)

// PlaylistSegment is one media segment as written in an upstream variant playlist.
type PlaylistSegment struct {
	Seq           int64
	URI           string     // absolute, resolved against the playlist URL
	Duration      float64    // seconds, from #EXTINF
	PDT           *time.Time // own #EXT-X-PROGRAM-DATE-TIME tag, nil if absent
	InitURI       string     // absolute URI of the active #EXT-X-MAP, "" if none
	Ext           string     // "mp4" if a MAP is active, else "ts"
	Discontinuity bool       // preceded by #EXT-X-DISCONTINUITY
}

// MediaPlaylist is a parsed variant playlist (spec §9.2.4 step 2).
type MediaPlaylist struct {
	TargetDuration int
	MediaSequence  int64
	Segments       []PlaylistSegment
}

// ParseMedia parses a variant (media) playlist fetched from base.
func ParseMedia(body []byte, base *url.URL) (*MediaPlaylist, error) {
	panic("not implemented")
}

// ParseMaster reports whether body is a master playlist and, if so, returns the
// resolved URL of the variant with the highest BANDWIDTH (spec §9.2.3 step 4).
func ParseMaster(body []byte, base *url.URL) (variant *url.URL, isMaster bool, err error) {
	panic("not implemented")
}

// CheckLive returns an error if the variant playlist must be rejected (spec §9.2.3 step 5).
func CheckLive(body []byte) error {
	panic("not implemented")
}

// PDTTracker assigns canonical PDTs per media sequence (spec §9.2.4 step 3).
// A value, once assigned, never changes.
type PDTTracker struct{}

// NewPDTTracker returns an empty tracker.
func NewPDTTracker() *PDTTracker {
	panic("not implemented")
}

// Assign returns the canonical PDT of every segment in pl. fetchedAt is the
// wall-clock time the playlist was downloaded.
func (t *PDTTracker) Assign(pl *MediaPlaylist, fetchedAt time.Time) map[int64]time.Time {
	panic("not implemented")
}
