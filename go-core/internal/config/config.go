// Package config reads the go-core environment (spec §9.5.1).
package config

import (
	"fmt"
	"os"
	"strings"
)

// Config is the go-core configuration. GOMEMLIMIT is consumed by the Go runtime itself.
type Config struct {
	DatabaseURL    string
	NATSURL        string
	TritonGRPCAddr string
	S3Endpoint     string
	S3AccessKey    string
	S3SecretKey    string
	S3Bucket       string
	APIToken       string
	HTTPAddr       string
}

// Load reads the configuration. Every variable is required; an empty API_TOKEN must never be accepted.
func Load() (Config, error) {
	var missing []string
	get := func(name string) string {
		v := os.Getenv(name)
		if v == "" {
			missing = append(missing, name)
		}
		return v
	}
	c := Config{
		DatabaseURL:    get("DATABASE_URL"),
		NATSURL:        get("NATS_URL"),
		TritonGRPCAddr: get("TRITON_GRPC_ADDR"),
		S3Endpoint:     get("S3_ENDPOINT"),
		S3AccessKey:    get("S3_ACCESS_KEY"),
		S3SecretKey:    get("S3_SECRET_KEY"),
		S3Bucket:       get("S3_BUCKET"),
		APIToken:       get("API_TOKEN"),
		HTTPAddr:       get("HTTP_ADDR"),
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("missing environment variables: %s", strings.Join(missing, ", "))
	}
	return c, nil
}
