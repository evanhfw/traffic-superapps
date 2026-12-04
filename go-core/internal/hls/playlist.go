package hls

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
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

// parseAttrs parses a comma-separated attribute list, honouring quoted values
// that may themselves contain commas.
func parseAttrs(s string) map[string]string {
	out := map[string]string{}
	for {
		s = strings.TrimLeft(s, " ,")
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			return out
		}
		key := strings.TrimSpace(s[:eq])
		s = s[eq+1:]
		var val string
		if strings.HasPrefix(s, `"`) {
			if q := strings.IndexByte(s[1:], '"'); q >= 0 {
				val, s = s[1:1+q], s[2+q:]
			} else {
				val, s = s[1:], ""
			}
		} else if c := strings.IndexByte(s, ','); c >= 0 {
			val, s = s[:c], s[c:]
		} else {
			val, s = s, ""
		}
		out[key] = strings.TrimSpace(val)
	}
}

// ParseMedia parses a variant (media) playlist fetched from base.
func ParseMedia(body []byte, base *url.URL) (*MediaPlaylist, error) {
	pl := &MediaPlaylist{}
	var dur float64
	var haveDur bool
	var pdt *time.Time
	var disc bool
	var initURI string

	for _, raw := range strings.Split(string(body), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			switch {
			case strings.HasPrefix(line, "#EXT-X-TARGETDURATION:"):
				n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-TARGETDURATION:")))
				if err != nil {
					return nil, fmt.Errorf("hls: bad TARGETDURATION %q: %w", line, err)
				}
				pl.TargetDuration = n
			case strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"):
				n, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:")), 10, 64)
				if err != nil {
					return nil, fmt.Errorf("hls: bad MEDIA-SEQUENCE %q: %w", line, err)
				}
				pl.MediaSequence = n
			case strings.HasPrefix(line, "#EXT-X-MAP:"):
				uri := parseAttrs(strings.TrimPrefix(line, "#EXT-X-MAP:"))["URI"]
				if uri == "" {
					return nil, fmt.Errorf("hls: MAP without URI: %q", line)
				}
				ref, err := url.Parse(uri)
				if err != nil {
					return nil, fmt.Errorf("hls: bad MAP URI %q: %w", uri, err)
				}
				initURI = base.ResolveReference(ref).String()
			case strings.HasPrefix(line, "#EXT-X-PROGRAM-DATE-TIME:"):
				v, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-PROGRAM-DATE-TIME:")))
				if err != nil {
					return nil, fmt.Errorf("hls: bad PROGRAM-DATE-TIME %q: %w", line, err)
				}
				pdt = &v
			case line == "#EXT-X-DISCONTINUITY":
				disc = true
			case strings.HasPrefix(line, "#EXTINF:"):
				v := strings.TrimPrefix(line, "#EXTINF:")
				if c := strings.IndexByte(v, ','); c >= 0 {
					v = v[:c]
				}
				d, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
				if err != nil {
					return nil, fmt.Errorf("hls: bad EXTINF %q: %w", line, err)
				}
				dur, haveDur = d, true
			}
			continue
		}
		if !haveDur {
			continue // stray URI line outside a segment
		}
		ref, err := url.Parse(line)
		if err != nil {
			return nil, fmt.Errorf("hls: bad segment URI %q: %w", line, err)
		}
		seg := PlaylistSegment{
			Seq:           pl.MediaSequence + int64(len(pl.Segments)),
			URI:           base.ResolveReference(ref).String(),
			Duration:      dur,
			PDT:           pdt,
			InitURI:       initURI,
			Ext:           "ts",
			Discontinuity: disc,
		}
		if initURI != "" {
			seg.Ext = "mp4"
		}
		pl.Segments = append(pl.Segments, seg)
		haveDur, pdt, disc = false, nil, false
	}
	return pl, nil
}

