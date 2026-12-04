package hls

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNewSegments(t *testing.T) {
	var segs []PlaylistSegment
	for i := int64(10); i < 16; i++ {
		segs = append(segs, PlaylistSegment{Seq: i})
	}
	for _, tc := range []struct {
		last int64
		want []int64
		disc bool
	}{
		{-1, []int64{15}, false},
		{15, nil, false},
		{12, []int64{13, 14, 15}, false},
		{11, []int64{13, 14, 15}, true},
	} {
		var got []int64
		out := newSegments(segs, tc.last)
		for _, s := range out {
			got = append(got, s.Seq)
		}
		if !slices.Equal(got, tc.want) || (len(out) > 0 && out[0].Discontinuity != tc.disc) {
			t.Errorf("lastSeq %d: got %v (%+v)", tc.last, got, out)
		}
	}
}

func TestBackoffDelay(t *testing.T) {
	for i, want := range []int{1, 2, 4, 8, 16, 30, 30} {
		if got := backoffDelay(i); got != time.Duration(want)*time.Second {
			t.Errorf("step %d: %v", i, got)
		}
	}
}

func TestFetcherAndHandlers(t *testing.T) {
	last, segFails := 3, 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Referer") != "ref" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch {
		case r.URL.Path == "/v.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:6\n#EXT-X-MEDIA-SEQUENCE:1\n#EXT-X-MAP:URI=\"i.mp4\"\n")
			for i := 1; i <= last; i++ {
				fmt.Fprintf(w, "#EXTINF:6,\ns%d.m4s\n", i)
			}
		case segFails > 0:
			segFails--
			w.WriteHeader(http.StatusBadGateway)
		default:
			fmt.Fprint(w, r.URL.Path)
		}
	}))
	defer up.Close()

	var got []Segment
	var procErr error
	validations := 0
	f := NewFetcher(Config{
		CameraID: "cam", Headers: map[string]string{"Referer": "ref"},
		Revalidate: func(context.Context) (string, error) { validations++; return up.URL + "/v.m3u8", nil },
		Process: func(_ context.Context, s Segment) error {
			if procErr == nil {
				got = append(got, s)
			}
			return procErr
		},
	})
	clock := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	f.client = up.Client() // netsafe blocks loopback
	f.now = func() time.Time { return clock }
	f.sleep = func(context.Context, time.Duration) {}

	mux := http.NewServeMux()
	RegisterRoutes(mux, func(id string) *Fetcher {
		if id == "cam" {
			return f
		}
		return nil
	})
	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		return w
	}
	ctx := context.Background()
	if c := get("/hls/cam/index.m3u8").Code; c != 404 {
		t.Fatalf("empty playlist: %d", c)
	}

	segFails = 2 // both retries needed
	if d := f.step(ctx); d != 3*time.Second || len(got) != 1 || got[0].Seq != 3 || string(got[0].Data) != "/i.mp4/s3.m4s" {
		t.Fatalf("first round: %v %+v", d, got)
	}

	last, procErr = 4, errors.New("boom")
	for i := range 5 {
		if d := f.step(ctx); d != backoffDelay(i) || f.Status() != StatusRetrying {
			t.Fatalf("failure %d: %v %s", i, d, f.Status())
		}
	}
	body := get("/hls/cam/index.m3u8").Body.String()
	if !strings.Contains(body, "seg/3.mp4") || strings.Contains(body, "seg/4.mp4") {
		t.Fatalf("unprocessed segment listed:\n%s", body)
	}

	procErr = nil
	f.step(ctx)
	if validations != 2 || f.Status() != StatusRunning || got[len(got)-1].Seq != 4 {
		t.Fatalf("recovery: validations %d, %s", validations, f.Status())
	}
	clock = clock.Add(18 * time.Second) // stall: 3 x target duration
	if d := f.step(ctx); d != 30*time.Second || f.Status() != StatusRetrying {
		t.Fatalf("stall: %v %s", d, f.Status())
	}
	last = 5
	f.step(ctx)
	clock = clock.Add(60 * time.Second)
	last = 6
	f.step(ctx)
	if f.backoffStep != 0 {
		t.Fatalf("backoff not reset: %d", f.backoffStep)
	}

	for p, want := range map[string]string{
		"/hls/cam/index.m3u8": "application/vnd.apple.mpegurl",
		"/hls/cam/init/0.mp4": "video/mp4",
		"/hls/cam/seg/6.mp4":  "video/mp4",
	} {
		w := get(p)
		cc := "max-age=60"
		if strings.HasSuffix(p, "m3u8") {
			cc = "no-cache"
		}
		if w.Code != 200 || w.Header().Get("Content-Type") != want || w.Header().Get("Cache-Control") != cc {
			t.Errorf("%s: %d %v", p, w.Code, w.Header())
		}
	}
	for _, p := range []string{"/hls/x/index.m3u8", "/hls/cam/init/1.mp4", "/hls/cam/init/0.ts", "/hls/cam/seg/6.ts", "/hls/cam/seg/99.mp4", "/hls/cam/seg/abc"} {
		if c := get(p).Code; c != 404 {
			t.Errorf("%s: %d", p, c)
		}
	}
	for i := int64(100); i < 115; i++ {
		f.store(cachedSegment{seq: i, ext: "mp4"})
	}
	if len(f.cache) != segmentCacheLen || f.cache[0].seq != 105 {
		t.Errorf("cache: %d", len(f.cache))
	}

	cctx, cancel := context.WithCancel(ctx)
	f.sleep = func(context.Context, time.Duration) { cancel() }
	f.Run(cctx)
}
