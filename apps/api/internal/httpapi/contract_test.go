package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

// The OpenAPI file is the contract: these tests drive the real handlers and check every answer
// against it. The status must be documented for the operation, the body must satisfy the schema
// of that response, and every header the response declares must be there. A documented
// response nobody exercised is reported too, so the file cannot promise what no test produces.
//
// Schemas are checked as JSON Schema 2020-12, which is what OpenAPI 3.1 uses. The structure of
// the document itself (paths, parameters, security) is linted by `npm run lint:openapi`.

type spec struct {
	doc map[string]any
	c   *jsonschema.Compiler
}

func loadSpec(t *testing.T) *spec {
	t.Helper()
	raw, err := os.ReadFile("../../openapi/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	// Round-trip through JSON so the compiler sees plain JSON values.
	j, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var plain any
	if err := json.Unmarshal(j, &plain); err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource("openapi.json", plain); err != nil {
		t.Fatal(err)
	}
	return &spec{doc: plain.(map[string]any), c: c}
}

func (s *spec) schema(t *testing.T, pointer string) *jsonschema.Schema {
	t.Helper()
	sch, err := s.c.Compile("openapi.json#" + pointer)
	if err != nil {
		t.Fatalf("schema %s: %v", pointer, err)
	}
	return sch
}

func dig(m map[string]any, keys ...string) map[string]any {
	for _, k := range keys {
		next, _ := m[k].(map[string]any)
		if next == nil {
			return nil
		}
		m = next
	}
	return m
}

func escape(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1") }

// resolve follows a "$ref" of a Response Object, returning the object and its JSON pointer.
func (s *spec) resolve(obj map[string]any, pointer string) (map[string]any, string) {
	for {
		ref, ok := obj["$ref"].(string)
		if !ok {
			return obj, pointer
		}
		pointer = strings.TrimPrefix(ref, "#")
		obj = s.doc
		for _, part := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
			part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
			obj, _ = obj[part].(map[string]any)
		}
	}
}

type coverage map[string]bool

// check verifies one answer of operation `method template` against the contract.
func (s *spec) check(t *testing.T, seen coverage, method, template string, r result) {
	t.Helper()
	op := dig(s.doc, "paths", template, strings.ToLower(method))
	if op == nil {
		t.Errorf("%s %s is not in the contract", method, template)
		return
	}
	key := strings.Join([]string{strings.ToLower(method), template, itoa(r.StatusCode)}, " ")
	seen[key] = true
	resp := dig(op, "responses", itoa(r.StatusCode))
	if resp == nil {
		t.Errorf("%s %s answered %d, which the contract does not document: %s", method, template, r.StatusCode, r.Body)
		return
	}
	respPtr := "/paths/" + escape(template) + "/" + strings.ToLower(method) + "/responses/" + itoa(r.StatusCode)
	resp, respPtr = s.resolve(resp, respPtr)

	// Declared headers are present.
	for name := range dig(resp, "headers") {
		if r.Header.Get(name) == "" {
			t.Errorf("%s %s %d: the contract declares header %s and the response has none", method, template, r.StatusCode, name)
		}
	}

	content := dig(resp, "content")
	if content == nil {
		return
	}
	ct := r.Header.Get("Content-Type")
	if i := strings.Index(ct, ";"); i >= 0 {
		ct = ct[:i]
	}
	media := dig(content, ct)
	if media == nil {
		t.Errorf("%s %s %d: content type %q is not documented (%v)", method, template, r.StatusCode, ct, keys(content))
		return
	}
	if ct == "application/problem+json" && r.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("%s %s %d: a problem answer must carry Cache-Control: no-store", method, template, r.StatusCode)
	}
	var body any
	if err := json.Unmarshal(r.Body, &body); err != nil {
		t.Errorf("%s %s %d: the body is not JSON: %q", method, template, r.StatusCode, r.Body)
		return
	}
	sch := s.schema(t, respPtr+"/content/"+escape(ct)+"/schema")
	if err := sch.Validate(body); err != nil {
		t.Errorf("%s %s %d: the body does not satisfy the contract: %v\n%s", method, template, r.StatusCode, err, r.Body)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestTheContractSchemasAcceptTheirExamples(t *testing.T) {
	s := loadSpec(t)
	example := dig(s.doc, "paths", "/v1/payment-intents", "post", "requestBody", "content", "application/json")["example"]
	if example == nil {
		t.Fatal("the create request has no example")
	}
	sch := s.schema(t, "/components/schemas/CreatePaymentIntentRequest")
	if err := sch.Validate(example); err != nil {
		t.Errorf("the documented example does not satisfy its own schema: %v", err)
	}
	// And it is rejected when it should be.
	bad := map[string]any{"payer": 1}
	if err := sch.Validate(bad); err == nil {
		t.Error("the request schema accepts nonsense")
	}
	extra := map[string]any{}
	b, _ := json.Marshal(example)
	_ = json.Unmarshal(b, &extra)
	extra["agent_id"] = "agt_aaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := sch.Validate(extra); err == nil {
		t.Error("the request schema accepts an agent_id")
	}
}

func TestHandlersSatisfyTheContract(t *testing.T) {
	s := loadSpec(t)
	e := newIntentEnv(t)
	seen := coverage{}
	const coll, item = "/v1/payment-intents", "/v1/payment-intents/{id}"

	// The documented example is a request the server accepts, as written.
	example, _ := json.Marshal(dig(s.doc, "paths", coll, "post", "requestBody", "content", "application/json")["example"])
	hdr := func(key string) map[string]string {
		h := map[string]string{"Content-Type": "application/json"}
		if key != "" {
			h["Idempotency-Key"] = key
		}
		return h
	}
	created := e.do(t, http.MethodPost, coll, e.agentTok, hdr("example-key"), example)
	if created.StatusCode != http.StatusCreated {
		t.Fatalf("the documented example was not accepted: %d %s", created.StatusCode, created.Body)
	}
	s.check(t, seen, "POST", coll, created)
	id := decode[IntentResponse](t, created).ID

	valid, _ := json.Marshal(e.validBody())
	other := e.validBody()
	other["amount"].(map[string]any)["value"] = "7"
	otherRaw, _ := json.Marshal(other)
	invalid, _ := json.Marshal(map[string]any{"amount": map[string]any{"value": "x"}})
	unknown := []byte(`{"unknown_field_xyz":1}`)

	post := func(token string, h map[string]string, body []byte) result {
		return e.do(t, http.MethodPost, coll, token, h, body)
	}
	for name, r := range map[string]result{
		"replay":            post(e.agentTok, hdr("example-key"), example),
		"conflict":          post(e.agentTok, hdr("example-key"), otherRaw),
		"key missing":       post(e.agentTok, hdr(""), valid),
		"invalid body":      post(e.agentTok, hdr("k1"), unknown),
		"unauthenticated":   post("", hdr("k2"), valid),
		"wrong credential":  post(e.agentTok[:70]+"AAAA", hdr("k2"), valid),
		"revoked":           func() result { return post(e.revokedTok(t), hdr("k2"), valid) }(),
		"approver":          post(e.apprTok, hdr("k2"), valid),
		"too large":         post(e.agentTok, hdr("k3"), append(append([]byte(`{"payer":{"address":"`), bytes.Repeat([]byte("a"), 20<<10)...), []byte(`"}}`)...)),
		"wrong media type":  post(e.agentTok, map[string]string{"Content-Type": "text/plain", "Idempotency-Key": "k4"}, valid),
		"invalid terms":     post(e.agentTok, hdr("k5"), invalid),
		"credential in url": e.do(t, http.MethodPost, coll+"?access_token=x", e.agentTok, hdr("k6"), valid),
		"wrong method":      e.do(t, http.MethodGet, coll, e.agentTok, nil, nil),
	} {
		t.Run("POST "+name, func(t *testing.T) { s.check(t, seen, "POST", coll, r) })
	}
	e.intents.putErr = errors.New("db down")
	s.check(t, seen, "POST", coll, post(e.agentTok, hdr("k7"), valid))
	e.intents.putErr = nil
	e.store.err = errors.New("credential store down")
	s.check(t, seen, "POST", coll, post(e.agentTok, hdr("k8"), valid))
	s.check(t, seen, "GET", item, e.do(t, http.MethodGet, coll+"/"+id, e.agentTok, nil, nil))
	e.store.err = nil

	for name, r := range map[string]result{
		"read":              e.do(t, http.MethodGet, coll+"/"+id, e.agentTok, nil, nil),
		"another agent":     e.do(t, http.MethodGet, coll+"/"+id, e.tokenB, nil, nil),
		"malformed id":      e.do(t, http.MethodGet, coll+"/nope", e.agentTok, nil, nil),
		"unauthenticated":   e.do(t, http.MethodGet, coll+"/"+id, "", nil, nil),
		"approver":          e.do(t, http.MethodGet, coll+"/"+id, e.apprTok, nil, nil),
		"credential in url": e.do(t, http.MethodGet, coll+"/"+id+"?api_key=x", e.agentTok, nil, nil),
		"wrong method":      e.do(t, http.MethodDelete, coll+"/"+id, e.agentTok, nil, nil),
	} {
		t.Run("GET "+name, func(t *testing.T) { s.check(t, seen, "GET", item, r) })
	}
	e.intents.getErr = errors.New("db down")
	s.check(t, seen, "GET", item, e.do(t, http.MethodGet, coll+"/"+id, e.agentTok, nil, nil))
	e.intents.getErr = nil

	// Every documented response of the payment-intent operations was produced by a test above.
	var unexercised []string
	for path, pv := range dig(s.doc, "paths") {
		if !strings.HasPrefix(path, coll) {
			continue
		}
		for method, ov := range pv.(map[string]any) {
			for code := range dig(ov.(map[string]any), "responses") {
				if !seen[method+" "+path+" "+code] {
					unexercised = append(unexercised, strings.ToUpper(method)+" "+path+" "+code)
				}
			}
		}
	}
	sort.Strings(unexercised)
	if len(unexercised) > 0 {
		t.Errorf("responses in the contract that no test produces: %v", unexercised)
	}
}

// A real checker is one that can fail: the same machinery refuses a body that breaks the schema.
func TestTheContractCheckCanFail(t *testing.T) {
	s := loadSpec(t)
	sch := s.schema(t, "/components/schemas/PaymentIntent")
	for name, body := range map[string]string{
		"a float amount":   `{"id":"pi_aaaaaaaaaaaaaaaaaaaaaaaaaa","agent_id":"agt_aaaaaaaaaaaaaaaaaaaaaaaaaa","state":"REQUESTED","route":"SINGLE_CHAIN","payer":{"network":"a","address":"b"},"payee":{"network":"a","address":"b"},"amount":{"value":1.5,"asset":{"network":"a","id":"b","decimals":7}},"destination":{"network":"a","id":"b","decimals":7},"protocol":{"kind":"direct"},"expires_at":"2026-12-17T13:00:00Z","created_at":"2026-12-17T12:00:00Z","updated_at":"2026-12-17T12:00:00Z"}`,
		"an unknown state": `{"id":"pi_aaaaaaaaaaaaaaaaaaaaaaaaaa","agent_id":"agt_aaaaaaaaaaaaaaaaaaaaaaaaaa","state":"PENDING_APPROVAL","route":"SINGLE_CHAIN","payer":{"network":"a","address":"b"},"payee":{"network":"a","address":"b"},"amount":{"value":"1","asset":{"network":"a","id":"b","decimals":7}},"destination":{"network":"a","id":"b","decimals":7},"protocol":{"kind":"direct"},"expires_at":"2026-12-17T13:00:00Z","created_at":"2026-12-17T12:00:00Z","updated_at":"2026-12-17T12:00:00Z"}`,
		"a bad timestamp":  `{"id":"pi_aaaaaaaaaaaaaaaaaaaaaaaaaa","agent_id":"agt_aaaaaaaaaaaaaaaaaaaaaaaaaa","state":"REQUESTED","route":"SINGLE_CHAIN","payer":{"network":"a","address":"b"},"payee":{"network":"a","address":"b"},"amount":{"value":"1","asset":{"network":"a","id":"b","decimals":7}},"destination":{"network":"a","id":"b","decimals":7},"protocol":{"kind":"direct"},"expires_at":"tomorrow","created_at":"2026-12-17T12:00:00Z","updated_at":"2026-12-17T12:00:00Z"}`,
		"a missing field":  `{"id":"pi_aaaaaaaaaaaaaaaaaaaaaaaaaa"}`,
	} {
		var v any
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		if err := sch.Validate(v); err == nil {
			t.Errorf("%s: the schema accepted it", name)
		}
	}
}
