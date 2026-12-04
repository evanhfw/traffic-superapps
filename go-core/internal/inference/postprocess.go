package inference

import "traffic/go-core/internal/domain"

// PostProcess converts Triton RawOutputContents[0] (n x 300 x 6 float32,
// little-endian) into per-frame detections (spec §9.2.7).
func PostProcess(raw []byte, n int, lb domain.Letterbox) ([][]domain.Detection, error) {
	panic("not implemented")
}
