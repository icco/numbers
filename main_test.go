package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.uber.org/zap"
)

// TestServeListenError asserts a server that cannot bind reports the failure.
func TestServeListenError(t *testing.T) {
	var lc net.ListenConfig
	busy, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() {
		if err := busy.Close(); err != nil {
			t.Logf("close listener: %v", err)
		}
	})

	srv := &http.Server{Addr: busy.Addr().String(), ReadHeaderTimeout: time.Second}
	if err := serve(t.Context(), srv, zap.NewNop().Sugar()); err == nil {
		t.Fatal("serve on a busy port: got nil error")
	}
}

// TestServeCancel asserts cancelling the context is a clean shutdown.
func TestServeCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	srv := &http.Server{Addr: "127.0.0.1:0", ReadHeaderTimeout: time.Second}
	if err := serve(ctx, srv, zap.NewNop().Sugar()); err != nil {
		t.Fatalf("serve after cancel: %v", err)
	}
}

// TestMeterProviderServiceName asserts exported metrics name the service.
func TestMeterProviderServiceName(t *testing.T) {
	reg := prometheus.NewRegistry()
	mp, err := newMeterProvider(reg)
	if err != nil {
		t.Fatalf("newMeterProvider: %v", err)
	}
	t.Cleanup(func() {
		if err := mp.Shutdown(context.Background()); err != nil {
			t.Logf("meter provider shutdown: %v", err)
		}
	})

	rec := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	body, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatalf("read metrics: %v", err)
	}
	for _, want := range []string{`service_name="numbers"`, `telemetry_sdk_name="opentelemetry"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("metrics missing %q\nbody:\n%s", want, body)
		}
	}
}
