package inference

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"traffic/go-core/internal/domain"
)

var semarangLB = domain.Letterbox{NW: 640, NH: 360, PX: 0, PY: 140}

func golden(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "golden", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func assertDets(t *testing.T, got, want []domain.Detection) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d detections, want %d\ngot:  %+v\nwant: %+v", len(got), len(want), got, want)
	}
	near := func(a, b float64) bool { return math.Abs(a-b) <= 1e-6 }
	for i := range want {
		g, w := got[i], want[i]
		if !near(g.X1, w.X1) || !near(g.Y1, w.Y1) || !near(g.X2, w.X2) || !near(g.Y2, w.Y2) ||
			!near(g.Conf, w.Conf) || g.ClassID != w.ClassID || g.ClassName != w.ClassName {
			t.Errorf("detection %d = %+v, want %+v", i, g, w)
		}
	}
}

// ONNX Runtime output of model.onnx on frame_0 (testdata/golden, make_golden.py).
func TestPostProcessGolden(t *testing.T) {
	raw := golden(t, "frame_0_output0.f32le")
	var meta struct {
		Expected []domain.Detection `json:"expected_detections"`
	}
	if err := json.Unmarshal(golden(t, "frame_0_output0.json"), &meta); err != nil {
		t.Fatal(err)
	}
	if len(meta.Expected) == 0 {
		t.Fatal("golden has no expected detections")
	}
	got, err := PostProcess(raw, 1, semarangLB)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("frames = %d, want 1", len(got))
	}
	assertDets(t, got[0], meta.Expected)
}

type row [6]float32

func encode(frames ...[]row) []byte {
	var out []byte
	for _, rows := range frames {
		full := make([]row, 300)
		copy(full, rows)
		for _, r := range full {
			for _, v := range r {
				out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
			}
		}
	}
	return out
}

func TestPostProcessSynthetic(t *testing.T) {
	// frame 0
	f0 := []row{
		{0, 140, 640, 500, 0.9, 2},           // whole content -> car (0,0,1,1)
		{160, 230, 320, 320, 0.25, 7},        // conf exactly 0.25 kept -> truck
		{160, 230, 320, 320, 0.2499, 2},      // conf < 0.25 dropped
		{160, 230, 320, 320, 0.95, 0},        // person dropped
		{160, 230, 320, 320, 0.95, 6},        // train dropped
		{160, 230, 320, 320, 0.8, 2.9999998}, // float class rounds to 3 -> motorcycle
		{100, 10, 200, 120, 0.8, 5},          // entirely in top pad -> zero height dropped
		{100, 100, 200, 200, 0.7, 1},         // partially in pad -> y1 clamped to 0, bicycle
		{-20, 600, 700, 700, 0.6, 5},         // entirely in bottom pad -> dropped
	}
	// frame 1
	f1 := []row{{320, 320, 480, 410, 0.5, 5}}

	got, err := PostProcess(encode(f0, f1), 2, semarangLB)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("frames = %d, want 2", len(got))
	}
	assertDets(t, got[0], []domain.Detection{
		{X1: 0, Y1: 0, X2: 1, Y2: 1, Conf: 0.9, ClassID: 2, ClassName: "car"},
		{X1: 0.25, Y1: 0.25, X2: 0.5, Y2: 0.5, Conf: 0.25, ClassID: 7, ClassName: "truck"},
		{X1: 0.25, Y1: 0.25, X2: 0.5, Y2: 0.5, Conf: float64(float32(0.8)), ClassID: 3, ClassName: "motorcycle"},
		{X1: 100.0 / 640, Y1: 0, X2: 200.0 / 640, Y2: 60.0 / 360, Conf: float64(float32(0.7)), ClassID: 1, ClassName: "bicycle"},
	})
	assertDets(t, got[1], []domain.Detection{
		{X1: 0.5, Y1: 0.5, X2: 0.75, Y2: 0.75, Conf: 0.5, ClassID: 5, ClassName: "bus"},
	})

	t.Run("empty frame yields empty slice", func(t *testing.T) {
		got, err := PostProcess(encode(nil), 1, semarangLB)
		if err != nil || len(got) != 1 || len(got[0]) != 0 {
			t.Fatalf("got %v, %v", got, err)
		}
	})
}

func TestPostProcessBadLength(t *testing.T) {
	if _, err := PostProcess(encode(nil), 2, semarangLB); err == nil {
		t.Fatal("n=2 with 1 frame of data: want error")
	}
	if _, err := PostProcess(encode(nil)[:100], 1, semarangLB); err == nil {
		t.Fatal("truncated raw: want error")
	}
}
