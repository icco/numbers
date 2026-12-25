// Command numbers serves the current "number of the week" derived from book.txt.
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.icco.me/gutil/logging"
	"go.icco.me/gutil/tracing"
	"go.opentelemetry.io/otel"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
	"go.uber.org/zap"
)

// main wires dependencies and blocks until SIGINT/SIGTERM.
func main() {
	os.Exit(run())
}

// run executes the program, returning the process exit code so that
// deferred cleanup runs before os.Exit is called.
func run() int {
	log, err := logging.NewLogger("numbers")
	if err != nil {
		fallback, ferr := zap.NewProduction()
		if ferr != nil {
			fmt.Fprintf(os.Stderr, "logger init: %v / %v\n", err, ferr)
			return 1
		}
		fallback.Warn("falling back to zap.NewProduction logger", zap.Error(err))
		log = fallback.Sugar()
	}
	defer func() {
		if err := log.Sync(); err != nil {
			log.Debugw("logger sync", zap.Error(err))
		}
	}()

	shutdownTracer, err := tracing.Init(context.Background(), "numbers")
	if err != nil {
		log.Errorw("tracing init", zap.Error(err))
		return 1
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownTracer(shutdownCtx); err != nil {
			log.Warnw("tracing shutdown", zap.Error(err))
		}
	}()

	registry := prometheus.NewRegistry()
	mp, err := newMeterProvider(registry)
	if err != nil {
		log.Errorw("meter provider", zap.Error(err))
		return 1
	}
	otel.SetMeterProvider(mp)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := mp.Shutdown(shutdownCtx); err != nil {
			log.Warnw("meter provider shutdown", zap.Error(err))
		}
	}()

	port := "8080"
	if fromEnv := os.Getenv("PORT"); fromEnv != "" {
		port = fromEnv
	}

	srv := &http.Server{
		Addr: ":" + port,
		Handler: Router(Options{
			Logger:         log,
			MetricsHandler: promhttp.HandlerFor(registry, promhttp.HandlerOpts{}),
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx = logging.NewContext(ctx, log)

	if err := serve(ctx, srv, log); err != nil {
		log.Errorw("http server", zap.Error(err))
		return 1
	}
	return 0
}

// newMeterProvider returns a meter provider that exports to registry as the numbers service.
func newMeterProvider(registry *prometheus.Registry) (*sdkmetric.MeterProvider, error) {
	exporter, err := otelprom.New(otelprom.WithRegisterer(registry))
	if err != nil {
		return nil, fmt.Errorf("otel prometheus exporter: %w", err)
	}
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(semconv.ServiceName(serverName)))
	if err != nil {
		return nil, fmt.Errorf("metric resource: %w", err)
	}
	return sdkmetric.NewMeterProvider(sdkmetric.WithReader(exporter), sdkmetric.WithResource(res)), nil
}

// serve runs srv until ctx is done, returning the listen error if srv stops first.
func serve(ctx context.Context, srv *http.Server, log *zap.SugaredLogger) error {
	failed := make(chan error, 1)
	go func() {
		log.Infow("http server starting", "addr", srv.Addr)
		failed <- srv.ListenAndServe()
	}()

	select {
	case err := <-failed:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	log.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("http shutdown: %w", err)
	}
	return nil
}
