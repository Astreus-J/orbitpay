package signertest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
	"github.com/Astreus-J/orbitpay/services/payment-engine/signer"
)

var bg = context.Background()

func newSigner(t testing.TB) *Signer {
	t.Helper()
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func req(s *Signer, payload string) signer.Request {
	return signer.Request{Network: kernel.StellarTestnet, Account: s.Account(), Payload: []byte(payload)}
}

// newKnown is a signer whose private key the test knows, to look for it in whatever gets printed.
func newKnown(t testing.TB) (*Signer, ed25519.PrivateKey) {
	t.Helper()
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	s, err := fromRandom(bytes.NewReader(seed))
	if err != nil {
		t.Fatal(err)
	}
	key := ed25519.NewKeyFromSeed(seed)
	if !bytes.Equal(key.Public().(ed25519.PublicKey), s.PublicKey()) {
		t.Fatal("the key the test derived is not the signer's")
	}
	return s, key
}

const testnetPayload = `{"v":1,"network":"stellar:testnet","source":"G","payee":"G2","asset":"USDC","amount":250}`

func TestStellarAddressOfTheZeroKeyIsTheKnownNullAccount(t *testing.T) {
	// A regression value for the all-zero key (the address usually called Stellar's null account).
	// It was taken from this code's output, not from a Stellar library: what checks the encoding
	// independently is the CRC check value and the structural test below.
	const want = "GAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAWHF"
	if len(want) != 56 {
		t.Fatalf("the expected address has %d characters; a strkey has 56", len(want))
	}
	if got := stellarAddress(make(ed25519.PublicKey, 32)); got != want {
		t.Errorf("address = %s; want %s", got, want)
	}
}

func TestTheAddressIsAValidStrkeyOfThePublicKey(t *testing.T) {
	s := newSigner(t)
	addr := s.Account().Address
	if len(addr) != 56 || addr[0] != 'G' || s.Account().Network != kernel.StellarTestnet {
		t.Fatalf("account = %v", s.Account())
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(addr)
	if err != nil || len(raw) != 35 {
		t.Fatalf("decode: %v, %d bytes", err, len(raw))
	}
	if raw[0] != 6<<3 || binary.LittleEndian.Uint16(raw[33:]) != crc16(raw[:33]) || !bytes.Equal(raw[1:33], s.PublicKey()) {
		t.Errorf("not the strkey of the public key: % x", raw)
	}
}

func TestCRC16MatchesTheXModemCheckValue(t *testing.T) {
	if got := crc16([]byte("123456789")); got != 0x31c3 {
		t.Errorf("crc16 = %#x; want 0x31c3", got)
	}
}

func TestEverySignerHasItsOwnKeyAndAccount(t *testing.T) {
	a, b := newSigner(t), newSigner(t)
	if a.Account() == b.Account() || bytes.Equal(a.PublicKey(), b.PublicKey()) {
		t.Error("two signers share a key")
	}
}

func TestSignsTestnetPayloadsWithTheKeyOfItsAccount(t *testing.T) {
	s := newSigner(t)
	r := req(s, testnetPayload)
	for name, sign := range map[string]func(context.Context, signer.Request) (chain.Signature, error){
		"transaction": s.SignTransaction, "auth entry": s.SignAuthEntry,
	} {
		sig, err := sign(bg, r)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if sig.Account != s.Account() || !ed25519.Verify(s.PublicKey(), r.Payload, sig.Data) {
			t.Errorf("%s: the signature does not verify for the account", name)
		}
		if ed25519.Verify(newSigner(t).PublicKey(), r.Payload, sig.Data) {
			t.Errorf("%s: the signature verifies under another key", name)
		}
		if ed25519.Verify(s.PublicKey(), []byte(testnetPayload+" "), sig.Data) {
			t.Errorf("%s: the signature covers more than the payload", name)
		}
	}
}

func TestPublicKeyIsACopy(t *testing.T) {
	s := newSigner(t)
	pk := s.PublicKey()
	pk[0] ^= 0xff
	if bytes.Equal(pk, s.PublicKey()) {
		t.Error("PublicKey returns the signer's own bytes")
	}
}

func TestRefusesAnythingButTestnet(t *testing.T) {
	s := newSigner(t)
	for _, n := range []kernel.Network{"stellar:pubnet", "stellar:mainnet", "eip155:1", "", "stellar:Testnet", "stellar:testnet "} {
		r := req(s, testnetPayload)
		r.Network = n
		for _, sign := range []func(context.Context, signer.Request) (chain.Signature, error){s.SignTransaction, s.SignAuthEntry} {
			sig, err := sign(bg, r)
			if !errors.Is(err, signer.ErrRefused) || len(sig.Data) != 0 {
				t.Errorf("network %q: sig %v, err %v; want ErrRefused and nothing signed", n, sig, err)
			}
		}
	}
}

func TestRefusesAPayloadThatLooksLikeMainnetEvenForTestnet(t *testing.T) {
	s := newSigner(t)
	hash := sha256.Sum256([]byte(mainnetPassphrase))
	futureHash := sha256.Sum256([]byte("Test SDF Future Network ; October 2022"))
	standaloneHash := sha256.Sum256([]byte("Standalone Network ; February 2017"))
	for name, payload := range map[string][]byte{
		"the passphrase":          []byte(`{"passphrase":"Public Global Stellar Network ; September 2015"}`),
		"the passphrase in caps":  []byte("PUBLIC GLOBAL STELLAR NETWORK"),
		"the CAIP id":             []byte(`{"network":"stellar:pubnet"}`),
		"the word":                []byte(`{"note":"Mainnet payment"}`),
		"its hash at the start":   append(append([]byte(nil), hash[:]...), []byte("envelope")...),
		"its hash in the middle":  append(append([]byte("xx"), hash[:]...), []byte("yy")...),
		"another CAIP-2 chain id": []byte(`{"network":"eip155:1","to":"0xabc"}`),
		"a test id with a suffix": []byte(`{"network":"stellar:testnet2"}`),
		"anything shaped like a chain id (fails closed)": []byte(`{"memo":"order:42"}`),
		"a solana id":                        []byte(`{"chain":"solana:5eykt4UsFv8P8NJdTREpY1vzqKqZKvdp"}`),
		"futurenet passphrase":               []byte(`{"passphrase":"Test SDF Future Network ; October 2022"}`),
		"standalone passphrase":              []byte(`{"passphrase":"Standalone Network ; February 2017"}`),
		"futurenet hash":                     append(append([]byte("xx"), futureHash[:]...), 'y'),
		"standalone hash":                    append([]byte("x"), standaloneHash[:]...),
		"testnet next to pubnet":             []byte(`{"a":"stellar:testnet","b":"stellar:pubnet"}`),
		"testnet next to another passphrase": []byte("Test SDF Network ; September 2015 and Test SDF Future Network ; October 2022"),
	} {
		r := req(s, "")
		r.Payload = payload
		sig, err := s.SignTransaction(bg, r)
		if !errors.Is(err, signer.ErrRefused) || len(sig.Data) != 0 {
			t.Errorf("%s: sig %v, err %v; want ErrRefused and nothing signed", name, sig, err)
		}
	}
	// What belongs to testnet is fine, however much of it there is.
	for _, ok := range []string{
		"Test SDF Network ; September 2015",
		"test sdf network ; september 2015 twice: Test SDF Network ; September 2015",
		`{"network":"stellar:testnet","at":"2026-12-17T10:30:00Z","memo":"order 42","url":"https://example.test/a:b"}`,
	} {
		if _, err := s.SignTransaction(bg, req(s, ok)); err != nil {
			t.Errorf("%q was refused: %v", ok, err)
		}
	}
}

func TestRefusesAnotherAccountAndBadPayloads(t *testing.T) {
	s := newSigner(t)
	other := newSigner(t)
	r := req(s, testnetPayload)
	r.Account = other.Account()
	if _, err := s.SignTransaction(bg, r); !errors.Is(err, signer.ErrUnknownAccount) {
		t.Errorf("another account: %v", err)
	}
	r.Account = chain.Account{Network: "stellar:pubnet", Address: s.Account().Address}
	if _, err := s.SignTransaction(bg, r); !errors.Is(err, signer.ErrUnknownAccount) {
		t.Errorf("the same address on another network: %v", err)
	}
	if _, err := s.SignTransaction(bg, signer.Request{Network: kernel.StellarTestnet}); !errors.Is(err, signer.ErrUnknownAccount) {
		t.Errorf("no account: %v", err)
	}
	for name, payload := range map[string][]byte{"nil": nil, "empty": {}, "too large": bytes.Repeat([]byte("a"), MaxPayload+1)} {
		r := req(s, "")
		r.Payload = payload
		if _, err := s.SignTransaction(bg, r); !errors.Is(err, signer.ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.SignTransaction(bg, func() signer.Request { r := req(s, ""); r.Payload = bytes.Repeat([]byte("a"), MaxPayload); return r }()); err != nil {
		t.Errorf("a payload of exactly MaxPayload: %v", err)
	}
}

func TestRefusalsNeverRepeatThePayload(t *testing.T) {
	s := newSigner(t)
	const secretish = "SECRET-LOOKING-PAYLOAD-pubnet-0123456789"
	r := req(s, secretish)
	_, err := s.SignTransaction(bg, r)
	if err == nil || strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), s.Account().Address) {
		t.Errorf("err = %v", err)
	}
}

func TestACancelledContextSignsNothing(t *testing.T) {
	s := newSigner(t)
	ctx, cancel := context.WithCancel(bg)
	cancel()
	for _, sign := range []func(context.Context, signer.Request) (chain.Signature, error){s.SignTransaction, s.SignAuthEntry} {
		if sig, err := sign(ctx, req(s, testnetPayload)); !errors.Is(err, context.Canceled) || len(sig.Data) != 0 {
			t.Errorf("sig %v, err %v", sig, err)
		}
	}
}

func TestConcurrentSigningIsSafe(t *testing.T) {
	s := newSigner(t)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := req(s, fmt.Sprintf("%s-%d", testnetPayload, i))
			sig, err := s.SignTransaction(bg, r)
			if err != nil || !ed25519.Verify(s.PublicKey(), r.Payload, sig.Data) {
				t.Errorf("payload %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
}

// --- the key never shows ---

// leaks reports every encoding of the private key (or its seed) found in out.
func leaks(key ed25519.PrivateKey, out string) []string {
	var found []string
	forms := map[string][]byte{"private key": key, "seed": key.Seed()}
	for name, k := range forms {
		for enc, text := range map[string]string{
			"hex":       hex.EncodeToString(k),
			"HEX":       strings.ToUpper(hex.EncodeToString(k)),
			"base64":    base64.StdEncoding.EncodeToString(k),
			"base64url": base64.RawURLEncoding.EncodeToString(k),
			"base32":    base32.StdEncoding.EncodeToString(k),
			"%v bytes":  fmt.Sprintf("%v", []byte(k)),
			"go syntax": strings.TrimPrefix(fmt.Sprintf("%#v", []byte(k)), "[]byte"),
		} {
			if strings.Contains(out, text) {
				found = append(found, name+" as "+enc)
			}
		}
		if strings.Contains(out, string(k)) {
			found = append(found, name+" as raw bytes")
		}
	}
	return found
}

func TestThePrivateKeyNeverShowsWhenTheSignerIsPrinted(t *testing.T) {
	s, key := newKnown(t)
	type holder struct {
		Name   string
		Signer *Signer
		Value  Signer
	}
	h := holder{"h", s, *s}
	var logText, logJSON bytes.Buffer
	slog.New(slog.NewTextHandler(&logText, nil)).Info("signer", "signer", s, "value", *s, "holder", h)
	slog.New(slog.NewJSONHandler(&logJSON, nil)).Info("signer", "signer", s, "value", *s, "holder", h)
	j1, _ := json.Marshal(s)
	j2, _ := json.Marshal(h)
	outputs := map[string]string{
		"%v": fmt.Sprintf("%v", s), "%+v": fmt.Sprintf("%+v", s), "%#v": fmt.Sprintf("%#v", s), "%s": fmt.Sprintf("%s", s),
		"%x": fmt.Sprintf("%x", s), "%d": fmt.Sprintf("%d", s), "%q": fmt.Sprintf("%q", s), "%T": fmt.Sprintf("%T", s),
		"value %v": fmt.Sprintf("%v", *s), "value %+v": fmt.Sprintf("%+v", *s), "value %#v": fmt.Sprintf("%#v", *s),
		"holder %v": fmt.Sprintf("%v", h), "holder %+v": fmt.Sprintf("%+v", h), "holder %#v": fmt.Sprintf("%#v", h),
		"Println": fmt.Sprintln(s), "String": s.String(),
		"error wrapping": fmt.Errorf("signing with %v: %w", s, signer.ErrRefused).Error(),
		"text log":       logText.String(), "json log": logJSON.String(), "json": string(j1) + string(j2),
	}
	for name, out := range outputs {
		if f := leaks(key, out); len(f) > 0 {
			t.Errorf("%s shows the key: %v", name, f)
		}
		if name != "%T" && !strings.Contains(out, s.Account().Address) && name != "%d" && name != "%x" && name != "%q" {
			t.Errorf("%s does not even show the address: %q", name, out)
		}
	}
	// The check itself can fail: a plain print of the key is caught.
	if len(leaks(key, fmt.Sprintf("%x", []byte(key)))) == 0 {
		t.Error("the leak check does not see a leaked key")
	}
}

func TestSignaturesAndRefusalsNeverCarryTheKey(t *testing.T) {
	s, key := newKnown(t)
	sig, _ := s.SignTransaction(bg, req(s, testnetPayload))
	_, refused := s.SignTransaction(bg, req(s, "pubnet"))
	for name, out := range map[string]string{"signature": fmt.Sprintf("%+v", sig), "refusal": refused.Error()} {
		if f := leaks(key, out); len(f) > 0 {
			t.Errorf("%s shows the key: %v", name, f)
		}
	}
}

// fmt cannot call methods on an unexported field and prints it by reflection, so a struct that
// holds a Signer in a field of its own is the case Format alone does not cover.
func TestThePrivateKeyNeverShowsWhenTheSignerIsInAnUnexportedField(t *testing.T) {
	s, key := newKnown(t)
	type byValue struct{ inner Signer }
	type byPointer struct{ inner *Signer }
	type nested struct{ in byValue }
	var logText, logJSON bytes.Buffer
	slog.New(slog.NewTextHandler(&logText, nil)).Info("x", "v", byValue{*s}, "p", byPointer{s}, "n", nested{byValue{*s}})
	slog.New(slog.NewJSONHandler(&logJSON, nil)).Info("x", "v", byValue{*s}, "p", byPointer{s}, "n", nested{byValue{*s}})
	outputs := map[string]string{"text log": logText.String(), "json log": logJSON.String()}
	for _, v := range []any{byValue{*s}, byPointer{s}, nested{byValue{*s}}, []Signer{*s}, map[string]Signer{"k": *s}, [1]Signer{*s}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%x", "%d"} {
			outputs[fmt.Sprintf("%T %s", v, verb)] = fmt.Sprintf(verb, v)
		}
	}
	for name, out := range outputs {
		if f := leaks(key, out); len(f) > 0 {
			t.Errorf("%s shows the key: %v", name, f)
		}
	}
}
