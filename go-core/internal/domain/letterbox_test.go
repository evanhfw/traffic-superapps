package domain

import (
	"math"
	"testing"
)

func TestNewLetterbox(t *testing.T) {
	tests := []struct {
		name string
		w, h int
		want Letterbox
	}{
		{"semarang 1280x720 (verified, spec §6.2)", 1280, 720, Letterbox{NW: 640, NH: 360, PX: 0, PY: 140}},
		{"1920x1080", 1920, 1080, Letterbox{NW: 640, NH: 360, PX: 0, PY: 140}},
		{"portrait 720x1280", 720, 1280, Letterbox{NW: 360, NH: 640, PX: 140, PY: 0}},
		{"640x480 no scale", 640, 480, Letterbox{NW: 640, NH: 480, PX: 0, PY: 80}},
		{"square 1000x1000", 1000, 1000, Letterbox{NW: 640, NH: 640, PX: 0, PY: 0}},
		{"upscale 352x288 (nh 523.6 -> 524)", 352, 288, Letterbox{NW: 640, NH: 524, PX: 0, PY: 58}},
		// 817*0.64 = 522.88: nearest even is 522, plain rounding would give odd 523.
		{"nearest even not nearest int 1000x817", 1000, 817, Letterbox{NW: 640, NH: 522, PX: 0, PY: 59}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NewLetterbox(tc.w, tc.h)
			if got != tc.want {
				t.Fatalf("NewLetterbox(%d,%d) = %+v, want %+v", tc.w, tc.h, got, tc.want)
			}
		})
	}
}

func TestUnletterbox(t *testing.T) {
	lb := Letterbox{NW: 640, NH: 360, PX: 0, PY: 140} // 1280x720
	tests := []struct {
		name         string
		x640, y640   float64
		wantX, wantY float64
	}{
		{"content top-left", 0, 140, 0, 0},
		{"content bottom-right", 640, 500, 1, 1},
		{"center", 320, 320, 0.5, 0.5},
		{"inside", 160, 230, 0.25, 0.25},
		{"top pad clamps to 0", 100, 50, 100.0 / 640, 0},
		{"bottom pad clamps to 1", 100, 600, 100.0 / 640, 1},
		{"negative clamps to 0", -10, -10, 0, 0},
		{"beyond right clamps to 1", 700, 320, 1, 0.5},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			x, y := lb.Unletterbox(tc.x640, tc.y640)
			if math.Abs(x-tc.wantX) > 1e-12 || math.Abs(y-tc.wantY) > 1e-12 {
				t.Fatalf("Unletterbox(%v,%v) = (%v,%v), want (%v,%v)", tc.x640, tc.y640, x, y, tc.wantX, tc.wantY)
			}
		})
	}

	t.Run("portrait pads x", func(t *testing.T) {
		p := Letterbox{NW: 360, NH: 640, PX: 140, PY: 0}
		x, y := p.Unletterbox(320, 320)
		if math.Abs(x-0.5) > 1e-12 || math.Abs(y-0.5) > 1e-12 {
			t.Fatalf("got (%v,%v), want (0.5,0.5)", x, y)
		}
	})
}
