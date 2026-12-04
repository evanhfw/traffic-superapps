package inference

import (
	"encoding/binary"
	"fmt"
	"math"

	"traffic/go-core/internal/domain"
)

const (
	ppRows    = 300
	ppCols    = 6
	ppMinConf = 0.25
)

var ppClassNames = map[int]string{
	1: "bicycle",
	2: "car",
	3: "motorcycle",
	5: "bus",
	7: "truck",
}

// PostProcess converts Triton RawOutputContents[0] (n x 300 x 6 float32,
// little-endian) into per-frame detections (spec §9.2.7).
func PostProcess(raw []byte, n int, lb domain.Letterbox) ([][]domain.Detection, error) {
	need := n * ppRows * ppCols * 4
	if n < 0 || len(raw) != need {
		return nil, fmt.Errorf("inference: raw output is %d bytes, want %d for n=%d", len(raw), need, n)
	}

	out := make([][]domain.Detection, n)
	for b := range n {
		frame := make([]domain.Detection, 0, ppRows)
		base := b * ppRows * ppCols * 4
		for k := range ppRows {
			off := base + k*ppCols*4
			x1 := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off:])))
			y1 := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off+4:])))
			x2 := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off+8:])))
			y2 := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off+12:])))
			conf := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off+16:])))
			if conf < ppMinConf {
				continue
			}
			classID := int(math.Round(float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off+20:])))))
			name, ok := ppClassNames[classID]
			if !ok {
				continue
			}
			x1, y1 = lb.Unletterbox(x1, y1)
			x2, y2 = lb.Unletterbox(x2, y2)
			if x2-x1 <= 0 || y2-y1 <= 0 {
				continue
			}
			frame = append(frame, domain.Detection{
				X1: x1, Y1: y1, X2: x2, Y2: y2,
				Conf: conf, ClassID: classID, ClassName: name,
			})
		}
		out[b] = frame
	}
	return out, nil
}
