package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/Astreus-J/orbitpay/services/access"
)

// Authenticator is what the middleware needs from services/access.
type Authenticator interface {
	Authenticate(ctx context.Context, presented string) (access.Principal, error)
}

type principalKey struct{}

// PrincipalFrom returns the authenticated caller of a request that went through RequireScope.
func PrincipalFrom(ctx context.Context) (access.Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(access.Principal)
	return p, ok && !p.IsZero()
}

// credentialMarker is the fixed start of every credential ("opk_"). Anything that contains it in
// a place where a credential must never be (the URL, a request id) is treated as a leak.
const credentialMarker = "opk_"

// Problem types of authentication, all application/problem+json (docs/architecture/api.md).
const (
	problemAuthRequired    = "authentication-required"
	problemRejected        = "invalid-credential"
	problemRevoked         = "credential-revoked"
	problemInsufficient    = "insufficient-scope"
	problemURLLeak         = "credential-in-url"
	problemAuthUnavailable = "authentication-unavailable"
)

// RequireScope lets a request through only if it carries a valid credential of the given scope
// in its Authorization header (`Authorization: Bearer <credential>`), and nowhere else: not a
// query parameter, not the path, not another header, not a cookie. The authenticated Principal is
// available from PrincipalFrom.
//
// Answers: 401 with a Bearer challenge for a missing, malformed, unknown, wrong or revoked
// credential (the same text for the first four, so a caller learns nothing about which ids
// exist); 403 for a valid credential of the wrong scope; 503 if the credential store is
// unavailable, which is never answered as 401. No response and no log line contains any part of
// the presented credential.
//
// It panics when called with a nil logger, authenticator or handler, or a scope that is not
// agent or approver: those are mistakes of the composition root, and they are found when the
// server is built, not by the first request.
func RequireScope(log *slog.Logger, a Authenticator, scope access.Scope, next http.Handler) http.Handler {
	if log == nil || a == nil || next == nil {
		panic("httpapi: RequireScope needs a logger, an authenticator and a handler")
	}
	if scope != access.ScopeAgent && scope != access.ScopeApprover {
		panic("httpapi: RequireScope needs the agent or the approver scope")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, status := bearer(r)
		switch status {
		case missing:
			unauthorized(w, "", problemAuthRequired, "send the credential in the Authorization header")
			return
		case malformed:
			unauthorized(w, "invalid_token", problemRejected, "the credential was not accepted")
			return
		}
		p, err := a.Authenticate(r.Context(), token)
		switch {
		case errors.Is(err, access.ErrCredentialRevoked):
			unauthorized(w, "invalid_token", problemRevoked, "the credential was revoked")
			return
		case errors.Is(err, access.ErrUnauthenticated):
			unauthorized(w, "invalid_token", problemRejected, "the credential was not accepted")
			return
		case err != nil:
			// A caller that went away is not an outage: answer, but do not raise an alarm.
			if r.Context().Err() == nil {
				log.Error("authentication unavailable", "request_id", w.Header().Get(requestIDHeader), "error", err)
			}
			w.Header().Set("Retry-After", "5")
			noStore(w)
			writeProblem(w, http.StatusServiceUnavailable, problemAuthUnavailable, "try again shortly")
			return
		}
		if p.Scope() != scope {
			w.Header().Set("WWW-Authenticate", `Bearer realm="orbitpay", error="insufficient_scope", scope="`+string(scope)+`"`)
			noStore(w)
			writeProblem(w, http.StatusForbidden, problemInsufficient, "this endpoint needs a credential with the "+string(scope)+" scope")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	})
}

type headerState int

const (
	present headerState = iota
	missing
	malformed
)

// bearer extracts the credential from the Authorization header: exactly one header, scheme
// "Bearer" (any case), one space, a value without whitespace. Anything else is malformed.
func bearer(r *http.Request) (string, headerState) {
	values := r.Header.Values("Authorization")
	switch len(values) {
	case 0:
		return "", missing
	case 1:
	default:
		return "", malformed
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", malformed
	}
	return token, present
}

