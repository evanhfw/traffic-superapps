package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"traffic/go-core/internal/domain"
	"traffic/go-core/internal/frames"
)

type fakeCameras struct {
	mu   sync.Mutex
	list []domain.Camera
}

func (f *fakeCameras) Insert(_ context.Context, c domain.Camera) (domain.Camera, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c.ID = fmt.Sprintf("cam%d", len(f.list))
	f.list = append(f.list, c)
	return c, nil
}

func (f *fakeCameras) Get(_ context.Context, id string) (domain.Camera, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.list {
		if c.ID == id {
			return c, nil
		}
	}
	return domain.Camera{}, errors.New("not found")
}

func (f *fakeCameras) ListActive(context.Context) ([]domain.Camera, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.Camera(nil), f.list...), nil
}

func (f *fakeCameras) Update(_ context.Context, c domain.Camera) (domain.Camera, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.list {
		if f.list[i].ID == c.ID {
			f.list[i] = c
		}
	}
	return c, nil
}

func (f *fakeCameras) CountActive(context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.list), nil
}

func TestCreateCameraTokenAndLimit(t *testing.T) {
	cams := &fakeCameras{}
	m := NewManager(cams, frames.NewStore(), func(_ context.Context, u string, _ map[string]string) (*StreamInfo, error) {
		if u == "bad" {
			return nil, errors.New("nope")
		}
		return &StreamInfo{VariantURL: "https://127.0.0.1/x.m3u8", SourceFPS: 8, Width: 1280, Height: 720}, nil
	})
	defer m.Stop()
	nop := http.NotFoundHandler()
	h := (&Server{Token: "secret", Cameras: cams, Manager: m, Metrics: nop, Overlay: nop}).Handler()
	post := func(auth, body string) int {
		r := httptest.NewRequest("POST", "/api/cameras", strings.NewReader(body))
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	ok := `{"name":"a","stream_url":"good"}`
	for _, tc := range []struct {
		auth, body string
		want       int
	}{
		{"", ok, 401},
		{"Bearer wrong", ok, 401},
		{"Bearer secret", `{`, 400},
		{"Bearer secret", `{"name":"","stream_url":"good"}`, 422},
		{"Bearer secret", `{"name":"a","stream_url":"good","target_fps":0}`, 422},
		{"Bearer secret", `{"name":"a","stream_url":"bad"}`, 422},
	} {
		if got := post(tc.auth, tc.body); got != tc.want {
			t.Errorf("auth=%q body=%s: %d, want %d", tc.auth, tc.body, got, tc.want)
		}
	}

	codes := make(chan int, 8)
	for range cap(codes) {
		go func() { codes <- post("Bearer secret", ok) }()
	}
	count := map[int]int{}
	for range cap(codes) {
		count[<-codes]++
	}
	if count[201] != 2 || count[409] != 6 {
		t.Fatalf("status codes = %v, want 2x201 and 6x409", count)
	}
}

func TestRevalidatePersistsChangedStreamParameters(t *testing.T) {
	cams := &fakeCameras{}
	c, _ := cams.Insert(context.Background(), domain.Camera{TargetFPS: 10, SourceFPS: 25, FrameWidth: 640, FrameHeight: 480})
	m := NewManager(cams, frames.NewStore(), func(context.Context, string, map[string]string) (*StreamInfo, error) {
		return &StreamInfo{VariantURL: "v", SourceFPS: 8, Width: 1280, Height: 720}, nil
	})
	defer m.Stop()
	w := &worker{m: m, cam: c, log: testLogger()}
	if u, err := w.revalidate(context.Background()); err != nil || u != "v" {
		t.Fatalf("revalidate = %q, %v", u, err)
	}
	got, _ := cams.Get(context.Background(), c.ID)
	if got.SourceFPS != 8 || got.FrameWidth != 1280 || got.FrameHeight != 720 {
		t.Fatalf("stored %+v", got)
	}
	if w.fps != 8 || w.lb != (domain.Letterbox{NW: 640, NH: 360, PX: 0, PY: 140}) {
		t.Fatalf("fps=%d letterbox=%+v", w.fps, w.lb)
	}
}

func testLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }
