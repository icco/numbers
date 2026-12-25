package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/unrolled/secure"
	"go.icco.me/gutil/logging"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
	"go.uber.org/zap"
)

// serverName is the otelhttp span/metric scope.
const serverName = "numbers"

// book is the text the station reads from.
//
//go:embed book.txt
var book string

// csp allows nothing because every route returns plain text or JSON.
const csp = "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// Options configures the HTTP router. MetricsHandler is mounted at /metrics.
type Options struct {
	Logger         *zap.SugaredLogger
	MetricsHandler http.Handler
}

// Router returns the HTTP handler, wrapped with otelhttp (excluding /metrics).
func Router(opts Options) http.Handler {
	r := chi.NewRouter()
	r.Use(logging.Middleware(opts.Logger.Desugar()))
	r.Use(secure.New(secure.Options{ContentSecurityPolicy: csp}).Handler)
	r.Use(routeTag)
	r.Use(middleware.GetHead)

	r.Get("/", handleCharacter)
	r.Get("/json", handleJSON)
	r.Get("/healthz", handleHealthz)

	if opts.MetricsHandler != nil {
		r.Method(http.MethodGet, "/metrics", opts.MetricsHandler)
	}

	return otelhttp.NewHandler(r, serverName,
		otelhttp.WithFilter(func(req *http.Request) bool {
			return req.URL.Path != "/metrics"
		}),
	)
}

// routeTag stamps the chi route pattern onto otelhttp metric labels.
func routeTag(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		labeler, ok := otelhttp.LabelerFromContext(r.Context())
		if !ok {
			return
		}
		if pattern := chi.RouteContext(r.Context()).RoutePattern(); pattern != "" {
			labeler.Add(semconv.HTTPRoute(pattern))
		}
	})
}

// handleCharacter writes the current character as a decimal codepoint.
func handleCharacter(w http.ResponseWriter, r *http.Request) {
	l := logging.FromContext(r.Context())
	d, err := characterAt(book, time.Now())
	if err != nil {
		l.Errorw("lookup", zap.Error(err))
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	if _, err := fmt.Fprintf(w, "%d", d.Character); err != nil {
		l.Debugw("write character", zap.Error(err))
	}
}

// handleJSON writes the current character lookup as JSON.
func handleJSON(w http.ResponseWriter, r *http.Request) {
	l := logging.FromContext(r.Context())
	d, err := characterAt(book, time.Now())
	if err != nil {
		l.Errorw("lookup", zap.Error(err))
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(d); err != nil {
		l.Errorw("encode json", zap.Error(err))
	}
}

// handleHealthz is the liveness probe.
func handleHealthz(w http.ResponseWriter, r *http.Request) {
	if _, err := w.Write([]byte("hi.")); err != nil {
		logging.FromContext(r.Context()).Errorw("write healthz", zap.Error(err))
	}
}

// Data holds a single character lookup result derived from the current time.
type Data struct {
	Character         rune  `json:"character"`
	NanosecondsPassed int64 `json:"nanoseconds_passed"`
	Nanoseconds       int64 `json:"nanoseconds"`
	Length            int64 `json:"length"`
	Lookup            int64 `json:"lookup"`
}

// characterAt returns the byte of text that maps to the position of now
// within the UTC week. The Lookup index is clamped because floating-point
// rounding can otherwise produce text[len(text)] in the final nanoseconds of
// the week.
func characterAt(text string, now time.Time) (*Data, error) {
	if text == "" {
		return nil, errors.New("text is empty")
	}

	d := &Data{}
	d.Length = int64(len(text))
	d.Nanoseconds = int64(time.Hour * 24 * 7)
	now = now.UTC()
	d.NanosecondsPassed = ((int64(now.Nanosecond()) * int64(time.Nanosecond)) +
		(int64(now.Second()) * int64(time.Second)) +
		(int64(now.Minute()) * int64(time.Minute)) +
		(int64(now.Hour()) * int64(time.Hour)) +
		(int64(now.Weekday()) * int64(time.Hour*24)))

	d.Lookup = int64((float64(d.NanosecondsPassed) / float64(d.Nanoseconds)) * float64(d.Length))
	if d.Lookup >= d.Length {
		d.Lookup = d.Length - 1
	}

	d.Character = rune(text[d.Lookup])
	return d, nil
}
