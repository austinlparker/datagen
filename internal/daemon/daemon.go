package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/austin/datagen/internal/emit"
	"github.com/austin/datagen/internal/engine"
	"github.com/austin/datagen/internal/scenarios"
)

// Config is the daemon's runtime configuration.
type Config struct {
	Listen    string      // control API address, e.g. 127.0.0.1:7777
	Emit      emit.Config // OTLP sink + Honeycomb routing
	Seed      uint64      // RNG seed for reproducible data
	Autostart []string    // scenarios to start immediately
	Version   string
}

// Run builds the engine + control server and blocks until SIGINT/SIGTERM, then
// shuts everything down gracefully (draining buffered telemetry).
func Run(cfg Config, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	emitter, err := emit.New(ctx, cfg.Emit)
	if err != nil {
		return fmt.Errorf("build emitter: %w", err)
	}
	faults := engine.NewFaultRegistry()
	eng := engine.New(emitter, faults, scenarios.All(), cfg.Emit, cfg.Version, cfg.Seed)

	for _, name := range cfg.Autostart {
		if _, err := eng.Start(name, nil); err != nil {
			log.Warn("autostart failed", "scenario", name, "err", err)
		} else {
			log.Info("autostarted scenario", "scenario", name)
		}
	}

	var shutdownOnce sync.Once
	apiStop := make(chan struct{})
	srv := &http.Server{
		Addr:    cfg.Listen,
		Handler: NewServer(eng, func() { shutdownOnce.Do(func() { close(apiStop) }) }).Handler(),
	}
	srvErr := make(chan error, 1)
	go func() {
		log.Info("control API listening", "addr", cfg.Listen)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			srvErr <- err
		}
	}()

	log.Info("daemon ready",
		"otlp_endpoint", cfg.Emit.Endpoint,
		"protocol", emitProtocol(cfg.Emit),
		"key_mode", cfg.Emit.KeyMode(),
		"metric_dataset", cfg.Emit.MetricDataset,
	)

	select {
	case err := <-srvErr:
		stop()
		shutdown(srv, eng, log)
		return fmt.Errorf("control API: %w", err)
	case <-apiStop:
		log.Info("shutdown requested via API, draining")
		shutdown(srv, eng, log)
		return nil
	case <-ctx.Done():
		log.Info("shutdown signal received, draining")
		shutdown(srv, eng, log)
		return nil
	}
}

func shutdown(srv *http.Server, eng *engine.Engine, log *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Warn("http shutdown", "err", err)
	}
	if err := eng.Shutdown(ctx); err != nil {
		log.Warn("engine shutdown", "err", err)
	}
	log.Info("drained, bye")
}

func emitProtocol(c emit.Config) string {
	if c.Protocol == "" {
		return "http"
	}
	return c.Protocol
}
