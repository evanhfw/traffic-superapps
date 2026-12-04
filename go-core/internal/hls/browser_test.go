package hls

import (
	"strings"
	"testing"
	"time"
)

func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimRight(l, "\r "); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func mp4Segs(t *testing.T, first, n int64) []BrowserSegment {
	start := mustTime(t, "2026-12-04T07:55:02.691Z")
	var s []BrowserSegment
	for i := int64(0); i < n; i++ {
		s = append(s, BrowserSegment{
			Seq: first + i, Duration: 6.24, InitID: 0, Ext: "mp4",
			PDT: start.Add(time.Duration(i) * 6240 * time.Millisecond),
		})
	}
	return s
}

func TestBuildBrowserPlaylist(t *testing.T) {
	const cam = "0cb2c211-3639-41b9-80e5-6eb2315af128"
	tests := []struct {
		name string
		segs func(t *testing.T) []BrowserSegment
		want []string
	}{
		{
			name: "only last 6 listed, MAP once, PDT on every segment",
			segs: func(t *testing.T) []BrowserSegment { return mp4Segs(t, 100, 8) },
			want: []string{
				"#EXTM3U",
				"#EXT-X-VERSION:7",
				"#EXT-X-TARGETDURATION:8",
				"#EXT-X-MEDIA-SEQUENCE:102",
				"#EXT-X-INDEPENDENT-SEGMENTS",
				`#EXT-X-MAP:URI="/hls/` + cam + `/init/0.mp4"`,
				"#EXT-X-PROGRAM-DATE-TIME:2026-12-04T07:55:15.171Z", "#EXTINF:6.240,", "/hls/" + cam + "/seg/102.mp4",
				"#EXT-X-PROGRAM-DATE-TIME:2026-12-04T07:55:21.411Z", "#EXTINF:6.240,", "/hls/" + cam + "/seg/103.mp4",
				"#EXT-X-PROGRAM-DATE-TIME:2026-12-04T07:55:27.651Z", "#EXTINF:6.240,", "/hls/" + cam + "/seg/104.mp4",
				"#EXT-X-PROGRAM-DATE-TIME:2026-12-04T07:55:33.891Z", "#EXTINF:6.240,", "/hls/" + cam + "/seg/105.mp4",
				"#EXT-X-PROGRAM-DATE-TIME:2026-12-04T07:55:40.131Z", "#EXTINF:6.240,", "/hls/" + cam + "/seg/106.mp4",
				"#EXT-X-PROGRAM-DATE-TIME:2026-12-04T07:55:46.371Z", "#EXTINF:6.240,", "/hls/" + cam + "/seg/107.mp4",
			},
		},
		{
			name: "discontinuity flag, init change (DISCONTINUITY + new MAP), seq gap",
			segs: func(t *testing.T) []BrowserSegment {
				s := mp4Segs(t, 1, 4)
				s[1].Discontinuity = true
				s[2].InitID = 1
				s[3].InitID = 1
				s[3].Seq = 9 // gap 3 -> 9
				s[3].Duration = 6.28
				return s
			},
			want: []string{
				"#EXTM3U",
				"#EXT-X-VERSION:7",
				"#EXT-X-TARGETDURATION:8",
				"#EXT-X-MEDIA-SEQUENCE:1",
				"#EXT-X-INDEPENDENT-SEGMENTS",
				`#EXT-X-MAP:URI="/hls/` + cam + `/init/0.mp4"`,
				"#EXT-X-PROGRAM-DATE-TIME:2026-12-04T07:55:02.691Z", "#EXTINF:6.240,", "/hls/" + cam + "/seg/1.mp4",
				"#EXT-X-DISCONTINUITY",
				"#EXT-X-PROGRAM-DATE-TIME:2026-12-04T07:55:08.931Z", "#EXTINF:6.240,", "/hls/" + cam + "/seg/2.mp4",
				"#EXT-X-DISCONTINUITY",
				`#EXT-X-MAP:URI="/hls/` + cam + `/init/1.mp4"`,
				"#EXT-X-PROGRAM-DATE-TIME:2026-12-04T07:55:15.171Z", "#EXTINF:6.240,", "/hls/" + cam + "/seg/3.mp4",
				"#EXT-X-DISCONTINUITY",
				"#EXT-X-PROGRAM-DATE-TIME:2026-12-04T07:55:21.411Z", "#EXTINF:6.280,", "/hls/" + cam + "/seg/9.mp4",
			},
		},
		{
			name: "TS: no MAP, .ts extension",
			segs: func(t *testing.T) []BrowserSegment {
				s := mp4Segs(t, 5, 2)
				for i := range s {
					s[i].Ext = "ts"
				}
				return s
			},
			want: []string{
				"#EXTM3U",
				"#EXT-X-VERSION:7",
				"#EXT-X-TARGETDURATION:8",
				"#EXT-X-MEDIA-SEQUENCE:5",
				"#EXT-X-INDEPENDENT-SEGMENTS",
				"#EXT-X-PROGRAM-DATE-TIME:2026-12-04T07:55:02.691Z", "#EXTINF:6.240,", "/hls/" + cam + "/seg/5.ts",
				"#EXT-X-PROGRAM-DATE-TIME:2026-12-04T07:55:08.931Z", "#EXTINF:6.240,", "/hls/" + cam + "/seg/6.ts",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := nonEmptyLines(BuildBrowserPlaylist(cam, 8, tc.segs(t)))
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("playlist mismatch\ngot:\n%s\n\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}
