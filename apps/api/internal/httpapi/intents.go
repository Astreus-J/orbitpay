package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Astreus-J/orbitpay/services/access"
	"github.com/Astreus-J/orbitpay/services/kernel"
	paymentengine "github.com/Astreus-J/orbitpay/services/payment-engine"
)

// IntentService is what the endpoints need from the payment engine.
type IntentService interface {
	CreateIntent(ctx context.Context, key paymentengine.IdempotencyKey, t paymentengine.Terms) (intent paymentengine.Intent, replayed bool, err error)
	GetIntent(ctx context.Context, agent, id kernel.ID) (paymentengine.Intent, error)
}

const (
	intentsPath        = "/" + APIVersion + "/payment-intents"
	idempotencyHeader  = "Idempotency-Key"
	replayedHeader     = "Idempotent-Replayed"
	maxIntentBodyBytes = 16 << 10
)

// PaymentIntentRoutes mounts POST /v1/payment-intents and GET /v1/payment-intents/{id}. Both
// need an agent credential; the agent is the one the credential belongs to, never a value from
// the request. Other methods get a 405 problem, after the method and before authentication, as
// for every other route.
func PaymentIntentRoutes(log *slog.Logger, auth Authenticator, svc IntentService) []Option {
	if log == nil || auth == nil || svc == nil {
		panic("httpapi: PaymentIntentRoutes needs a logger, an authenticator and a service")
	}
	h := &intentHandlers{log: log, svc: svc}
	create := RequireScope(log, auth, access.ScopeAgent, http.HandlerFunc(h.create))
	read := RequireScope(log, auth, access.ScopeAgent, http.HandlerFunc(h.read))
	return []Option{
		WithRoute(intentsPath, allow(http.MethodPost, create.ServeHTTP)),
		WithRoute(intentsPath+"/{id}", allow(http.MethodGet, read.ServeHTTP)),
	}
}

type intentHandlers struct {
	log *slog.Logger
	svc IntentService
}

// --- wire types: the JSON of docs/architecture/api.md and apps/api/openapi/openapi.yaml ---

type assetJSON struct {
	Network  string `json:"network"`
	ID       string `json:"id"`
	Decimals *int   `json:"decimals"`
}

type moneyJSON struct {
	// Value is a non-negative integer in the asset's smallest unit, as a string: never a float.
	Value string     `json:"value"`
	Asset *assetJSON `json:"asset"`
}

type accountJSON struct {
	Network string `json:"network"`
	Address string `json:"address"`
}

type protocolJSON struct {
	Kind      string `json:"kind"`
	Reference string `json:"reference,omitempty"`
}

// protocolIn is the request's protocol. It has no omitempty, so that re-encoding a decoded request
// lists every field the request may carry (see exactNames).
type protocolIn struct {
	Kind      string `json:"kind"`
	Reference string `json:"reference"`
}

type createIntentRequest struct {
	Payer       accountJSON `json:"payer"`
	Payee       accountJSON `json:"payee"`
	Amount      moneyJSON   `json:"amount"`
	Destination *assetJSON  `json:"destination"`
	Protocol    protocolIn  `json:"protocol"`
	ExpiresAt   string      `json:"expires_at"`
}

// IntentResponse is a payment intent as the API returns it.
type IntentResponse struct {
	ID          string       `json:"id"`
	AgentID     string       `json:"agent_id"`
	State       string       `json:"state"`
	Route       string       `json:"route"`
	Payer       accountJSON  `json:"payer"`
	Payee       accountJSON  `json:"payee"`
	Amount      moneyOut     `json:"amount"`
	Destination assetOut     `json:"destination"`
	Protocol    protocolJSON `json:"protocol"`
	ExpiresAt   string       `json:"expires_at"`
	CreatedAt   string       `json:"created_at"`
	UpdatedAt   string       `json:"updated_at"`
}

type assetOut struct {
	Network  string `json:"network"`
	ID       string `json:"id"`
	Decimals int    `json:"decimals"`
}

type moneyOut struct {
	Value string   `json:"value"`
	Asset assetOut `json:"asset"`
}

func toAssetOut(a kernel.Asset) assetOut {
	return assetOut{Network: a.Network().String(), ID: a.ID(), Decimals: int(a.Decimals())}
}

