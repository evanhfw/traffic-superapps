package hls

import (
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"
)

const semarangBase = "https://livepantau.semarangkota.go.id/0cb2c211-3639-41b9-80e5-6eb2315af128/"

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func ptime(t *testing.T, s string) *time.Time { v := mustTime(t, s); return &v }

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "semarang", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseMediaSemarang(t *testing.T) {
	base := mustURL(t, semarangBase+"video1_stream.m3u8")
	pl, err := ParseMedia(readTestdata(t, "variant.m3u8"), base)
	if err != nil {
		t.Fatal(err)
	}
	init := semarangBase + "ee9624cbca19_video1_init.mp4"
	seg := func(seq int64, dur float64, pdt *time.Time) PlaylistSegment {
		return PlaylistSegment{
			Seq: seq, URI: semarangBase + "ee9624cbca19_video1_seg" + itoa(seq) + ".mp4",
			Duration: dur, PDT: pdt, InitURI: init, Ext: "mp4",
		}
	}
	want := &MediaPlaylist{
		TargetDuration: 8,
		MediaSequence:  30189,
		Segments: []PlaylistSegment{
			seg(30189, 6.24, nil),
			seg(30190, 6.24, nil),
			seg(30191, 6.28, ptime(t, "2026-12-04T07:55:15.171Z")),
			seg(30192, 6.24, ptime(t, "2026-12-04T07:55:21.471Z")),
		},
	}
	if !reflect.DeepEqual(pl, want) {
		t.Fatalf("ParseMedia mismatch\ngot:  %+v\nwant: %+v", pl, want)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestParseMediaSynthetic(t *testing.T) {
	base := mustURL(t, "https://cdn.example.com/live/a/index.m3u8")
	tests := []struct {
		name string
		body string
		want *MediaPlaylist
	}{
		{
			name: "no media sequence defaults to 0, TS, abs and relative URIs",
			body: "#EXTM3U\n#EXT-X-TARGETDURATION:6\n#EXTINF:6.0,\nseg0.ts\n#EXTINF:5.5,\nhttps://other.example.com/x/seg1.ts\n",
			want: &MediaPlaylist{TargetDuration: 6, MediaSequence: 0, Segments: []PlaylistSegment{
				{Seq: 0, URI: "https://cdn.example.com/live/a/seg0.ts", Duration: 6.0, Ext: "ts"},
				{Seq: 1, URI: "https://other.example.com/x/seg1.ts", Duration: 5.5, Ext: "ts"},
			}},
		},
		{
			name: "PDT and DISCONTINUITY apply only to the next segment; MAP to all following",
			body: "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:7\n" +
				"#EXTINF:4.0,\na.ts\n" +
				"#EXT-X-DISCONTINUITY\n#EXT-X-PROGRAM-DATE-TIME:2026-12-04T00:00:00.000Z\n#EXT-X-MAP:URI=\"../init1.mp4\"\n#EXTINF:4.0,\nb.mp4\n" +
				"#EXTINF:4.0,\nc.mp4\n" +
				"#EXT-X-MAP:URI=\"init2.mp4\"\n#EXTINF:4.0,\nd.mp4\n",
			want: &MediaPlaylist{TargetDuration: 4, MediaSequence: 7, Segments: []PlaylistSegment{
				{Seq: 7, URI: "https://cdn.example.com/live/a/a.ts", Duration: 4, Ext: "ts"},
				{Seq: 8, URI: "https://cdn.example.com/live/a/b.mp4", Duration: 4, Ext: "mp4", Discontinuity: true,
					PDT: ptime(t, "2026-12-04T00:00:00.000Z"), InitURI: "https://cdn.example.com/live/init1.mp4"},
				{Seq: 9, URI: "https://cdn.example.com/live/a/c.mp4", Duration: 4, Ext: "mp4",
					InitURI: "https://cdn.example.com/live/init1.mp4"},
				{Seq: 10, URI: "https://cdn.example.com/live/a/d.mp4", Duration: 4, Ext: "mp4",
					InitURI: "https://cdn.example.com/live/a/init2.mp4"},
			}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseMedia([]byte(tc.body), base)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got:  %+v\nwant: %+v", got, tc.want)
			}
		})
	}
}

func TestParseMaster(t *testing.T) {
	base := mustURL(t, semarangBase+"index.m3u8")
	tests := []struct {
		name       string
		body       []byte
		wantMaster bool
		wantURL    string
	}{
		{"semarang master", readTestdata(t, "master.m3u8"), true, semarangBase + "video1_stream.m3u8"},
		{"semarang variant is not master", readTestdata(t, "variant.m3u8"), false, ""},
		{
			"highest BANDWIDTH wins, not first, not AVERAGE-BANDWIDTH",
			[]byte("#EXTM3U\n" +
				"#EXT-X-STREAM-INF:BANDWIDTH=800000,AVERAGE-BANDWIDTH=9000000\nlow/index.m3u8\n" +
				"#EXT-X-STREAM-INF:BANDWIDTH=3000000,AVERAGE-BANDWIDTH=100\n/abs/high.m3u8\n" +
				"#EXT-X-STREAM-INF:BANDWIDTH=1500000\nmid.m3u8\n"),
			true, "https://livepantau.semarangkota.go.id/abs/high.m3u8",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			u, isMaster, err := ParseMaster(tc.body, base)
			if err != nil {
				t.Fatal(err)
			}
			if isMaster != tc.wantMaster {
				t.Fatalf("isMaster = %v, want %v", isMaster, tc.wantMaster)
			}
			if tc.wantMaster && (u == nil || u.String() != tc.wantURL) {
				t.Fatalf("variant = %v, want %s", u, tc.wantURL)
			}
		})
	}
}

