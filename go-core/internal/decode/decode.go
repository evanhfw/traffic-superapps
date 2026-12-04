package decode

import (
	"context"
	"io"
	"time"

	"traffic/go-core/internal/domain"
)

// FrameSize is one 640x640 RGB24 frame.
const FrameSize = 640 * 640 * 3

// Args returns the ffmpeg arguments (without the binary name) in the exact order of spec §9.2.5.
func Args(fps int, lb domain.Letterbox) []string {
	panic("not implemented")
}

// SplitFrames reads r in FrameSize chunks. A trailing partial frame is dropped
// and reported as an error together with the complete frames.
func SplitFrames(r io.Reader) ([][]byte, error) {
	panic("not implemented")
}

// Decode runs ffmpeg with stdin = input (init+segment, or segment for TS).
func Decode(ctx context.Context, input []byte, fps int, lb domain.Letterbox) ([][]byte, error) {
	panic("not implemented")
}

// FrameTimestamp returns pdt + i/fps (spec §6.3).
func FrameTimestamp(pdt time.Time, i, fps int) time.Time {
	panic("not implemented")
}
