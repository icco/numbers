package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.uber.org/zap"
)

// TestMetricsEndpoint asserts otelhttp's HTTP server histogram lands
// in /metrics tagged with the chi route pattern.
func TestMetricsEndpoint(t *testing.T) {
	reg := prometheus.NewRegistry()
	exporter, err := otelprom.New(otelprom.WithRegisterer(reg))
	if err != nil {
		t.Fatalf("otelprom.New: %v", err)
	}
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(exporter))
	otel.SetMeterProvider(mp)
	t.Cleanup(func() {
		if err := mp.Shutdown(context.Background()); err != nil {
			t.Logf("meter provider shutdown: %v", err)
		}
	})

	h := Router(Options{
		Logger:         zap.NewNop().Sugar(),
		MetricsHandler: promhttp.HandlerFor(reg, promhttp.HandlerOpts{}),
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/healthz") //nolint:noctx // test
	if err != nil {
		t.Fatalf("get healthz: %v", err)
	}
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Logf("drain healthz body: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Logf("close healthz body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d, want 200", resp.StatusCode)
	}

	metricsResp, err := http.Get(srv.URL + "/metrics") //nolint:noctx // test
	if err != nil {
		t.Fatalf("get metrics: %v", err)
	}
	defer func() {
		if err := metricsResp.Body.Close(); err != nil {
			t.Logf("close metrics body: %v", err)
		}
	}()
	if metricsResp.StatusCode != http.StatusOK {
		t.Fatalf("metrics status = %d, want 200", metricsResp.StatusCode)
	}
	raw, err := io.ReadAll(metricsResp.Body)
	if err != nil {
		t.Fatalf("read metrics body: %v", err)
	}
	text := string(raw)

	for _, want := range []string{
		"http_server_request_duration_seconds",
		`http_route="/healthz"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("metrics body missing %q\nbody:\n%s", want, text)
		}
	}
}

// TestContentSecurityPolicy asserts every route sends the locked-down CSP and no HSTS.
func TestContentSecurityPolicy(t *testing.T) {
	h := Router(Options{Logger: zap.NewNop().Sugar()})
	for _, path := range []string{"/", "/json", "/healthz"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://numbers.example.com"+path, nil))
		if got := rec.Header().Get("Content-Security-Policy"); got != csp {
			t.Errorf("%s: Content-Security-Policy = %q, want %q", path, got, csp)
		}
		if got := rec.Header().Get("Strict-Transport-Security"); got != "" {
			t.Errorf("%s: Strict-Transport-Security = %q, want empty", path, got)
		}
	}
}

// TestCharacterAt asserts the lookup maps a position in the UTC week onto the text.
func TestCharacterAt(t *testing.T) {
	sunday := time.Date(2026, time.December, 20, 0, 0, 0, 0, time.UTC)
	week := 7 * 24 * time.Hour
	tests := []struct {
		name   string
		now    time.Time
		want   rune
		lookup int64
	}{
		{"start of week", sunday, 'a', 0},
		{"midweek", sunday.Add(84 * time.Hour), 'd', 3},
		{"last nanosecond", sunday.Add(week - time.Nanosecond), 'g', 6},
		{"other time zone", sunday.Add(26 * time.Hour).In(time.FixedZone("UTC-8", -8*60*60)), 'b', 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := characterAt("abcdefg", tt.now)
			if err != nil {
				t.Fatalf("characterAt: %v", err)
			}
			if d.Character != tt.want || d.Lookup != tt.lookup {
				t.Errorf("got %q at %d, want %q at %d", d.Character, d.Lookup, tt.want, tt.lookup)
			}
		})
	}
}

// TestCharacterAtEmpty asserts an empty text is an error rather than a panic.
func TestCharacterAtEmpty(t *testing.T) {
	if _, err := characterAt("", time.Now()); err == nil {
		t.Fatal("characterAt on empty text: got nil error")
	}
}

// TestBookEmbedded asserts the book ships inside the binary.
func TestBookEmbedded(t *testing.T) {
	d, err := characterAt(book, time.Date(2026, time.December, 20, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("characterAt: %v", err)
	}
	if d.Character != 'W' {
		t.Errorf("first character = %q, want %q", d.Character, 'W')
	}
}

// TestHead asserts HEAD is answered wherever GET is.
func TestHead(t *testing.T) {
	h := Router(Options{Logger: zap.NewNop().Sugar()})
	for _, path := range []string{"/", "/json", "/healthz"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodHead, "https://numbers.example.com"+path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("HEAD %s = %d, want 200", path, rec.Code)
		}
	}
}

// TestLookupErrorBody asserts a failed lookup does not leak the error to the client.
func TestLookupErrorBody(t *testing.T) {
	saved := book
	book = ""
	t.Cleanup(func() { book = saved })

	h := Router(Options{Logger: zap.NewNop().Sugar()})
	for _, path := range []string{"/", "/json"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://numbers.example.com"+path, nil))
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("%s = %d, want 500", path, rec.Code)
		}
		if got, want := rec.Body.String(), "Internal Server Error\n"; got != want {
			t.Errorf("%s body = %q, want %q", path, got, want)
		}
	}
}

// TestJSONUnits asserts /json names its nanosecond fields as nanoseconds.
func TestJSONUnits(t *testing.T) {
	rec := httptest.NewRecorder()
	h := Router(Options{Logger: zap.NewNop().Sugar()})
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://numbers.example.com/json", nil))

	var got map[string]int64
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	if want := int64(7 * 24 * time.Hour); got["nanoseconds"] != want {
		t.Errorf("nanoseconds = %d, want %d", got["nanoseconds"], want)
	}
	if _, ok := got["nanoseconds_passed"]; !ok {
		t.Errorf("missing nanoseconds_passed in %v", got)
	}
	for _, old := range []string{"seconds", "seconds_passed"} {
		if _, ok := got[old]; ok {
			t.Errorf("unexpected key %q in %v", old, got)
		}
	}
}