func TestCheckLive(t *testing.T) {
	head := "#EXTM3U\n#EXT-X-TARGETDURATION:6\n"
	tail := "#EXTINF:6.0,\ns.ts\n"
	tests := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"semarang variant", string(readTestdata(t, "variant.m3u8")), false},
		{"KEY METHOD=NONE ok", head + "#EXT-X-KEY:METHOD=NONE\n" + tail, false},
		{"PLAYLIST-TYPE:EVENT ok", head + "#EXT-X-PLAYLIST-TYPE:EVENT\n" + tail, false},
		{"KEY AES-128", head + "#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n" + tail, true},
		{"KEY SAMPLE-AES", head + "#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"k\"\n" + tail, true},
		{"BYTERANGE", head + "#EXT-X-BYTERANGE:1000@0\n" + tail, true},
		{"ENDLIST", head + tail + "#EXT-X-ENDLIST\n", true},
		{"VOD", head + "#EXT-X-PLAYLIST-TYPE:VOD\n" + tail, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckLive([]byte(tc.body)); (err != nil) != tc.wantErr {
				t.Fatalf("CheckLive err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func assertPDTs(t *testing.T, got map[int64]time.Time, want map[int64]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d PDTs %v, want %d", len(got), got, len(want))
	}
	for seq, ws := range want {
		g, ok := got[seq]
		if !ok {
			t.Fatalf("seq %d missing", seq)
		}
		if d := g.Sub(mustTime(t, ws)); d < -time.Millisecond || d > time.Millisecond {
			t.Errorf("seq %d pdt = %s, want %s", seq, g.UTC().Format(time.RFC3339Nano), ws)
		}
	}
}

func seg(seq int64, dur float64, pdt *time.Time) PlaylistSegment {
	return PlaylistSegment{Seq: seq, Duration: dur, PDT: pdt, Ext: "ts"}
}

