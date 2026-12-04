package hls

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"traffic/go-core/internal/metrics"
	"traffic/go-core/internal/netsafe"
)

// Camera ingest status (spec §9.2.2).
const (
	StatusRunning  = "running"
	StatusRetrying = "retrying"
)

const (
	playlistTimeout = 10 * time.Second
	downloadTimeout = 20 * time.Second
	downloadRetries = 2
	retryDelay      = time.Second
	backoffReset    = 60 * time.Second
	revalidateEvery = 5 // consecutive failed rounds
	segmentCacheLen = 10
	browserLen      = 6
	maxNewSegments  = 3
)

// Segment is one downloaded media segment handed to Config.Process.
type Segment struct {
	BrowserSegment
	Data []byte // init+segment for fMP4, segment only for TS
}

// Config configures the fetcher of one camera.
type Config struct {
	CameraID string
	Headers  map[string]string
	// Revalidate runs the spec §9.2.3 validation and returns the variant
	// playlist URL. It is called when Run starts and again after every 5
	// consecutive failed rounds. Applying resolution or source_fps changes is
	// the callee's job.
	Revalidate func(ctx context.Context) (variantURL string, err error)
	// Process is called sequentially for each new segment and must return only
	// when the segment is fully handled. Only segments for which it returns nil
	// are listed in the browser playlist.
	Process func(ctx context.Context, s Segment) error
}

// Fetcher pulls the live HLS stream of one camera (spec §9.2.4) and caches what
// the browser needs (spec §9.2.10).
type Fetcher struct {
	cfg    Config
	log    *slog.Logger
	client *http.Client
	now    func() time.Time
	sleep  func(ctx context.Context, d time.Duration)

	// Owned by the Run goroutine.
	variantURL   string
	revalidate   bool
	lastSeq      int64
	lastNewAt    time.Time
	pdt          *PDTTracker
	initIDs      map[string]int // init URI -> initID, in order of first appearance
	failures     int            // consecutive failed rounds
	backoffStep  int
	healthySince time.Time // first successful round since the last failure

	mu             sync.RWMutex
	status         string
	targetDuration int
	inits          map[int][]byte
	cache          []cachedSegment  // last 10 downloaded segments
	processed      []BrowserSegment // last 6 processed segments
}

type cachedSegment struct {
	seq  int64
	ext  string
	data []byte
}

// roundError is a failed round tagged with its ingest_errors_total stage.
type roundError struct {
	stage string // playlist, download or decode
	err   error
}

func (e *roundError) Error() string { return e.stage + ": " + e.err.Error() }
func (e *roundError) Unwrap() error { return e.err }

