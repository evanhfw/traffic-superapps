package repository

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"traffic/go-core/internal/domain"
)

func TestCamerasIntegration(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	r := NewCameras(pool)

	before, err := r.CountActive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.Insert(ctx, domain.Camera{Name: "__test__repository", StreamURL: "https://example.invalid/x.m3u8",
		SourceFPS: 8, FrameWidth: 1280, FrameHeight: 720})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, `DELETE FROM cameras WHERE id = $1`, c.ID); err != nil {
			t.Error(err)
		}
	})
	if c.ID == "" || c.TargetFPS != 10 || !c.IsActive || c.Headers == nil || !json.Valid(c.ROIConfig) || c.SourceFPS != 8 {
		t.Fatalf("insert: %+v", c)
	}
	if n, err := r.CountActive(ctx); err != nil || n != before+1 {
		t.Fatalf("count = %d, %v", n, err)
	}

	c.Name, c.TargetFPS = "__test__repository2", 5
	c.Headers = map[string]string{"Referer": "https://example.invalid/"}
	c.ROIConfig = json.RawMessage(`{"lines":[],"zones":[],"homography":null}`)
	u, err := r.Update(ctx, c)
	if err != nil || u.Name != c.Name || u.TargetFPS != 5 || u.Headers["Referer"] == "" || !u.UpdatedAt.After(c.UpdatedAt) {
		t.Fatalf("update: %+v, %v", u, err)
	}
	got, err := r.Get(ctx, c.ID)
	if err != nil || got.Name != c.Name {
		t.Fatalf("get: %+v, %v", got, err)
	}
	list, err := r.ListActive(ctx)
	if err != nil || len(list) != before+1 {
		t.Fatalf("list: %d, %v", len(list), err)
	}
	if err := r.Deactivate(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if got, err = r.Get(ctx, c.ID); err != nil || got.IsActive {
		t.Fatalf("after deactivate: %+v, %v", got, err)
	}
	if n, _ := r.CountActive(ctx); n != before {
		t.Fatalf("count after deactivate = %d", n)
	}
	for _, id := range []string{"nope", "00000000-0000-0000-0000-000000000000"} {
		if _, err := r.Get(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("get %q: %v", id, err)
		}
		if err := r.Deactivate(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deactivate %q: %v", id, err)
		}
	}
}