// ParseMaster reports whether body is a master playlist and, if so, returns the
// resolved URL of the variant with the highest BANDWIDTH (spec §9.2.3 step 4).
func ParseMaster(body []byte, base *url.URL) (variant *url.URL, isMaster bool, err error) {
	lines := strings.Split(string(body), "\n")
	var bestBW int64 = -1
	var bestURI string
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			continue
		}
		isMaster = true
		attrs := parseAttrs(strings.TrimPrefix(line, "#EXT-X-STREAM-INF:"))
		bw, perr := strconv.ParseInt(attrs["BANDWIDTH"], 10, 64)
		if perr != nil {
			return nil, true, fmt.Errorf("hls: bad STREAM-INF BANDWIDTH %q: %w", line, perr)
		}
		uri := ""
		for j := i + 1; j < len(lines); j++ {
			l := strings.TrimSpace(lines[j])
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			uri, i = l, j
			break
		}
		if uri == "" {
			return nil, true, fmt.Errorf("hls: STREAM-INF without variant URI")
		}
		if bw > bestBW {
			bestBW, bestURI = bw, uri
		}
	}
	if !isMaster {
		return nil, false, nil
	}
	ref, err := url.Parse(bestURI)
	if err != nil {
		return nil, true, fmt.Errorf("hls: bad variant URI %q: %w", bestURI, err)
	}
	return base.ResolveReference(ref), true, nil
}

// CheckLive returns an error if the variant playlist must be rejected (spec §9.2.3 step 5).
func CheckLive(body []byte) error {
	for _, raw := range strings.Split(string(body), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "#EXT-X-KEY:"):
			if method := parseAttrs(strings.TrimPrefix(line, "#EXT-X-KEY:"))["METHOD"]; !strings.EqualFold(method, "NONE") {
				return fmt.Errorf("hls: encrypted playlist (METHOD=%s)", method)
			}
		case strings.HasPrefix(line, "#EXT-X-BYTERANGE"):
			return fmt.Errorf("hls: byte-range playlist")
		case strings.HasPrefix(line, "#EXT-X-ENDLIST"):
			return fmt.Errorf("hls: playlist has ENDLIST (not live)")
		case strings.HasPrefix(line, "#EXT-X-PLAYLIST-TYPE:"):
			if strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-PLAYLIST-TYPE:")), "VOD") {
				return fmt.Errorf("hls: playlist is VOD")
			}
		}
	}
	return nil
}

// PDTTracker assigns canonical PDTs per media sequence (spec §9.2.4 step 3).
// A value, once assigned, never changes.
type PDTTracker struct {
	pdt map[int64]time.Time
	dur map[int64]float64
}

// NewPDTTracker returns an empty tracker.
func NewPDTTracker() *PDTTracker {
	return &PDTTracker{pdt: map[int64]time.Time{}, dur: map[int64]float64{}}
}

func seconds(d float64) time.Duration { return time.Duration(d * float64(time.Second)) }

// Assign returns the canonical PDT of every segment in pl. fetchedAt is the
// wall-clock time the playlist was downloaded.
func (t *PDTTracker) Assign(pl *MediaPlaylist, fetchedAt time.Time) map[int64]time.Time {
	for _, s := range pl.Segments {
		if _, ok := t.dur[s.Seq]; !ok {
			t.dur[s.Seq] = s.Duration
		}
		if s.PDT != nil {
			if _, ok := t.pdt[s.Seq]; !ok {
				t.pdt[s.Seq] = *s.PDT
			}
		}
	}

	// First playlist ever seen, without any PDT tag: anchor the live edge to
	// the download time.
	if len(t.pdt) == 0 && len(pl.Segments) > 0 {
		last := pl.Segments[len(pl.Segments)-1]
		t.pdt[last.Seq] = fetchedAt.Add(-seconds(last.Duration))
	}

	for changed := true; changed; {
		changed = false
		for _, s := range pl.Segments { // forward chain wins over backward
			if _, ok := t.pdt[s.Seq]; ok {
				continue
			}
			if prev, ok := t.pdt[s.Seq-1]; ok {
				if d, ok := t.dur[s.Seq-1]; ok {
					t.pdt[s.Seq] = prev.Add(seconds(d))
					changed = true
				}
			}
		}
		for i := len(pl.Segments) - 1; i >= 0; i-- {
			s := pl.Segments[i]
			if _, ok := t.pdt[s.Seq]; ok {
				continue
			}
			if next, ok := t.pdt[s.Seq+1]; ok {
				if d, ok := t.dur[s.Seq]; ok {
					t.pdt[s.Seq] = next.Add(-seconds(d))
					changed = true
				}
			}
		}
	}

	out := make(map[int64]time.Time, len(pl.Segments))
	for _, s := range pl.Segments {
		if v, ok := t.pdt[s.Seq]; ok {
			out[s.Seq] = v
		}
	}
	return out
}
