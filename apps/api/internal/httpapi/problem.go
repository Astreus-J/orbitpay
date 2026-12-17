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
	// Errors lists the invalid fields of a request that failed validation, all at once. It never
	// contains the values the caller sent.
	Errors []FieldError `json:"errors,omitempty"`
}

// FieldError is one invalid field: Field is its path in the request body, Code a stable
// identifier a client can branch on.
type FieldError struct {
	Field string `json:"field"`
	Code  string `json:"code"`
}

const problemContentType = "application/problem+json"

func writeProblem(w http.ResponseWriter, status int, slug, detail string) {
	writeProblemErrors(w, status, slug, detail, nil)
}

func writeProblemErrors(w http.ResponseWriter, status int, slug, detail string, errs []FieldError) {
	w.Header().Set("Content-Type", problemContentType)
	// An error is about this caller and this moment: nothing may keep it.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Problem{
		Type:      "urn:orbitpay:problem:" + slug,
		Title:     http.StatusText(status),
		Status:    status,
		Detail:    detail,
		RequestID: w.Header().Get(requestIDHeader),
		Errors:    errs,
	})
}
