package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) (*httptest.Server, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	srv := httptest.NewServer(New(log, "test", "testnet"))
	t.Cleanup(srv.Close)
	return srv, &buf
}

// result is a fully read and closed HTTP response.
type result struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

func get(t *testing.T, url string, hdr map[string]string) result {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return result{StatusCode: resp.StatusCode, Header: resp.Header, Body: body}
}

func TestHealthz(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := get(t, srv.URL+"/healthz", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestMeta(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := get(t, srv.URL+"/v1/meta", nil)
	var m Meta
	if err := json.Unmarshal(resp.Body, &m); err != nil {
		t.Fatal(err)
	}
	want := Meta{Service: "orbitpay-api", Version: "test", APIVersion: "v1", Network: "testnet"}
	if m != want {
		t.Fatalf("meta = %+v, want %+v", m, want)
	}
}

func TestErrorsAreProblemDetails(t *testing.T) {
	srv, _ := newTestServer(t)

	resp := get(t, srv.URL+"/v1/nope", nil)
	if resp.StatusCode != http.StatusNotFound || resp.Header.Get("Content-Type") != problemContentType {
		t.Fatalf("404: status=%d content-type=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var p Problem
	if err := json.Unmarshal(resp.Body, &p); err != nil {
		t.Fatal(err)
	}
	if p.Status != 404 || p.Type != "urn:orbitpay:problem:not-found" || p.RequestID == "" {
		t.Fatalf("problem = %+v", p)
	}

	post, err := http.Post(srv.URL+"/v1/meta", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = post.Body.Close() }()
	if post.StatusCode != http.StatusMethodNotAllowed || post.Header.Get("Allow") != http.MethodGet {
		t.Fatalf("405: status=%d allow=%q", post.StatusCode, post.Header.Get("Allow"))
	}
	if post.Header.Get("Content-Type") != problemContentType {
		t.Fatalf("405 content-type = %q", post.Header.Get("Content-Type"))
	}
}

func TestRequestIDPropagationAndSanitising(t *testing.T) {
	srv, _ := newTestServer(t)

	if got := get(t, srv.URL+"/healthz", map[string]string{requestIDHeader: "abc-123"}).Header.Get(requestIDHeader); got != "abc-123" {
		t.Errorf("well-formed id not propagated: %q", got)
	}
	bad := get(t, srv.URL+"/healthz", map[string]string{requestIDHeader: "evil id\twith spaces"}).Header.Get(requestIDHeader)
	if bad == "" || strings.ContainsAny(bad, " \t") {
		t.Errorf("malformed id must be replaced, got %q", bad)
	}
}

func TestAccessLogOmitsQueryStringAndAuthorization(t *testing.T) {
	srv, buf := newTestServer(t)
	get(t, srv.URL+"/healthz?api_key=SECRETVALUE", map[string]string{"Authorization": "Bearer SECRETTOKEN"})

	out := buf.String()
	if !strings.Contains(out, `"path":"/healthz"`) {
		t.Fatalf("log line missing path: %s", out)
	}
	for _, leak := range []string{"SECRETVALUE", "SECRETTOKEN", "api_key"} {
		if strings.Contains(out, leak) {
			t.Errorf("log leaks %q: %s", leak, out)
		}
	}
}
