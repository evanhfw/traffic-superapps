package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"traffic/go-core/internal/netsafe"
)

func TestValidateStreamURLAndHeaders(t *testing.T) {
	if err := ValidateStreamURL("https://example.com/a.m3u8"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"", "http://example.com/a", "https:///a", "https://u:p@example.com/a",
		"https://u@example.com/a", "https://example.com/" + strings.Repeat("a", 2048)} {
		if ValidateStreamURL(u) == nil {
			t.Errorf("accepted URL %.40q", u)
		}
	}
	if err := ValidateHeaders(map[string]string{"User-Agent": strings.Repeat("a", 512), "Referer": "x"}); err != nil {
		t.Fatal(err)
	}
	for _, h := range []map[string]string{{"Cookie": "a"}, {"user-agent": "a"}, {"Referer": "a\r"},
		{"Referer": "a\nb"}, {"User-Agent": strings.Repeat("a", 513)}} {
		if ValidateHeaders(h) == nil {
			t.Errorf("accepted headers %.40v", h)
		}
	}
}

func TestSourceFPSAndProbeRules(t *testing.T) {
	for _, c := range []struct {
		frames int
		dur    float64
		want   int
	}{{50, 6.24, 8}, {1, 10, 1}, {600, 6, 30}} {
		if got := sourceFPS(c.frames, c.dur); got != c.want {
			t.Errorf("sourceFPS(%d, %v) = %d, want %d", c.frames, c.dur, got, c.want)
		}
	}
	for _, out := range []string{`{"streams":[]}`,
		`{"streams":[{"codec_name":"vp9","width":1,"height":1,"nb_read_frames":"1"}]}`,
		`{"streams":[{"codec_name":"h264","width":0,"height":1,"nb_read_frames":"1"}]}`,
		`{"streams":[{"codec_name":"h264","width":1,"height":1,"nb_read_frames":"0"}]}`} {
		if _, _, err := parseProbe([]byte(out)); err == nil {
			t.Errorf("accepted %s", out)
		}
	}
}

func TestValidateCameraRejects(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/vod.m3u8":
			w.Write([]byte("#EXTM3U\n#EXTINF:6,\na.ts\n#EXT-X-ENDLIST\n"))
		case "/empty.m3u8":
			w.Write([]byte("#EXTM3U\n"))
		case "/big.m3u8":
			w.Write(make([]byte, netsafe.MaxPlaylistBytes+1))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for path, want := range map[string]string{"/vod.m3u8": "ENDLIST", "/empty.m3u8": "no segments",
		"/big.m3u8": "too large", "/missing.m3u8": "404"} {
		_, err := ValidateCamera(context.Background(), srv.Client(), srv.URL+path, nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", path, err, want)
		}
	}
	_, err := ValidateCamera(context.Background(), netsafe.NewClient(time.Second), srv.URL+"/vod.m3u8", nil)
	if err == nil || !strings.Contains(err.Error(), "blocked address") {
		t.Errorf("netsafe client: err = %v", err)
	}
}

func TestValidateCameraSemarang(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	const dir = "../../../testdata/semarang/"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "test-agent" {
			http.Error(w, "missing header", http.StatusForbidden)
			return
		}
		name := map[string]string{"/index.m3u8": "master.m3u8", "/video1_stream.m3u8": "variant.m3u8"}[r.URL.Path]
		if name == "" {
			name = strings.TrimPrefix(r.URL.Path, "/")
		}
		http.ServeFile(w, r, dir+name)
	}))
	defer srv.Close()
	got, err := ValidateCamera(context.Background(), srv.Client(), srv.URL+"/index.m3u8",
		map[string]string{"User-Agent": "test-agent"})
	if err != nil {
		t.Fatal(err)
	}
	want := StreamInfo{VariantURL: srv.URL + "/video1_stream.m3u8", SourceFPS: 8, Width: 1280, Height: 720}
	if *got != want {
		t.Fatalf("got %+v, want %+v", *got, want)
	}
}