// NewFetcher returns a fetcher that does nothing until Run is called.
func NewFetcher(cfg Config) *Fetcher {
	return &Fetcher{
		cfg:        cfg,
		log:        slog.Default().With("camera_id", cfg.CameraID),
		client:     netsafe.NewClient(downloadTimeout),
		now:        time.Now,
		sleep:      sleepCtx,
		revalidate: true,
		lastSeq:    -1,
		pdt:        NewPDTTracker(),
		initIDs:    map[string]int{},
		status:     StatusRunning,
		inits:      map[int][]byte{},
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// Status returns StatusRunning or StatusRetrying.
func (f *Fetcher) Status() string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.status
}

// Run loops until ctx is cancelled. It must be called once; wait for it to
// return before starting a replacement fetcher for the same camera.
func (f *Fetcher) Run(ctx context.Context) {
	id := f.cfg.CameraID
	metrics.IngestUp.WithLabelValues(id).Set(0)
	defer func() {
		metrics.IngestUp.DeleteLabelValues(id)
		metrics.IngestSegmentAge.Delete(id)
	}()
	for ctx.Err() == nil {
		f.sleep(ctx, f.step(ctx))
	}
}

// step runs one round and returns how long to wait before the next one.
func (f *Fetcher) step(ctx context.Context) time.Duration {
	err := f.round(ctx)
	if ctx.Err() != nil {
		return 0
	}
	if err != nil {
		stage := "playlist"
		var re *roundError
		if errors.As(err, &re) {
			stage = re.stage
		}
		metrics.IngestErrors.WithLabelValues(f.cfg.CameraID, stage).Inc()
		f.setStatus(StatusRetrying, 0)
		f.healthySince = time.Time{}
		f.failures++
		if f.failures%revalidateEvery == 0 {
			f.revalidate = true
		}
		d := backoffDelay(f.backoffStep)
		f.backoffStep++
		f.log.Warn("ingest round failed", "stage", stage, "error", err, "retry_in", d.String())
		return d
	}
	f.failures = 0
	f.setStatus(StatusRunning, 1)
	if f.healthySince.IsZero() {
		f.healthySince = f.now()
	}
	if f.now().Sub(f.healthySince) >= backoffReset {
		f.backoffStep = 0
	}
	return max(time.Second, time.Duration(f.targetDuration)*time.Second/2)
}

// backoffDelay returns 1s, 2s, 4s, 8s, 16s, then 30s for step 0, 1, ...
func backoffDelay(step int) time.Duration {
	if step >= 5 {
		return 30 * time.Second
	}
	return time.Second << step
}

func (f *Fetcher) setStatus(s string, up float64) {
	f.mu.Lock()
	f.status = s
	f.mu.Unlock()
	metrics.IngestUp.WithLabelValues(f.cfg.CameraID).Set(up)
}

func (f *Fetcher) round(ctx context.Context) error {
	if f.revalidate {
		u, err := f.cfg.Revalidate(ctx)
		if err != nil {
			return &roundError{"playlist", fmt.Errorf("revalidate: %w", err)}
		}
		f.variantURL, f.revalidate = u, false
	}

	pctx, cancel := context.WithTimeout(ctx, playlistTimeout)
	body, base, err := f.get(pctx, f.variantURL, netsafe.MaxPlaylistBytes)
	cancel()
	if err != nil {
		return &roundError{"playlist", err}
	}
	fetchedAt := f.now()
	pl, err := ParseMedia(body, base)
	if err != nil {
		return &roundError{"playlist", err}
	}
	if pl.TargetDuration <= 0 || len(pl.Segments) == 0 {
		return &roundError{"playlist", errors.New("playlist without target duration or segments")}
	}
	f.mu.Lock()
	f.targetDuration = pl.TargetDuration
	f.mu.Unlock()
	pdts := f.pdt.Assign(pl, fetchedAt)
	for _, s := range pl.Segments { // number inits in playlist order, including skipped segments
		if _, ok := f.initIDs[s.InitURI]; !ok && s.InitURI != "" {
			f.initIDs[s.InitURI] = len(f.initIDs)
		}
	}

	fresh := newSegments(pl.Segments, f.lastSeq)
	if len(fresh) == 0 {
		if f.now().Sub(f.lastNewAt) >= 3*time.Duration(pl.TargetDuration)*time.Second {
			return &roundError{"playlist", fmt.Errorf("no new segment after seq %d", f.lastSeq)}
		}
		return nil
	}
	for _, s := range fresh {
		pdt, ok := pdts[s.Seq]
		if !ok {
			return &roundError{"playlist", fmt.Errorf("no canonical PDT for seq %d", s.Seq)}
		}
		if err := f.handle(ctx, s, pdt); err != nil {
			return err
		}
		f.lastSeq, f.lastNewAt = s.Seq, f.now()
	}
	return nil
}

// newSegments selects what to process (spec §9.2.4 step 4): only the live edge
// on the first round (lastSeq < 0), at most the last 3 afterwards, flagging the
// first of those as a discontinuity when others were skipped.
func newSegments(segs []PlaylistSegment, lastSeq int64) []PlaylistSegment {
	if lastSeq < 0 {
		return segs[max(0, len(segs)-1):]
	}
	var out []PlaylistSegment
	for _, s := range segs {
		if s.Seq > lastSeq {
			out = append(out, s)
		}
	}
	if len(out) > maxNewSegments {
		out = out[len(out)-maxNewSegments:]
		out[0].Discontinuity = true
	}
	return out
}

func (f *Fetcher) handle(ctx context.Context, s PlaylistSegment, pdt time.Time) error {
	seg := Segment{BrowserSegment: BrowserSegment{
		Seq: s.Seq, Duration: s.Duration, PDT: pdt, Ext: s.Ext, Discontinuity: s.Discontinuity,
	}}
	var init []byte
	if s.InitURI != "" {
		seg.InitID = f.initIDs[s.InitURI]
		var ok bool
		if init, ok = f.init(seg.InitID); !ok {
			b, err := f.download(ctx, s.InitURI)
			if err != nil {
				return &roundError{"download", fmt.Errorf("init %d: %w", seg.InitID, err)}
			}
			init = b
			f.mu.Lock()
			f.inits[seg.InitID] = b
			f.mu.Unlock()
		}
	}
	data, err := f.download(ctx, s.URI)
	if err != nil {
		return &roundError{"download", fmt.Errorf("segment %d: %w", s.Seq, err)}
	}
	f.store(cachedSegment{s.Seq, s.Ext, data})

	seg.Data = data
	if s.InitURI != "" {
		seg.Data = slices.Concat(init, data)
	}
	if err := f.cfg.Process(ctx, seg); err != nil {
		return &roundError{"decode", fmt.Errorf("segment %d: %w", s.Seq, err)}
	}

	f.mu.Lock()
	f.processed = append(f.processed, seg.BrowserSegment)
	if n := len(f.processed) - browserLen; n > 0 {
		f.processed = slices.Delete(f.processed, 0, n)
	}
	f.mu.Unlock()
	metrics.IngestSegments.WithLabelValues(f.cfg.CameraID).Inc()
	metrics.IngestSegmentAge.Set(f.cfg.CameraID, pdt)
	return nil
}

// store puts c into the segment cache, replacing an earlier copy of the same seq.
func (f *Fetcher) store(c cachedSegment) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cache = slices.DeleteFunc(f.cache, func(o cachedSegment) bool { return o.seq == c.seq })
	f.cache = append(f.cache, c)
	if n := len(f.cache) - segmentCacheLen; n > 0 {
		f.cache = slices.Delete(f.cache, 0, n)
	}
}

