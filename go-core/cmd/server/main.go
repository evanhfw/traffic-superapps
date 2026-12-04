// Command server is go-core (spec §9.2).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"traffic/go-core/internal/api"
	"traffic/go-core/internal/broker"
	"traffic/go-core/internal/config"
	"traffic/go-core/internal/frames"
	"traffic/go-core/internal/inference"
	"traffic/go-core/internal/metrics"
	"traffic/go-core/internal/netsafe"
	"traffic/go-core/internal/repository"
	"traffic/go-core/internal/sink"
	"traffic/go-core/internal/ws"
)

const (
	connectTimeout = 10 * time.Second
	httpShutdown   = 10 * time.Second
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := healthcheck(os.Getenv("HTTP_ADDR")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

// run starts and stops the services in the order of spec §9.2.1. S3 is Tahap 4.
func run(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer pool.Close()
	cctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := pool.Ping(cctx); err != nil {
		return fmt.Errorf("database: %w", err)
	}

	nc, js, err := broker.Connect(cfg.NATSURL)
	if err != nil {
		return err
	}
	defer nc.Close()
	consumer, err := broker.Setup(cctx, js)
	if err != nil {
		return err
	}

	triton, err := inference.NewClient(cfg.TritonGRPCAddr)
	if err != nil {
		return err
	}
	defer triton.Close()
	slog.Info("waiting for triton model")
	if err := triton.WaitReady(ctx); err != nil {
		return err
	}

	cameras := repository.NewCameras(pool)
	store := frames.NewStore()
	client := netsafe.NewClient(20 * time.Second)
	manager := api.NewManager(cameras, store, func(ctx context.Context, u string, h map[string]string) (*api.StreamInfo, error) {
		return api.ValidateCamera(ctx, client, u, h)
	})
	active, err := cameras.ListActive(ctx)
	if err != nil {
		return fmt.Errorf("load cameras: %w", err)
	}

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		ReadHeaderTimeout: 10 * time.Second,
		Handler: (&api.Server{
			Token: cfg.APIToken, Cameras: cameras, Manager: manager,
			Health: func(ctx context.Context) error {
				if err := pool.Ping(ctx); err != nil {
					return fmt.Errorf("database: %w", err)
				}
				if !nc.IsConnected() {
					return errors.New("nats: not connected")
				}
				return triton.Ready(ctx)
			},
			Metrics: promhttp.Handler(),
			Overlay: ws.NewHub(nc),
		}).Handler(),
	}

	batchCtx, stopBatcher := context.WithCancel(context.Background())
	sinkCtx, stopSink := context.WithCancel(context.Background())
	batcherDone, sinkDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(batcherDone)
		inference.NewBatcher(store, triton, nc, manager.ROIConfig).Run(batchCtx)
	}()
	dbSink := sink.New(pool, consumer, metrics.NewSink(prometheus.DefaultRegisterer), slog.Default())
	go func() {
		defer close(sinkDone)
		dbSink.Run(sinkCtx)
	}()
	for _, c := range active {
		manager.Start(c)
	}

	serveErr := make(chan error, 1)
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err == nil {
		slog.Info("listening", "addr", cfg.HTTPAddr, "cameras", len(active))
		go func() { serveErr <- srv.Serve(listener) }()
		select {
		case <-ctx.Done():
		case err = <-serveErr:
		}
	}

	slog.Info("shutting down")
	hctx, hcancel := context.WithTimeout(context.Background(), httpShutdown)
	defer hcancel()
	if serr := srv.Shutdown(hctx); serr != nil {
		slog.Warn("http shutdown", "error", serr)
		_ = srv.Close()
	}
	manager.Stop()
	stopBatcher()
	<-batcherDone
	stopSink()
	<-sinkDone
	if ferr := nc.FlushTimeout(2 * time.Second); ferr != nil {
		slog.Warn("nats flush", "error", ferr)
	}
	slog.Info("shutdown complete") // NATS and DB are closed by the deferred calls
	return err
}

// healthcheck is the container probe: the distroless runtime has no shell or curl.
func healthcheck(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("HTTP_ADDR: %w", err)
	}
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort("localhost", port) + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz: status %d", resp.StatusCode)
	}
	return nil
}
