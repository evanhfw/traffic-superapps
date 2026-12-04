// Package repository holds the pgx queries (spec §7, §9.2.2).
package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"traffic/go-core/internal/domain"
)

// ErrNotFound means no camera has the requested id (including a malformed id).
var ErrNotFound = errors.New("camera not found")

// Cameras queries the cameras table.
type Cameras struct{ pool *pgxpool.Pool }

// NewCameras returns a camera repository on pool.
func NewCameras(pool *pgxpool.Pool) *Cameras { return &Cameras{pool: pool} }

const columns = `id::text, name, stream_url, headers, target_fps,
	COALESCE(source_fps, 0), COALESCE(frame_width, 0), COALESCE(frame_height, 0),
	roi_config, is_active, created_at, updated_at`

func scan(row pgx.Row) (domain.Camera, error) {
	var c domain.Camera
	err := row.Scan(&c.ID, &c.Name, &c.StreamURL, &c.Headers, &c.TargetFPS,
		&c.SourceFPS, &c.FrameWidth, &c.FrameHeight,
		&c.ROIConfig, &c.IsActive, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Camera{}, ErrNotFound
	}
	return c, err
}

func headers(h map[string]string) map[string]string {
	if h == nil {
		return map[string]string{}
	}
	return h
}

func validID(id string) bool {
	var u pgtype.UUID
	return u.Scan(id) == nil
}

// Insert stores a new camera and returns the stored row. ID, roi_config, is_active and
// the timestamps come from the database defaults; a zero TargetFPS means the default 10.
func (r *Cameras) Insert(ctx context.Context, c domain.Camera) (domain.Camera, error) {
	return scan(r.pool.QueryRow(ctx, `INSERT INTO cameras
		(name, stream_url, headers, target_fps, source_fps, frame_width, frame_height)
		VALUES ($1, $2, $3, COALESCE(NULLIF($4::int, 0), 10), $5, $6, $7)
		RETURNING `+columns,
		c.Name, c.StreamURL, headers(c.Headers), c.TargetFPS, c.SourceFPS, c.FrameWidth, c.FrameHeight))
}

// Get returns one camera, active or not.
func (r *Cameras) Get(ctx context.Context, id string) (domain.Camera, error) {
	if !validID(id) {
		return domain.Camera{}, ErrNotFound
	}
	return scan(r.pool.QueryRow(ctx, `SELECT `+columns+` FROM cameras WHERE id = $1`, id))
}

// ListActive returns all active cameras, oldest first. The slice is never nil.
func (r *Cameras) ListActive(ctx context.Context) ([]domain.Camera, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+columns+` FROM cameras WHERE is_active ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Camera{}
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Update writes the PATCH-able fields (name, headers, target_fps, roi_config, is_active)
// and the revalidated stream parameters (source_fps, frame_width, frame_height),
// bumps updated_at and returns the stored row. Callers pass a full camera, e.g. from Get.
func (r *Cameras) Update(ctx context.Context, c domain.Camera) (domain.Camera, error) {
	if !validID(c.ID) {
		return domain.Camera{}, ErrNotFound
	}
	return scan(r.pool.QueryRow(ctx, `UPDATE cameras
		SET name = $2, headers = $3, target_fps = $4, roi_config = $5, is_active = $6,
		source_fps = NULLIF($7::int, 0), frame_width = NULLIF($8::int, 0), frame_height = NULLIF($9::int, 0), updated_at = NOW()
		WHERE id = $1 RETURNING `+columns,
		c.ID, c.Name, headers(c.Headers), c.TargetFPS, c.ROIConfig, c.IsActive,
		c.SourceFPS, c.FrameWidth, c.FrameHeight))
}

// Deactivate sets is_active=false; history is kept.
func (r *Cameras) Deactivate(ctx context.Context, id string) error {
	if !validID(id) {
		return ErrNotFound
	}
	tag, err := r.pool.Exec(ctx, `UPDATE cameras SET is_active = FALSE, updated_at = NOW() WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// CountActive returns the number of active cameras.
func (r *Cameras) CountActive(ctx context.Context) (n int, err error) {
	err = r.pool.QueryRow(ctx, `SELECT count(*) FROM cameras WHERE is_active`).Scan(&n)
	return n, err
}
