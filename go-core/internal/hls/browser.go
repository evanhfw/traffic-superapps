package hls

import (
	"fmt"
	"strings"
	"time"
)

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
	if len(segs) > 6 {
		segs = segs[len(segs)-6:]
	}
	var first int64
	if len(segs) > 0 {
		first = segs[0].Seq
	}

	var b strings.Builder
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:%d\n", targetDuration)
	fmt.Fprintf(&b, "#EXT-X-MEDIA-SEQUENCE:%d\n#EXT-X-INDEPENDENT-SEGMENTS\n", first)

	prevInit := -1
	for i, s := range segs {
		if s.Discontinuity || (i > 0 && (s.InitID != segs[i-1].InitID || s.Seq != segs[i-1].Seq+1)) {
			b.WriteString("#EXT-X-DISCONTINUITY\n")
		}
		if s.Ext == "mp4" {
			if s.InitID != prevInit {
				fmt.Fprintf(&b, "#EXT-X-MAP:URI=\"/hls/%s/init/%d.mp4\"\n", cameraID, s.InitID)
				prevInit = s.InitID
			}
		} else {
			prevInit = -1 // MAP no longer applies after a TS segment
		}
		fmt.Fprintf(&b, "#EXT-X-PROGRAM-DATE-TIME:%s\n#EXTINF:%.3f,\n/hls/%s/seg/%d.%s\n",
			s.PDT.UTC().Format("2006-01-02T15:04:05.000Z"), s.Duration, cameraID, s.Seq, s.Ext)
	}
	return b.String()
}