func toResponse(i paymentengine.Intent) IntentResponse {
	ts := func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
	return IntentResponse{
		ID:          i.ID().String(),
		AgentID:     i.AgentID().String(),
		State:       string(i.State()),
		Route:       string(i.Route()),
		Payer:       accountJSON{Network: i.Payer().Network.String(), Address: i.Payer().Address},
		Payee:       accountJSON{Network: i.Payee().Network.String(), Address: i.Payee().Address},
		Amount:      moneyOut{Value: strconv.FormatInt(i.Amount().Amount(), 10), Asset: toAssetOut(i.Amount().Asset())},
		Destination: toAssetOut(i.Destination()),
		Protocol:    protocolJSON{Kind: string(i.Protocol().Kind), Reference: i.Protocol().Reference},
		ExpiresAt:   ts(i.ExpiresAt()),
		CreatedAt:   ts(i.CreatedAt()),
		UpdatedAt:   ts(i.UpdatedAt()),
	}
}

// --- handlers ---

func (h *intentHandlers) create(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFrom(r.Context())
	agent, isAgent := principal.Agent()
	if !ok || !isAgent {
		// RequireScope guarantees an agent; if it ever does not, fail closed.
		writeProblem(w, http.StatusForbidden, problemInsufficient, "this endpoint needs an agent credential")
		return
	}

	key, err := idempotencyKey(r)
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "idempotency-key-invalid", err.Error())
		return
	}
	req, status, slug, detail := decodeCreate(w, r)
	if slug != "" {
		writeProblem(w, status, slug, detail)
		return
	}
	terms, fieldErrs := req.terms(agent)
	if len(fieldErrs) > 0 {
		writeProblemErrors(w, http.StatusUnprocessableEntity, "invalid-payment-intent", "the request has invalid fields", fieldErrs)
		return
	}

	intent, replayed, err := h.svc.CreateIntent(r.Context(), key, terms)
	if err != nil {
		h.fail(w, r, err, "the request could not be completed; it is safe to retry with the same Idempotency-Key")
		return
	}
	body := toResponse(intent)
	noStore(w)
	w.Header().Set("Location", intentsPath+"/"+body.ID)
	status = http.StatusCreated
	if replayed {
		w.Header().Set(replayedHeader, "true")
		status = http.StatusOK
	}
	writeJSON(w, status, body)
}

func (h *intentHandlers) read(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFrom(r.Context())
	agent, isAgent := principal.Agent()
	if !ok || !isAgent {
		writeProblem(w, http.StatusForbidden, problemInsufficient, "this endpoint needs an agent credential")
		return
	}
	// An id that is not an id, an id that does not exist and the id of another agent's intent
	// all give the same 404: nothing tells a caller which ids are in use.
	id, err := kernel.ParseID(kernel.PrefixPaymentIntent, r.PathValue("id"))
	if err != nil {
		writeProblem(w, http.StatusNotFound, "not-found", "no such payment intent")
		return
	}
	intent, err := h.svc.GetIntent(r.Context(), agent, id)
	if err != nil {
		h.fail(w, r, err, "the request could not be completed; try again")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, toResponse(intent))
}

// fail answers a failure of the engine. Every mapping from a domain error to a problem is here;
// internalDetail is what the caller is told when the failure is not theirs.
func (h *intentHandlers) fail(w http.ResponseWriter, r *http.Request, err error, internalDetail string) {
	var verr *paymentengine.ValidationError
	switch {
	case errors.As(err, &verr):
		writeProblemErrors(w, http.StatusUnprocessableEntity, "invalid-payment-intent", "the request has invalid fields", violationsToFieldErrors(verr))
	case errors.Is(err, paymentengine.ErrIdempotencyConflict):
		writeProblem(w, http.StatusConflict, "idempotency-key-reused",
			"this Idempotency-Key was already used for a different request; use a new key for a new payment")
	case errors.Is(err, paymentengine.ErrIntentNotFound):
		writeProblem(w, http.StatusNotFound, "not-found", "no such payment intent")
	case r.Context().Err() != nil:
		// The caller went away: nothing to alarm on.
		noStore(w)
		writeProblem(w, http.StatusServiceUnavailable, "unavailable", "the request was cancelled")
	default:
		h.log.Error("payment intent request failed", "request_id", w.Header().Get(requestIDHeader), "error", err)
		noStore(w)
		writeProblem(w, http.StatusInternalServerError, "internal-error", internalDetail)
	}
}