func TestPDTSemarang(t *testing.T) {
	pl, err := ParseMedia(readTestdata(t, "variant.m3u8"), mustURL(t, semarangBase+"video1_stream.m3u8"))
	if err != nil {
		t.Fatal(err)
	}
	tr := NewPDTTracker()
	fetched := mustTime(t, "2026-12-04T07:55:40.000Z")
	assertPDTs(t, tr.Assign(pl, fetched), map[int64]string{
		30189: "2026-12-04T07:55:02.691Z", // backward: 15.171 − 6.24 − 6.24
		30190: "2026-12-04T07:55:08.931Z", // backward: 15.171 − 6.24
		30191: "2026-12-04T07:55:15.171Z", // own tag
		30192: "2026-12-04T07:55:21.471Z", // own tag beats chaining (15.171+6.28 = 21.451)
	})

	// Next poll: window slid, 30191 now carries a different tag (must not change),
	// 30193 has no tag -> chained from 30192.
	pl2 := &MediaPlaylist{TargetDuration: 8, MediaSequence: 30190, Segments: []PlaylistSegment{
		seg(30190, 6.24, nil),
		seg(30191, 6.28, ptime(t, "2026-12-04T07:55:15.999Z")),
		seg(30192, 6.24, ptime(t, "2026-12-04T07:55:21.471Z")),
		seg(30193, 6.24, nil),
	}}
	assertPDTs(t, tr.Assign(pl2, fetched.Add(6*time.Second)), map[int64]string{
		30190: "2026-12-04T07:55:08.931Z",
		30191: "2026-12-04T07:55:15.171Z", // immutable
		30192: "2026-12-04T07:55:21.471Z",
		30193: "2026-12-04T07:55:27.711Z", // 21.471 + 6.24
	})

	// A tag appearing later for an already-assigned seq is ignored.
	pl3 := &MediaPlaylist{TargetDuration: 8, MediaSequence: 30193, Segments: []PlaylistSegment{
		seg(30193, 6.24, ptime(t, "2026-12-04T07:55:27.800Z")),
		seg(30194, 6.24, nil),
	}}
	assertPDTs(t, tr.Assign(pl3, fetched.Add(12*time.Second)), map[int64]string{
		30193: "2026-12-04T07:55:27.711Z",
		30194: "2026-12-04T07:55:33.951Z",
	})
}

func TestPDTChainBeatsBackward(t *testing.T) {
	tr := NewPDTTracker()
	f := mustTime(t, "2026-12-04T10:00:00.000Z")
	tr.Assign(&MediaPlaylist{MediaSequence: 10, Segments: []PlaylistSegment{
		seg(10, 6, ptime(t, "2026-12-04T09:00:00.000Z")),
	}}, f)
	got := tr.Assign(&MediaPlaylist{MediaSequence: 10, Segments: []PlaylistSegment{
		seg(10, 6, ptime(t, "2026-12-04T09:00:00.000Z")),
		seg(11, 6, nil), // chain: 09:00:06; backward from 12 would give 09:00:14
		seg(12, 6, ptime(t, "2026-12-04T09:00:20.000Z")),
	}}, f)
	assertPDTs(t, got, map[int64]string{
		10: "2026-12-04T09:00:00.000Z",
		11: "2026-12-04T09:00:06.000Z",
		12: "2026-12-04T09:00:20.000Z",
	})
}

// Playlist without any PDT: the live-edge (last) segment of the first playlist
// gets fetchedAt − duration; earlier ones go backward, later ones chain forward.
func TestPDTNoTags(t *testing.T) {
	tr := NewPDTTracker()
	f := mustTime(t, "2026-12-04T10:00:00.000Z")
	got := tr.Assign(&MediaPlaylist{MediaSequence: 100, Segments: []PlaylistSegment{
		seg(100, 6, nil), seg(101, 6, nil), seg(102, 6, nil), seg(103, 5, nil),
	}}, f)
	assertPDTs(t, got, map[int64]string{
		100: "2026-12-04T09:59:37.000Z",
		101: "2026-12-04T09:59:43.000Z",
		102: "2026-12-04T09:59:49.000Z",
		103: "2026-12-04T09:59:55.000Z",
	})
	got = tr.Assign(&MediaPlaylist{MediaSequence: 101, Segments: []PlaylistSegment{
		seg(101, 6, nil), seg(102, 6, nil), seg(103, 5, nil), seg(104, 6, nil),
	}}, f.Add(30*time.Second)) // later fetch time must not move anything
	assertPDTs(t, got, map[int64]string{
		101: "2026-12-04T09:59:43.000Z",
		102: "2026-12-04T09:59:49.000Z",
		103: "2026-12-04T09:59:55.000Z",
		104: "2026-12-04T10:00:00.000Z",
	})
}
