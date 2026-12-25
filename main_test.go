package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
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

// TestRunListenError asserts the exit code is 1 when the server cannot listen.
func TestRunListenError(t *testing.T) {
	t.Setenv("PORT", "notaport")
	if got := run(); got != 1 {
		t.Fatalf("run() = %d, want 1", got)
	}
}

// TestRunSignal asserts SIGTERM stops a serving process with exit code 0.
func TestRunSignal(t *testing.T) {
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	_, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatalf("split %q: %v", l.Addr(), err)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	t.Setenv("PORT", port)

	code := make(chan int, 1)
	go func() { code <- run() }()

	// run registers its signal handler before it listens, so a healthy server can take SIGTERM.
	waitHealthy(t, "http://127.0.0.1:"+port+"/healthz")
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatalf("kill: %v", err)
	}

	select {
	case got := <-code:
		if got != 0 {
			t.Fatalf("run() = %d, want 0", got)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return after SIGTERM")
	}
}

// waitHealthy blocks until url answers 200, failing the test with the last error on timeout.
func waitHealthy(t *testing.T, url string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	var last error
	for ctx.Err() == nil {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			status := resp.StatusCode
			if cerr := resp.Body.Close(); cerr != nil {
				t.Logf("close body: %v", cerr)
			}
			if status == http.StatusOK {
				return
			}
			err = fmt.Errorf("status %d", status)
		}
		last = err
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s never became healthy: %v", url, last)
}
