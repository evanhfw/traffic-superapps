package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"traffic/go-core/internal/domain"
	"traffic/go-core/internal/hls"
)

const (
	maxActiveCameras = 2
	maxBodyBytes     = 64 << 10
	healthTimeout    = 2 * time.Second
)

// Server is the REST API (spec §9.2.2). Camera detail, PATCH, DELETE, stats,
// events and files belong to later stages.
type Server struct {
	Token   string
	Cameras CameraStore
	Manager *Manager
	// Health returns nil if DB, NATS and Triton are connected.
	Health  func(ctx context.Context) error
	Metrics http.Handler
	Overlay http.Handler

	createMu sync.Mutex // serializes the camera limit check with the insert
}

type cameraView struct {
	domain.Camera
	Status string `json:"status"`
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/cameras", s.authorized(s.createCamera))
	mux.HandleFunc("GET /api/cameras", s.listCameras)
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.Handle("GET /metrics", s.Metrics)
	mux.Handle("GET /ws/overlay/{id}", s.Overlay)
	hls.RegisterRoutes(mux, s.Manager.Fetcher)
	return mux
}

func (s *Server) authorized(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if s.Token == "" || subtle.ConstantTimeCompare(got, []byte("Bearer "+s.Token)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
}

func (s *Server) createCamera(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name      string            `json:"name"`
		StreamURL string            `json:"stream_url"`
		Headers   map[string]string `json:"headers"`
		TargetFPS *int              `json:"target_fps"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err := dec.Decode(&req); err != nil || dec.Decode(&struct{}{}) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if n := utf8.RuneCountInString(req.Name); n < 1 || n > 120 {
		writeError(w, http.StatusUnprocessableEntity, "name: must be 1 to 120 characters")
		return
	}
	targetFPS := 0 // database default
	if req.TargetFPS != nil {
		if targetFPS = *req.TargetFPS; targetFPS < 1 || targetFPS > 15 {
			writeError(w, http.StatusUnprocessableEntity, "target_fps: must be 1 to 15")
			return
		}
	}
	// Checked early to skip a pointless validation, and again under the lock.
	if !s.hasRoom(w, r.Context()) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), validateTimeout)
	defer cancel()
	info, err := s.Manager.validate(ctx, req.StreamURL, req.Headers)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	s.createMu.Lock()
	defer s.createMu.Unlock()
	if !s.hasRoom(w, r.Context()) {
		return
	}
	c, err := s.Cameras.Insert(r.Context(), domain.Camera{
		Name: req.Name, StreamURL: req.StreamURL, Headers: req.Headers, TargetFPS: targetFPS,
		SourceFPS: info.SourceFPS, FrameWidth: info.Width, FrameHeight: info.Height,
	})
	if err != nil {
		internalError(w, "insert camera", err)
		return
	}
	s.Manager.Start(c)
	slog.Info("camera created", "camera_id", c.ID, "source_fps", c.SourceFPS, "frame_width", c.FrameWidth, "frame_height", c.FrameHeight)
	writeJSON(w, http.StatusCreated, cameraView{c, s.Manager.status(c.ID)})
}

func (s *Server) hasRoom(w http.ResponseWriter, ctx context.Context) bool {
	n, err := s.Cameras.CountActive(ctx)
	if err != nil {
		internalError(w, "count cameras", err)
		return false
	}
	if n >= maxActiveCameras {
		writeError(w, http.StatusConflict, "at most 2 active cameras")
		return false
	}
	return true
}

func (s *Server) listCameras(w http.ResponseWriter, r *http.Request) {
	cams, err := s.Cameras.ListActive(r.Context())
	if err != nil {
		internalError(w, "list cameras", err)
		return
	}
	out := make([]cameraView, 0, len(cams))
	for _, c := range cams {
		out = append(out, cameraView{c, s.Manager.status(c.ID)})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), healthTimeout)
	defer cancel()
	if err := s.Health(ctx); err != nil {
		slog.Warn("health check failed", "error", err)
		writeError(w, http.StatusServiceUnavailable, "unhealthy")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("write response failed", "error", err)
	}
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func internalError(w http.ResponseWriter, op string, err error) {
	slog.Error(op+" failed", "error", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}
