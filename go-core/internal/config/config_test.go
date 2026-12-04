package config

import (
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	for _, n := range []string{"DATABASE_URL", "NATS_URL", "TRITON_GRPC_ADDR", "S3_ENDPOINT", "S3_ACCESS_KEY", "S3_SECRET_KEY", "S3_BUCKET", "API_TOKEN", "HTTP_ADDR"} {
		t.Setenv(n, "v-"+n)
	}
	c, err := Load()
	if err != nil || c.APIToken != "v-API_TOKEN" || c.HTTPAddr != "v-HTTP_ADDR" {
		t.Fatalf("Load() = %+v, %v", c, err)
	}
	t.Setenv("API_TOKEN", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "API_TOKEN") {
		t.Fatalf("want missing API_TOKEN error, got %v", err)
	}
}