// violationCodes maps the engine's sentinel errors to the stable codes of the API.
var violationCodes = []struct {
	err  error
	code string
}{
	{paymentengine.ErrInvalidAgent, "invalid_agent"},
	{paymentengine.ErrInvalidAmount, "invalid_amount"},
	{paymentengine.ErrUnsupportedAsset, "unsupported_asset"},
	{paymentengine.ErrUnsupportedRoute, "unsupported_route"},
	{paymentengine.ErrNetworkMismatch, "network_mismatch"},
	{paymentengine.ErrInvalidAddress, "invalid_address"},
	{paymentengine.ErrSamePayerAndPayee, "same_payer_and_payee"},
	{paymentengine.ErrInvalidExpiry, "invalid_expiry"},
	{paymentengine.ErrInvalidProtocolContext, "invalid_protocol"},
}

// violationsToFieldErrors turns the engine's violations into field errors. The code comes from
// the sentinel; the engine's messages are not sent, because they can repeat what the caller sent.
func violationsToFieldErrors(v *paymentengine.ValidationError) []FieldError {
	out := make([]FieldError, 0, len(v.Violations))
	for _, x := range v.Violations {
		code := "invalid"
		for _, c := range violationCodes {
			if errors.Is(x.Err, c.err) {
				code = c.code
				break
			}
		}
		out = append(out, FieldError{Field: x.Field, Code: code})
	}
	return out
}

// idempotencyKey reads the one Idempotency-Key header. The error text is fixed: it never
// repeats the value.
func idempotencyKey(r *http.Request) (paymentengine.IdempotencyKey, error) {
	values := r.Header.Values(idempotencyHeader)
	switch len(values) {
	case 0:
		return paymentengine.IdempotencyKey{}, errors.New("the Idempotency-Key header is required")
	case 1:
	default:
		return paymentengine.IdempotencyKey{}, errors.New("send exactly one Idempotency-Key header")
	}
	key, err := paymentengine.ParseIdempotencyKey(values[0])
	if err != nil {
		return paymentengine.IdempotencyKey{}, errors.New("the Idempotency-Key must be 1 to 255 printable ASCII characters without spaces")
	}
	return key, nil
}

// decodeCreate reads the body: JSON, at most maxIntentBodyBytes, no unknown fields (so an agent_id
// in the body is an error, not an impersonation attempt that is ignored), one document.
func decodeCreate(w http.ResponseWriter, r *http.Request) (req createIntentRequest, status int, slug, detail string) {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return req, http.StatusUnsupportedMediaType, "unsupported-media-type", "send the body as application/json"
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxIntentBodyBytes))
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		err = dec.Decode(&req)
		if err == nil {
			// One document only.
			if _, err2 := dec.Token(); !errors.Is(err2, io.EOF) {
				err = errors.New("trailing data")
			}
		}
		if err == nil && !exactNames(raw, req) {
			err = errors.New("field names differ in case")
		}
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return req, http.StatusRequestEntityTooLarge, "request-too-large", "the body is larger than " + strconv.Itoa(maxIntentBodyBytes) + " bytes"
		}
		// The decoder's message can repeat the caller's text (an unknown field's name): not sent.
		return req, http.StatusBadRequest, "invalid-request", "the body is not a JSON object with the documented fields"
	}
	return req, 0, "", ""
}

