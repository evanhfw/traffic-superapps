package hls

import (
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// RegisterRoutes adds the browser HLS endpoints (spec §9.2.10) to mux. lookup
// returns the fetcher of a running camera, or nil; it must be safe for
// concurrent use.
func RegisterRoutes(mux *http.ServeMux, lookup func(cameraID string) *Fetcher) {
	with := func(h func(w http.ResponseWriter, r *http.Request, f *Fetcher)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if f := lookup(r.PathValue("id")); f != nil {
				h(w, r, f)
				return
			}
			notFound(w)
		}
	}
	mux.HandleFunc("GET /hls/{id}/index.m3u8", with(servePlaylist))
	// ServeMux wildcards span a whole path element, so the extension is parsed here.
	mux.HandleFunc("GET /hls/{id}/init/{file}", with(serveInit))
	mux.HandleFunc("GET /hls/{id}/seg/{file}", with(serveSegment))
}

func servePlaylist(w http.ResponseWriter, _ *http.Request, f *Fetcher) {
	f.mu.RLock()
	target, segs := f.targetDuration, slices.Clone(f.processed)
	f.mu.RUnlock()
	if len(segs) == 0 {
		notFound(w)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, BuildBrowserPlaylist(f.cfg.CameraID, target, segs))
}

func serveInit(w http.ResponseWriter, r *http.Request, f *Fetcher) {
	name, ok := strings.CutSuffix(r.PathValue("file"), ".mp4")
	n, err := strconv.Atoi(name)
	if !ok || err != nil {
		notFound(w)
		return
	}
	b, ok := f.init(n)
	if !ok {
		notFound(w)
		return
	}
	serveMedia(w, "video/mp4", b)
}

func serveSegment(w http.ResponseWriter, r *http.Request, f *Fetcher) {
	name, ext, _ := strings.Cut(r.PathValue("file"), ".")
	seq, err := strconv.ParseInt(name, 10, 64)
	if err != nil {
		notFound(w)
		return
	}
	b, ok := f.segment(seq, ext)
	if !ok {
		notFound(w)
		return
	}
	ctype := "video/mp4"
	if ext == "ts" {
		ctype = "video/mp2t"
	}
	serveMedia(w, ctype, b)
}

func serveMedia(w http.ResponseWriter, ctype string, b []byte) {
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "max-age=60")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
}

// notFound writes the API error format of spec §9.2.2.
func notFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, `{"error":"not found"}`)
}
