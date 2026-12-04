package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"traffic/go-core/internal/hls"
	"traffic/go-core/internal/netsafe"
)

const (
	maxStreamURLLen  = 2048
	maxHeaderValue   = 512
	playlistTimeout  = 10 * time.Second
	segmentTimeout   = 20 * time.Second // same as the fetcher, spec §9.2.4 step 5
	ffprobeTimeout   = 30 * time.Second // same as ffmpeg, spec §9.2.5
	ffprobeStderrMax = 4096
)

// StreamInfo is the result of a successful camera validation (spec §9.2.3).
type StreamInfo struct {
	VariantURL string
	SourceFPS  int
	Width      int
	Height     int
}

// ValidateStreamURL checks spec §9.2.3 step 1.
func ValidateStreamURL(raw string) error {
	if len(raw) > maxStreamURLLen {
		return fmt.Errorf("stream_url: longer than %d characters", maxStreamURLLen)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("stream_url: not a valid URL") // the parse error would echo credentials
	}
	if u.Scheme != "https" || u.Host == "" {
		return errors.New("stream_url: must be an https URL")
	}
	if u.User != nil {
		return errors.New("stream_url: userinfo is not allowed")
	}
	return nil
}

// ValidateHeaders checks spec §9.2.3 step 2.
func ValidateHeaders(headers map[string]string) error {
	for k, v := range headers {
		if k != "User-Agent" && k != "Referer" {
			return fmt.Errorf("headers: %q is not allowed (only User-Agent and Referer)", k)
		}
		if utf8.RuneCountInString(v) > maxHeaderValue {
			return fmt.Errorf("headers: %s is longer than %d characters", k, maxHeaderValue)
		}
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("headers: %s must not contain CR or LF", k)
		}
	}
	return nil
}

// ValidateCamera runs spec §9.2.3 steps 1-9. Production callers must pass a
// client from netsafe.NewClient (spec §10) and bound ctx (20 s for POST).
func ValidateCamera(ctx context.Context, client *http.Client, streamURL string, headers map[string]string) (*StreamInfo, error) {
	if err := ValidateStreamURL(streamURL); err != nil {
		return nil, err
	}
	if err := ValidateHeaders(headers); err != nil {
		return nil, err
	}
	get := func(u string, timeout time.Duration, limit int64) ([]byte, *url.URL, error) {
		return download(ctx, client, u, headers, timeout, limit)
	}

	body, base, err := get(streamURL, playlistTimeout, netsafe.MaxPlaylistBytes)
	if err != nil {
		return nil, fmt.Errorf("playlist: %w", err)
	}
	variant, isMaster, err := hls.ParseMaster(body, base)
	if err != nil {
		return nil, fmt.Errorf("master playlist: %w", err)
	}
	variantURL := streamURL
	if isMaster {
		variantURL = variant.String()
		if body, base, err = get(variantURL, playlistTimeout, netsafe.MaxPlaylistBytes); err != nil {
			return nil, fmt.Errorf("variant playlist: %w", err)
		}
	}
	if err := hls.CheckLive(body); err != nil {
		return nil, err
	}
	pl, err := hls.ParseMedia(body, base)
	if err != nil {
		return nil, err
	}
	if len(pl.Segments) == 0 {
		return nil, errors.New("variant playlist: no segments")
	}
	seg := pl.Segments[len(pl.Segments)-1]
	if !(seg.Duration > 0) {
		return nil, fmt.Errorf("variant playlist: invalid segment duration %v", seg.Duration)
	}

	var input []byte
	if seg.InitURI != "" {
		if input, _, err = get(seg.InitURI, segmentTimeout, netsafe.MaxSegmentBytes); err != nil {
			return nil, fmt.Errorf("init segment: %w", err)
		}
	}
	data, _, err := get(seg.URI, segmentTimeout, netsafe.MaxSegmentBytes)
	if err != nil {
		return nil, fmt.Errorf("segment: %w", err)
	}

	info, frames, err := probe(ctx, append(input, data...))
	if err != nil {
		return nil, err
	}
	info.VariantURL = variantURL
	info.SourceFPS = sourceFPS(frames, seg.Duration)
	return info, nil
}

// download returns the body and the final URL (after redirects), which is the
// base for relative references inside a playlist.
func download(ctx context.Context, client *http.Client, u string, headers map[string]string, timeout time.Duration, limit int64) ([]byte, *url.URL, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("HTTP status %d", resp.StatusCode)
	}
	body, err := netsafe.ReadLimited(resp.Body, limit)
	if err != nil {
		return nil, nil, err
	}
	return body, resp.Request.URL, nil
}

// probe runs spec §9.2.3 steps 7-8; ffprobe only ever reads stdin (spec §10).
func probe(ctx context.Context, input []byte) (*StreamInfo, int, error) {
	ctx, cancel := context.WithTimeout(ctx, ffprobeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-count_frames", "-select_streams", "v:0",
		"-show_entries", "stream=codec_name,width,height,nb_read_frames", "-of", "json", "-i", "pipe:0")
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := stderr.Bytes()
		return nil, 0, fmt.Errorf("ffprobe: %w: %s", err, msg[:min(len(msg), ffprobeStderrMax)])
	}
	return parseProbe(out)
}

func parseProbe(out []byte) (*StreamInfo, int, error) {
	var res struct {
		Streams []struct {
			CodecName    string `json:"codec_name"`
			Width        int    `json:"width"`
			Height       int    `json:"height"`
			NbReadFrames string `json:"nb_read_frames"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, 0, fmt.Errorf("ffprobe: bad output: %w", err)
	}
	if len(res.Streams) == 0 {
		return nil, 0, errors.New("ffprobe: no video stream")
	}
	s := res.Streams[0]
	if s.CodecName != "h264" && s.CodecName != "hevc" {
		return nil, 0, fmt.Errorf("unsupported codec %q (need h264 or hevc)", s.CodecName)
	}
	if s.Width <= 0 || s.Height <= 0 {
		return nil, 0, fmt.Errorf("invalid resolution %dx%d", s.Width, s.Height)
	}
	frames, err := strconv.Atoi(s.NbReadFrames)
	if err != nil || frames <= 0 {
		return nil, 0, fmt.Errorf("no decodable frames (nb_read_frames=%q)", s.NbReadFrames)
	}
	return &StreamInfo{Width: s.Width, Height: s.Height}, frames, nil
}

// sourceFPS is spec §9.2.3 step 9.
func sourceFPS(frames int, duration float64) int {
	return int(min(max(math.Round(float64(frames)/duration), 1), 30))
}