// terms converts the request into the engine's terms and collects every problem of the
// conversion, so a client fixes them in one round trip. What the engine decides (is the asset
// enabled, is the address valid) is left to the engine.
func (req createIntentRequest) terms(agent kernel.ID) (paymentengine.Terms, []FieldError) {
	var errs []FieldError
	bad := func(field, code string) { errs = append(errs, FieldError{Field: field, Code: code}) }

	payer := account(req.Payer, "payer", bad)
	payee := account(req.Payee, "payee", bad)

	// An amount with a value but no asset is told so; with neither it is left for the engine to
	// report as missing.
	var amount kernel.Money
	switch src, srcOK := asset(req.Amount.Asset, "amount.asset", bad); {
	case req.Amount.Asset == nil && req.Amount.Value != "":
		bad("amount.asset", "required")
	case req.Amount.Asset != nil && srcOK:
		amount = amountOf(src, req.Amount.Value, bad)
	}
	dst, _ := asset(req.Destination, "destination", bad)

	var expires time.Time
	if req.ExpiresAt != "" {
		t, err := time.Parse(time.RFC3339, req.ExpiresAt)
		if err != nil {
			bad("expires_at", "invalid_timestamp")
		} else {
			expires = t.UTC()
		}
	}
	if len(errs) > 0 {
		return paymentengine.Terms{}, errs
	}
	return paymentengine.Terms{
		AgentID:     agent,
		Payer:       payer,
		Payee:       payee,
		Amount:      amount,
		Destination: dst,
		Protocol:    paymentengine.ProtocolContext{Kind: paymentengine.ProtocolKind(req.Protocol.Kind), Reference: req.Protocol.Reference},
		ExpiresAt:   expires,
	}, nil
}

// account converts a payer or payee. A network that is not a CAIP-2 id is a conversion error; a
// missing one is left for the engine to report.
func account(a accountJSON, field string, bad func(field, code string)) paymentengine.AccountRef {
	ref := paymentengine.AccountRef{Address: a.Address}
	if a.Network == "" {
		return ref
	}
	n, err := kernel.ParseNetwork(a.Network)
	if err != nil {
		bad(field+".network", "invalid_network")
		return ref
	}
	ref.Network = n
	return ref
}

// asset converts an asset object. An absent one is the zero asset, which the engine reports.
func asset(a *assetJSON, field string, bad func(field, code string)) (kernel.Asset, bool) {
	if a == nil {
		return kernel.Asset{}, true
	}
	n, err := kernel.ParseNetwork(a.Network)
	if err != nil {
		bad(field+".network", "invalid_network")
		return kernel.Asset{}, false
	}
	if a.Decimals == nil {
		bad(field+".decimals", "required")
		return kernel.Asset{}, false
	}
	if *a.Decimals < 0 || *a.Decimals > kernel.MaxDecimals {
		bad(field+".decimals", "invalid_decimals")
		return kernel.Asset{}, false
	}
	out, err := kernel.NewAsset(n, a.ID, uint8(*a.Decimals))
	if err != nil {
		bad(field+".id", "invalid_asset_id")
		return kernel.Asset{}, false
	}
	return out, true
}

// amountOf parses the amount: a plain base-10 integer string, in the asset's smallest unit. No
// sign, no fraction, no exponent, no leading zeros, nothing that is not a digit, within int64.
func amountOf(a kernel.Asset, s string, bad func(field, code string)) kernel.Money {
	if s == "" {
		bad("amount.value", "required")
		return kernel.Money{}
	}
	if len(s) > 19 || strings.Trim(s, "0123456789") != "" || (len(s) > 1 && s[0] == '0') {
		bad("amount.value", "invalid_amount")
		return kernel.Money{}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		bad("amount.value", "invalid_amount")
		return kernel.Money{}
	}
	m, err := kernel.NewMoney(a, n)
	if err != nil {
		bad("amount.value", "invalid_amount")
		return kernel.Money{}
	}
	return m
}

// exactNames reports whether every object key in the body is spelled exactly as the request type
// names it. encoding/json matches keys without regard to case, so "PAYER" would otherwise be read
// as "payer" although the contract allows only the documented names. The decoded request is
// encoded again, which lists every name it can carry, and each key of the original must be among
// them at the same place.
func exactNames(raw []byte, req createIntentRequest) bool {
	canonical, err := json.Marshal(req)
	if err != nil {
		return false
	}
	var got, want any
	if json.Unmarshal(raw, &got) != nil || json.Unmarshal(canonical, &want) != nil {
		return false
	}
	return keysWithin(got, want)
}

func keysWithin(got, want any) bool {
	g, ok := got.(map[string]any)
	if !ok {
		return true
	}
	w, ok := want.(map[string]any)
	if !ok {
		return true
	}
	for k, v := range g {
		wv, present := w[k]
		if !present || !keysWithin(v, wv) {
			return false
		}
	}
	return true
}
