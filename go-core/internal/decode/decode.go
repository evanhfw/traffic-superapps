package decode

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"time"

	"traffic/go-core/internal/domain"
)

// FrameSize is one 640x640 RGB24 frame.
const FrameSize = 640 * 640 * 3

// Args returns the ffmpeg arguments (without the binary name) in the exact order of spec §9.2.5.
func Args(fps int, lb domain.Letterbox) []string {
	return []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-threads", "1",
		"-i", "pipe:0",
		"-filter_threads", "1",
		"-vf", fmt.Sprintf("fps=%d,scale=%d:%d,pad=640:640:%d:%d:color=0x727272", fps, lb.NW, lb.NH, lb.PX, lb.PY),
		"-pix_fmt", "rgb24", "-f", "rawvideo", "pipe:1",
	}
}

// SplitFrames reads r in FrameSize chunks. A trailing partial frame is dropped
// and reported as an error together with the complete frames.
func SplitFrames(r io.Reader) ([][]byte, error) {
	var frames [][]byte
	for {
		f := make([]byte, FrameSize)
		n, err := io.ReadFull(r, f)
		if err == io.EOF {
			return frames, nil
		}
		if err == io.ErrUnexpectedEOF {
			return frames, fmt.Errorf("decode: %d trailing bytes, not a full frame", n)
		}
		if err != nil {
			return frames, err
		}
		frames = append(frames, f)
	}
}

// Decode runs ffmpeg with stdin = input (init+segment, or segment for TS).
func Decode(ctx context.Context, input []byte, fps int, lb domain.Letterbox) ([][]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", Args(fps, lb)...)
	cmd.Stdin = bytes.NewReader(input)
	stderr := &cappedBuffer{max: 4096}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	frames, readErr := SplitFrames(stdout)
	if waitErr := cmd.Wait(); waitErr != nil {
		// The caller logs it, with the camera_id.
		return frames, fmt.Errorf("decode: ffmpeg failed: %w: %s", waitErr, stderr.String())
	}
	return frames, readErr
}

// FrameTimestamp returns pdt + i/fps (spec §6.3).
func FrameTimestamp(pdt time.Time, i, fps int) time.Time {
	return pdt.Add(time.Duration(i) * time.Second / time.Duration(fps))
}

// cappedBuffer drains everything written to it but keeps at most max bytes.
type cappedBuffer struct {
	buf bytes.Buffer
	max int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		if len(p) > room {
			c.buf.Write(p[:room])
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string { return c.buf.String() }
