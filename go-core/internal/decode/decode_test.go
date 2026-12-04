package decode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"traffic/go-core/internal/domain"
)

var semarangLB = domain.Letterbox{NW: 640, NH: 360, PX: 0, PY: 140}

func TestArgs(t *testing.T) {
	want := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-threads", "1",
		"-i", "pipe:0",
		"-filter_threads", "1",
		"-vf", "fps=8,scale=640:360,pad=640:640:0:140:color=0x727272",
		"-pix_fmt", "rgb24", "-f", "rawvideo", "pipe:1",
	}
	if got := Args(8, semarangLB); !reflect.DeepEqual(got, want) {
		t.Fatalf("Args =\n%q\nwant\n%q", got, want)
	}

	portrait := domain.Letterbox{NW: 360, NH: 640, PX: 140, PY: 0}
	if got := Args(5, portrait)[11]; got != "fps=5,scale=360:640,pad=640:640:140:0:color=0x727272" {
		t.Fatalf("-vf = %q", got)
	}
}

func TestSplitFrames(t *testing.T) {
	frame := func(b byte) []byte { return bytes.Repeat([]byte{b}, FrameSize) }
	tests := []struct {
		name       string
		in         []byte
		wantFrames int
		wantErr    bool
	}{
		{"empty", nil, 0, false},
		{"one", frame(1), 1, false},
		{"three", bytes.Join([][]byte{frame(1), frame(2), frame(3)}, nil), 3, false},
		{"two plus partial", append(bytes.Join([][]byte{frame(1), frame(2)}, nil), 1, 2, 3, 4, 5), 2, true},
		{"only partial", []byte{1, 2, 3}, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SplitFrames(bytes.NewReader(tc.in))
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if len(got) != tc.wantFrames {
				t.Fatalf("frames = %d, want %d", len(got), tc.wantFrames)
			}
			for i, f := range got {
				if len(f) != FrameSize || f[0] != byte(i+1) || f[FrameSize-1] != byte(i+1) {
					t.Fatalf("frame %d wrong content/size %d", i, len(f))
				}
			}
			// frames must be independent copies (immutable, spec §9.2.5)
			if len(got) >= 2 && &got[0][0] == &got[1][0] {
				t.Fatal("frames share memory")
			}
		})
	}
}

func TestFrameTimestamp(t *testing.T) {
	pdt := time.Date(2026, 12, 4, 7, 55, 21, 471_000_000, time.UTC)
	tests := []struct {
		i, fps int
		want   string
	}{
		{0, 8, "2026-12-04T07:55:21.471Z"},
		{1, 8, "2026-12-04T07:55:21.596Z"},
		{8, 8, "2026-12-04T07:55:22.471Z"},
		{48, 8, "2026-12-04T07:55:27.471Z"},
		{3, 10, "2026-12-04T07:55:21.771Z"},
	}
	for _, tc := range tests {
		got := FrameTimestamp(pdt, tc.i, tc.fps).UTC().Format("2006-01-02T15:04:05.000Z")
		if got != tc.want {
			t.Errorf("FrameTimestamp(i=%d,fps=%d) = %s, want %s", tc.i, tc.fps, got, tc.want)
		}
	}
}

// Real Semarang segment. Verified with ffmpeg 7.1.5 (Debian trixie): 49 frames,
// frame 0 byte-identical to frame_0_letterbox_640x640.rgb.
func TestDecodeSemarangSegment(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not in PATH")
	}
	dir := filepath.Join("..", "..", "..", "testdata", "semarang")
	read := func(n string) []byte {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	input := append(read("ee9624cbca19_video1_init.mp4"), read("ee9624cbca19_video1_seg30192.mp4")...)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	frames, err := Decode(ctx, input, 8, semarangLB)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 49 {
		t.Fatalf("frames = %d, want 49 (= %d bytes)", len(frames), 49*FrameSize)
	}
	for i, f := range frames {
		if len(f) != FrameSize {
			t.Fatalf("frame %d size %d", i, len(f))
		}
	}
	sum := sha256.Sum256(frames[0])
	const want = "ed91cd60a9c8a8281fa22a385b715e5c5a5d86c245786cc2d98e1629919a7c90"
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("frame 0 sha256 = %s, want %s (frame_0_letterbox_640x640.rgb)", got, want)
	}
}
