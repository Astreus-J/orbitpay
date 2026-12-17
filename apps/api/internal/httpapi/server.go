package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"time"
)

// APIVersion is the major version of the public HTTP API. Breaking changes ship under a new prefix.
const APIVersion = "v1"

const requestIDHeader = "X-Request-Id"

// Meta describes the running service. It contains only non-secret build and network information.
type Meta struct {
	Service    string `json:"service"`
	Version    string `json:"version"`
	APIVersion string `json:"api_version"`
	Network    string `json:"network"`
}

// Option adds to the API handler New builds.
type Option func(*http.ServeMux)

// WithRoute mounts handler under a ServeMux pattern (for example "POST /v1/payment-intents").
// Mounted handlers sit behind the request id, the access log and the refusal of credentials in
// URLs; a handler that needs a caller wraps itself in RequireScope.
func WithRoute(pattern string, handler http.Handler) Option {
	return func(mux *http.ServeMux) { mux.Handle(pattern, handler) }
}

// New returns the API handler. version is the build version; network is the Stellar network name.
func New(log *slog.Logger, version, network string, opts ...Option) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/healthz", allow(http.MethodGet, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
	mux.HandleFunc("/"+APIVersion+"/meta", allow(http.MethodGet, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, Meta{Service: "orbitpay-api", Version: version, APIVersion: APIVersion, Network: network})
	}))
	for _, opt := range opts {
		opt(mux)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeProblem(w, http.StatusNotFound, "not-found", "no such route")
	})

	return requestID(accessLog(log, rejectCredentialsInURL(mux)))
}

// allow restricts a handler to one method and answers anything else with a 405 problem.
func allow(method string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			w.Header().Set("Allow", method)
			writeProblem(w, http.StatusMethodNotAllowed, "method-not-allowed", "use "+method)
			return
		}
		h(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// validRequestID accepts only short, printable identifiers so a client cannot inject log content.
var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// requestID propagates a well-formed inbound X-Request-Id or generates one.
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(requestIDHeader)
		// A credential sent as a request id would be echoed in a header and written to the log.
		if !validRequestID.MatchString(id) || hasMarker(id) {
			b := make([]byte, 12)
			_, _ = rand.Read(b)
			id = hex.EncodeToString(b)
		}
		w.Header().Set(requestIDHeader, id)
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// accessLog writes one structured line per request. It logs the path (with anything that looks
// like a credential redacted), never the query string or headers, so credentials sent by a client
// cannot reach the logs.
func accessLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Info("request",
			"request_id", w.Header().Get(requestIDHeader),
			"method", r.Method,
			"path", logPath(r.URL.Path),
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}