func unauthorized(w http.ResponseWriter, errCode, slug, detail string) {
	challenge := `Bearer realm="orbitpay"`
	if errCode != "" {
		challenge += `, error="` + errCode + `"`
	}
	w.Header().Set("WWW-Authenticate", challenge)
	noStore(w)
	writeProblem(w, http.StatusUnauthorized, slug, detail)
}

// noStore keeps proxies and browsers from caching an authentication answer.
func noStore(w http.ResponseWriter) { w.Header().Set("Cache-Control", "no-store") }

// credentialParams are query parameter names that carry a credential in other APIs. A request
// that uses one is refused even if its value is not one of ours: it is the habit that leaks.
var credentialParams = map[string]bool{
	"access_token": true, "api_key": true, "apikey": true, "authorization": true,
	"bearer": true, "credential": true, "secret": true, "password": true,
}

// rejectCredentialsInURL refuses, before routing and before anything is logged, a request that
// carries a credential in its URL: in the query (under any encoding), in the path, or under a
// parameter name that is meant for one. URLs end up in access logs, proxies, browser history and
// Referer headers; a credential there is already leaked, so the request is refused even if the
// header is also right.
func rejectCredentialsInURL(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if urlCarriesCredential(r.URL) {
			w.Header().Set("Connection", "close")
			noStore(w)
			writeProblem(w, http.StatusBadRequest, problemURLLeak,
				"a credential must never be sent in the URL; send it in the Authorization header and treat the one you sent as exposed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// credentialShape is a whole credential id and the separator that follows it: "opk_", 26 base32
// characters and "_". A credential cannot be written to a URL without it, and a value that merely
// contains the four characters "opk_" (base64url text does, by chance) does not match.
var credentialShape = regexp.MustCompile(`(?i)opk_[a-z2-7]{26}_`)

// maxDecodeRounds bounds how many layers of percent-encoding are peeled off a URL part. A client
// that encodes more than this is not sending a credential by accident.
const maxDecodeRounds = 8

// decodedForms returns s and what it becomes after each further round of percent-decoding, until
// it stops changing or cannot be decoded.
func decodedForms(s string) []string {
	forms := []string{s}
	for i := 0; i < maxDecodeRounds; i++ {
		d, err := url.QueryUnescape(s)
		if err != nil || d == s {
			break
		}
		forms = append(forms, d)
		s = d
	}
	return forms
}

func carriesCredential(s string) bool {
	for _, f := range decodedForms(s) {
		if credentialShape.MatchString(f) {
			return true
		}
	}
	return false
}

func urlCarriesCredential(u *url.URL) bool {
	for _, s := range []string{u.RawQuery, u.EscapedPath(), u.Path, u.RawPath, u.Fragment} {
		if carriesCredential(s) {
			return true
		}
	}
	vals, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		// A query that does not parse is not routed on, but its raw text was checked above.
		return false
	}
	for name, vs := range vals {
		if credentialParams[strings.ToLower(name)] || carriesCredential(name) {
			return true
		}
		for _, v := range vs {
			if carriesCredential(v) {
				return true
			}
		}
	}
	return false
}

// hasMarker reports whether s contains the credential marker at all. It is the loose test, for
// places where a false positive costs nothing: a request id is replaced, a log field is redacted.
func hasMarker(s string) bool {
	return strings.Contains(strings.ToLower(s), credentialMarker)
}

// credentialLike matches a credential or any prefix of one, for redacting log fields.
var credentialLike = regexp.MustCompile(`(?i)opk_[A-Za-z0-9_-]*`)

// logPath is the path as it may be logged: never a credential, whatever route it was sent to.
func logPath(p string) string {
	if !hasMarker(p) {
		// The marker may be hidden under further percent-encoding (the server decoded the path
		// once already): the whole path is withheld rather than guessed at.
		for _, f := range decodedForms(p)[1:] {
			if hasMarker(f) {
				return "[redacted: path looks like a credential]"
			}
		}
	}
	return credentialLike.ReplaceAllString(p, "opk_[redacted]")
}
