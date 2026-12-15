// Package httpapi holds the HTTP surface of the OrbitPay API.
package httpapi

import (
	"encoding/json"
	"net/http"
)

// Problem is an RFC 9457 problem details document. Every error the API returns uses it,
// so SDK and agent clients parse one error shape.
type Problem struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	Status    int    `json:"status"`
	Detail    string `json:"detail,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

const problemContentType = "application/problem+json"

func writeProblem(w http.ResponseWriter, status int, slug, detail string) {
	w.Header().Set("Content-Type", problemContentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Problem{
		Type:      "urn:orbitpay:problem:" + slug,
		Title:     http.StatusText(status),
		Status:    status,
		Detail:    detail,
		RequestID: w.Header().Get(requestIDHeader),
	})
}