func (f *Fetcher) init(id int) ([]byte, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	b, ok := f.inits[id]
	return b, ok
}

func (f *Fetcher) segment(seq int64, ext string) ([]byte, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for _, c := range f.cache {
		if c.seq == seq && c.ext == ext {
			return c.data, true
		}
	}
	return nil, false
}

// download fetches an init or media segment: 20 s per attempt, 2 retries 1 s apart.
func (f *Fetcher) download(ctx context.Context, u string) (b []byte, err error) {
	for attempt := 0; ; attempt++ {
		actx, cancel := context.WithTimeout(ctx, downloadTimeout)
		b, _, err = f.get(actx, u, netsafe.MaxSegmentBytes)
		cancel()
		if err == nil || attempt == downloadRetries || ctx.Err() != nil {
			return b, err
		}
		f.sleep(ctx, retryDelay)
	}
}

// get returns the body and the final URL (after redirects) of u.
func (f *Fetcher) get(ctx context.Context, u string, limit int64) ([]byte, *url.URL, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range f.cfg.Headers {
		req.Header.Set(k, v)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("GET %s: status %d", u, resp.StatusCode)
	}
	b, err := netsafe.ReadLimited(resp.Body, limit)
	if err != nil {
		return nil, nil, fmt.Errorf("GET %s: %w", u, err)
	}
	return b, resp.Request.URL, nil
}
