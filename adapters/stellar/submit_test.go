package stellar

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

// pauses records the waits Submit asked for instead of making them, and answers a jitter of
// exactly the ceiling so a test can see the ceilings.
type pauses struct {
	mu     sync.Mutex
	ceil   []time.Duration
	waited []time.Duration
}

func (p *pauses) install(c *Client) {
	c.cfg.jitter = func(max time.Duration) time.Duration {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.ceil = append(p.ceil, max)
		return max
	}
	c.cfg.sleep = func(ctx context.Context, d time.Duration) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.waited = append(p.waited, d)
		return ctx.Err()
	}
}

func submitClient(t testing.TB, srv *rpcServer, mod func(*Config)) (*Client, *pauses) {
	t.Helper()
	cfg := Config{RPCURL: srv.URL, Passphrase: network.TestNetworkPassphrase}
	if mod != nil {
		mod(&cfg)
	}
	c, err := New(bg, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	p := &pauses{}
	p.install(c)
	return c, p
}

func isAmbiguous(t testing.TB, err error, hash string) {
	t.Helper()
	var amb *chain.AmbiguousError
	if !errors.As(err, &amb) || !errors.Is(err, chain.ErrAmbiguous) || amb.Hash.String() != hash {
		t.Fatalf("err = %v; want ambiguous with hash %s", err, hash)
	}
	// An ambiguous answer is never also "unavailable" or "rejected", or a caller that tests those
	// first would take it for something it is safe to rebuild after.
	for _, other := range []error{chain.ErrUnavailable, chain.ErrRejected, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, other) {
			t.Fatalf("an ambiguous result also satisfies %v", other)
		}
	}
}

func sends(f fixture, status string) answerFn {
	return func() answer {
		return answer{result: map[string]any{"status": status, "hash": f.Hash, "latestLedger": 1}}
	}
}

type answerFn = func() answer

func found(f fixture) answerFn {
	return func() answer {
		return answer{result: map[string]any{"status": "SUCCESS", "txHash": f.Hash, "ledger": 1, "latestLedger": 2}}
	}
}

func notFound() answerFn {
	return func() answer { return answer{result: map[string]any{"status": "NOT_FOUND", "latestLedger": 2}} }
}

// --- what the real testnet said (recorded) ---

func TestSubmitAnAcceptedTransactionIsSentOnceAndNotRead(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	srv := replay(t, f, nil)
	c, p := submitClient(t, srv, nil)
	hash, err := c.Submit(bg, f.signed(t))
	if err != nil || hash.String() != f.Hash {
		t.Fatalf("got %q, %v; want %s", hash, err, f.Hash)
	}
	if srv.count("sendTransaction") != 1 || srv.count("getTransaction") != 0 || len(p.waited) != 0 {
		t.Errorf("send %d, read %d, pauses %v", srv.count("sendTransaction"), srv.count("getTransaction"), p.waited)
	}
}

func TestSubmitATransactionThatAlreadyLandedIsFoundNotResent(t *testing.T) {
	// Recorded: sending a transaction again after it was applied is answered TRY_AGAIN_LATER, which
	// looks like "not now, ask again". Read by hash, it is found, and nothing more is sent.
	f := loadFixture(t, "submit_again_after_landed")
	srv := replay(t, f, nil)
	c, p := submitClient(t, srv, nil)
	hash, err := c.Submit(bg, f.signed(t))
	if err != nil || hash.String() != f.Hash {
		t.Fatalf("got %q, %v", hash, err)
	}
	if srv.count("sendTransaction") != 1 || srv.count("getTransaction") != 1 || len(p.waited) != 0 {
		t.Errorf("send %d, read %d, pauses %v", srv.count("sendTransaction"), srv.count("getTransaction"), p.waited)
	}
}

// maxLedgerOf is the last-ledger bound (exclusive) of a fixture's transaction.
func maxLedgerOf(t testing.TB, f fixture) uint32 {
	t.Helper()
	sub, err := (&Client{cfg: Config{Passphrase: network.TestNetworkPassphrase}}).assemble(f.signed(t))
	if err != nil {
		t.Fatal(err)
	}
	return sub.maxLedger
}

// notFoundAt is a read that finds nothing, by an RPC that has ingested up to the ledger.
func notFoundAt(latest uint32) answerFn {
	return func() answer {
		return answer{result: map[string]any{"status": "NOT_FOUND", "latestLedger": latest}}
	}
}

func TestSubmitATransactionWhoseWindowClosedAndWasRefusedIsRejected(t *testing.T) {
	// Recorded: a transaction sent after its ledger window closed is refused (TxTooLate); read by
	// hash it is not found, and the RPC's own latest ledger is past the window.
	f := loadFixture(t, "submit_too_late")
	srv := replay(t, f, nil)
	c, _ := submitClient(t, srv, nil)
	hash, err := c.Submit(bg, f.signed(t))
	if !errors.Is(err, chain.ErrRejected) || hash != "" || errors.Is(err, chain.ErrAmbiguous) {
		t.Fatalf("got %q, %v; want ErrRejected", hash, err)
	}
	if !strings.Contains(err.Error(), "TxTooLate") {
		t.Errorf("err = %v; want the result code", err)
	}
	// It was read before it was called a rejection, and not sent again.
	if srv.count("sendTransaction") != 1 || srv.count("getTransaction") != 1 {
		t.Errorf("send %d, read %d", srv.count("sendTransaction"), srv.count("getTransaction"))
	}
}

func TestSubmitARefusalWhileTheWindowIsOpenIsNotARejection(t *testing.T) {
	// Recorded: another transaction took the sequence number (TxBadSeq) and this one is not found.
	// A transaction that had been applied would be refused the same way, and the RPC may not have
	// ingested its ledger yet: while the window is open nobody can say it will never land.
	f := loadFixture(t, "submit_bad_seq")
	srv := replay(t, f, nil)
	c, _ := submitClient(t, srv, nil)
	hash, err := c.Submit(bg, f.signed(t))
	isAmbiguous(t, err, f.Hash)
	if hash != "" || srv.count("sendTransaction") != 1 {
		t.Errorf("hash %q, sent %d times", hash, srv.count("sendTransaction"))
	}
}

func TestSubmitTheWindowBoundaryDecidesWhetherARefusalIsFinal(t *testing.T) {
	f := loadFixture(t, "submit_bad_seq")
	max := maxLedgerOf(t, f)
	for name, c := range map[string]struct {
		latest uint32
		final  bool
	}{
		"two ledgers before the end":     {max - 2, false},
		"the last ledger that may count": {max - 1, true},
		"past the end":                   {max + 100, true},
		"an RPC that says nothing":       {0, false},
	} {
		srv := replay(t, f, map[string]func() answer{"getTransaction": notFoundAt(c.latest)})
		cl, _ := submitClient(t, srv, nil)
		_, err := cl.Submit(bg, f.signed(t))
		if c.final && !errors.Is(err, chain.ErrRejected) || !c.final && !errors.Is(err, chain.ErrAmbiguous) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestSubmitATransactionThatWasNeverTakenAndWhoseWindowClosedExpired(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	max := maxLedgerOf(t, f)
	srv := replay(t, f, map[string]func() answer{"sendTransaction": sends(f, "TRY_AGAIN_LATER"), "getTransaction": notFoundAt(max + 5)})
	c, _ := submitClient(t, srv, nil)
	_, err := c.Submit(bg, f.signed(t))
	if !errors.Is(err, chain.ErrRejected) || errors.Is(err, chain.ErrAmbiguous) {
		t.Fatalf("err = %v", err)
	}
	if srv.count("sendTransaction") != 1 {
		t.Errorf("sent %d times: nothing can be included after the window", srv.count("sendTransaction"))
	}
}

func TestSubmitAMalformedTransactionIsRejectedWhileTheWindowIsOpen(t *testing.T) {
	f := loadFixture(t, "submit_bad_seq")
	result := func(code xdr.TransactionResultCode) string {
		r := xdr.TransactionResult{Result: xdr.TransactionResultResult{Code: code}}
		s, err := xdr.MarshalBase64(r)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	refusal := func(code xdr.TransactionResultCode) answerFn {
		return func() answer {
			return answer{result: map[string]any{"status": "ERROR", "hash": f.Hash, "errorResultXdr": result(code), "latestLedger": 1}}
		}
	}
	for name, c := range map[string]struct {
		code  xdr.TransactionResultCode
		final bool
	}{
		"malformed":         {xdr.TransactionResultCodeTxMalformed, true},
		"missing operation": {xdr.TransactionResultCodeTxMissingOperation, true},
		"not supported":     {xdr.TransactionResultCodeTxNotSupported, true},
		"bad sequence":      {xdr.TransactionResultCodeTxBadSeq, false},
		"too late":          {xdr.TransactionResultCodeTxTooLate, false},
		"bad auth":          {xdr.TransactionResultCodeTxBadAuth, false},
		"insufficient fee":  {xdr.TransactionResultCodeTxInsufficientFee, false},
	} {
		srv := replay(t, f, map[string]func() answer{"sendTransaction": refusal(c.code), "getTransaction": notFound()})
		cl, _ := submitClient(t, srv, nil)
		_, err := cl.Submit(bg, f.signed(t))
		if c.final && !errors.Is(err, chain.ErrRejected) || !c.final && !errors.Is(err, chain.ErrAmbiguous) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestSubmitWhenTheNetworkNeverAnswersTheResultIsAmbiguousWithTheHash(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	for name, send := range map[string]answerFn{
		"a server error":    func() answer { return answer{status: 500, err: "boom"} },
		"a JSON-RPC error":  func() answer { return answer{err: "boom"} },
		"try again later":   sends(f, "TRY_AGAIN_LATER"),
		"an unknown status": sends(f, "SOMETHING_NEW"),
		"another hash": func() answer {
			return answer{result: map[string]any{"status": "PENDING", "hash": strings.Repeat("0", 64)}}
		},
		"an empty answer": func() answer { return answer{result: map[string]any{}} },
	} {
		t.Run(name, func(t *testing.T) {
			srv := replay(t, f, map[string]func() answer{"sendTransaction": send, "getTransaction": notFound()})
			c, p := submitClient(t, srv, nil)
			hash, err := c.Submit(bg, f.signed(t))
			isAmbiguous(t, err, f.Hash)
			if hash != "" {
				t.Errorf("hash = %q with an ambiguous error", hash)
			}
			// The same bytes were sent the configured number of times, never rebuilt, and the hash
			// was read after each.
			if srv.count("sendTransaction") != DefaultSubmitAttempts || srv.count("getTransaction") != DefaultSubmitAttempts {
				t.Errorf("send %d, read %d; want %d each", srv.count("sendTransaction"), srv.count("getTransaction"), DefaultSubmitAttempts)
			}
			if len(p.waited) != DefaultSubmitAttempts-1 {
				t.Errorf("pauses = %v", p.waited)
			}
		})
	}
}

func TestSubmitAfterATimeoutTheHashIsReadAndTheTransactionIsNotSentAgain(t *testing.T) {
	// The request is sent, the answer never comes, and the transaction did land.
	old := callTimeout
	callTimeout = 150 * time.Millisecond
	t.Cleanup(func() { callTimeout = old })
	f := loadFixture(t, "submit_ok")
	release := make(chan struct{})
	srv := replay(t, f, map[string]func() answer{
		"sendTransaction": func() answer { <-release; return answer{err: "late"} },
		"getTransaction":  found(f),
	})
	c, _ := submitClient(t, srv, nil)
	t.Cleanup(func() { close(release) })
	hash, err := c.Submit(bg, f.signed(t))
	if err != nil || hash.String() != f.Hash {
		t.Fatalf("got %q, %v", hash, err)
	}
	if srv.count("sendTransaction") != 1 || srv.count("getTransaction") != 1 {
		t.Errorf("send %d, read %d; want 1 and 1: the landed transaction must not be sent again", srv.count("sendTransaction"), srv.count("getTransaction"))
	}
}

func TestSubmitFindsATransactionThatLandedAfterAFirstFailure(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	var mu sync.Mutex
	reads := 0
	srv := replay(t, f, map[string]func() answer{
		"sendTransaction": func() answer { return answer{status: 503, err: "busy"} },
		"getTransaction": func() answer {
			mu.Lock()
			defer mu.Unlock()
			reads++
			if reads < 2 {
				return notFound()()
			}
			return found(f)()
		},
	})
	c, p := submitClient(t, srv, nil)
	hash, err := c.Submit(bg, f.signed(t))
	if err != nil || hash.String() != f.Hash {
		t.Fatalf("got %q, %v", hash, err)
	}
	if srv.count("sendTransaction") != 2 || len(p.waited) != 1 {
		t.Errorf("send %d, pauses %v", srv.count("sendTransaction"), p.waited)
	}
}

func TestSubmitDuplicateIsTheSameTransactionAlreadyQueued(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	srv := replay(t, f, map[string]func() answer{"sendTransaction": sends(f, "DUPLICATE")})
	c, _ := submitClient(t, srv, nil)
	if hash, err := c.Submit(bg, f.signed(t)); err != nil || hash.String() != f.Hash {
		t.Fatalf("got %q, %v", hash, err)
	}
	if srv.count("sendTransaction") != 1 || srv.count("getTransaction") != 0 {
		t.Errorf("send %d, read %d; a duplicate answer settles it", srv.count("sendTransaction"), srv.count("getTransaction"))
	}
}

func TestSubmitATransactionThatLandedAndFailedWasStillSubmitted(t *testing.T) {
	// Failed on the chain is an outcome for Get to report; the transaction is not to be sent again.
	f := loadFixture(t, "submit_ok")
	srv := replay(t, f, map[string]func() answer{
		"sendTransaction": sends(f, "TRY_AGAIN_LATER"),
		"getTransaction": func() answer {
			return answer{result: map[string]any{"status": "FAILED", "txHash": f.Hash, "ledger": 5}}
		},
	})
	c, _ := submitClient(t, srv, nil)
	if hash, err := c.Submit(bg, f.signed(t)); err != nil || hash.String() != f.Hash {
		t.Fatalf("got %q, %v", hash, err)
	}
	if srv.count("sendTransaction") != 1 {
		t.Errorf("sent %d times", srv.count("sendTransaction"))
	}
}

func TestSubmitAnErrorIsOnlyARejectionWithProof(t *testing.T) {
	f := loadFixture(t, "submit_bad_seq")
	refusal := func() answer {
		m := map[string]any{}
		_ = decodeInto(f.Sequences["sendTransaction"][0], &m)
		return answer{result: m}
	}
	t.Run("applied by an earlier attempt: found, not rejected", func(t *testing.T) {
		srv := replay(t, f, map[string]func() answer{"sendTransaction": refusal, "getTransaction": found(f)})
		c, _ := submitClient(t, srv, nil)
		if hash, err := c.Submit(bg, f.signed(t)); err != nil || hash.String() != f.Hash {
			t.Fatalf("got %q, %v", hash, err)
		}
	})
	t.Run("the hash cannot be read: ambiguous", func(t *testing.T) {
		srv := replay(t, f, map[string]func() answer{"sendTransaction": refusal, "getTransaction": func() answer { return answer{status: 500, err: "x"} }})
		c, _ := submitClient(t, srv, nil)
		_, err := c.Submit(bg, f.signed(t))
		isAmbiguous(t, err, f.Hash)
	})
	t.Run("a malformed verdict after an attempt that got no answer: ambiguous", func(t *testing.T) {
		malformedResult, err := xdr.MarshalBase64(xdr.TransactionResult{Result: xdr.TransactionResultResult{Code: xdr.TransactionResultCodeTxMalformed}})
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		n := 0
		srv := replay(t, f, map[string]func() answer{
			"sendTransaction": func() answer {
				mu.Lock()
				defer mu.Unlock()
				n++
				if n == 1 {
					return answer{status: 500, err: "x"}
				}
				return answer{result: map[string]any{"status": "ERROR", "hash": f.Hash, "errorResultXdr": malformedResult, "latestLedger": 1}}
			},
			"getTransaction": notFound(),
		})
		c, _ := submitClient(t, srv, nil)
		_, err = c.Submit(bg, f.signed(t))
		isAmbiguous(t, err, f.Hash)
	})
	t.Run("a result that cannot be read, once the window closed, is a rejection with no code to show", func(t *testing.T) {
		srv := replay(t, f, map[string]func() answer{
			"sendTransaction": func() answer {
				return answer{result: map[string]any{"status": "ERROR", "hash": f.Hash, "errorResultXdr": "not xdr", "latestLedger": 1}}
			},
			"getTransaction": notFoundAt(maxLedgerOf(t, f) + 1),
		})
		c, _ := submitClient(t, srv, nil)
		_, err := c.Submit(bg, f.signed(t))
		if !errors.Is(err, chain.ErrRejected) || !strings.Contains(err.Error(), "unreadable") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("an error answer about another hash is not believed", func(t *testing.T) {
		srv := replay(t, f, map[string]func() answer{
			"sendTransaction": func() answer {
				m := map[string]any{}
				_ = decodeInto(f.Sequences["sendTransaction"][0], &m)
				m["hash"] = strings.Repeat("a", 64)
				return answer{result: m}
			},
			"getTransaction": notFound(),
		})
		c, _ := submitClient(t, srv, nil)
		_, err := c.Submit(bg, f.signed(t))
		isAmbiguous(t, err, f.Hash)
	})
}

func TestSubmitNeverTrustsAReadThatIsAboutAnotherTransaction(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	for name, get := range map[string]answerFn{
		"another hash": func() answer {
			return answer{result: map[string]any{"status": "SUCCESS", "txHash": strings.Repeat("b", 64), "ledger": 1}}
		},
		"an unknown status": func() answer { return answer{result: map[string]any{"status": "WEIRD"}} },
	} {
		t.Run(name, func(t *testing.T) {
			srv := replay(t, f, map[string]func() answer{"sendTransaction": sends(f, "TRY_AGAIN_LATER"), "getTransaction": get})
			c, _ := submitClient(t, srv, nil)
			_, err := c.Submit(bg, f.signed(t))
			isAmbiguous(t, err, f.Hash)
		})
	}
}

func TestSubmitPausesGrowWithJitterAndStop(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	srv := replay(t, f, map[string]func() answer{"sendTransaction": sends(f, "TRY_AGAIN_LATER"), "getTransaction": notFound()})
	c, p := submitClient(t, srv, func(cfg *Config) { cfg.SubmitAttempts = MaxSubmitAttempts })
	_, err := c.Submit(bg, f.signed(t))
	isAmbiguous(t, err, f.Hash)
	if srv.count("sendTransaction") != MaxSubmitAttempts {
		t.Errorf("sent %d times", srv.count("sendTransaction"))
	}
	want := []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second, 2 * time.Second, 2 * time.Second, 2 * time.Second}
	if len(p.ceil) != len(want) {
		t.Fatalf("ceilings = %v", p.ceil)
	}
	for i := range want {
		if p.ceil[i] != want[i] || p.waited[i] != want[i] {
			t.Errorf("pause %d: ceiling %v, waited %v; want %v", i+1, p.ceil[i], p.waited[i], want[i])
		}
	}
}

func TestRealJitterStaysBelowItsCeiling(t *testing.T) {
	seen := map[time.Duration]bool{}
	for i := 0; i < 200; i++ {
		d := realJitter(time.Second)
		if d < 0 || d >= time.Second {
			t.Fatalf("jitter = %v", d)
		}
		seen[d] = true
	}
	if len(seen) < 50 {
		t.Errorf("only %d distinct values in 200 draws", len(seen))
	}
	if realJitter(0) != 0 {
		t.Error("a zero ceiling gives a pause")
	}
}

func TestSubmitSingleAttemptConfigured(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	srv := replay(t, f, map[string]func() answer{"sendTransaction": sends(f, "TRY_AGAIN_LATER"), "getTransaction": notFound()})
	c, p := submitClient(t, srv, func(cfg *Config) { cfg.SubmitAttempts = 1 })
	_, err := c.Submit(bg, f.signed(t))
	isAmbiguous(t, err, f.Hash)
	if srv.count("sendTransaction") != 1 || len(p.waited) != 0 {
		t.Errorf("send %d, pauses %v", srv.count("sendTransaction"), p.waited)
	}
}

// --- contexts ---

func TestSubmitWithACancelledContextSendsNothing(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	srv := replay(t, f, nil)
	c, _ := submitClient(t, srv, nil)
	base := srv.total()
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := c.Submit(ctx, f.signed(t)); !errors.Is(err, context.Canceled) || errors.Is(err, chain.ErrAmbiguous) {
		t.Errorf("err = %v", err)
	}
	if srv.total() != base {
		t.Error("a call was made")
	}
}

func TestSubmitWhenTheContextEndsAfterTheSendWasAttemptedIsAmbiguous(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	srv := replay(t, f, map[string]func() answer{"sendTransaction": func() answer {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return answer{err: "late"}
	}})
	c, _ := submitClient(t, srv, nil)
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { _, err := c.Submit(ctx, f.signed(t)); done <- err }()
	<-started
	cancel()
	select {
	case err := <-done:
		isAmbiguous(t, err, f.Hash)
		if srv.count("getTransaction") != 0 {
			t.Error("the hash was read with a context that had ended")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Submit did not return when its context ended")
	}
}

// --- the evidence ---

func TestSubmitHandsEveryAnswerToTheEvidenceHook(t *testing.T) {
	f := loadFixture(t, "submit_again_after_landed")
	var got []SubmitEvidence
	srv := replay(t, f, nil)
	c, _ := submitClient(t, srv, func(cfg *Config) { cfg.OnSubmit = func(e SubmitEvidence) { got = append(got, e) } })
	signed := f.signed(t)
	if _, err := c.Submit(bg, signed); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Status != "TRY_AGAIN_LATER" || got[0].Attempt != 1 || got[0].Hash.String() != f.Hash || got[0].Outcome != "" {
		t.Fatalf("evidence = %+v", got)
	}
	if !strings.Contains(string(got[0].Response), `"status":"TRY_AGAIN_LATER"`) || !strings.Contains(string(got[0].Response), f.Hash) {
		t.Errorf("response = %s", got[0].Response)
	}
	// It holds the network's answer and nothing of what was signed.
	for _, s := range signed.Signatures {
		if strings.Contains(string(got[0].Response), base64.StdEncoding.EncodeToString(s.Data)) || strings.Contains(string(got[0].Response), hex.EncodeToString(s.Data)) {
			t.Error("the evidence carries a signature")
		}
	}

	// A call that got no answer is recorded as such.
	got = nil
	srv2 := replay(t, f, map[string]func() answer{"sendTransaction": func() answer { return answer{status: 500, err: "x"} }, "getTransaction": notFound()})
	c2, _ := submitClient(t, srv2, func(cfg *Config) {
		cfg.SubmitAttempts = 2
		cfg.OnSubmit = func(e SubmitEvidence) { got = append(got, e) }
	})
	_, _ = c2.Submit(bg, signed)
	if len(got) != 2 || got[1].Attempt != 2 || got[0].Outcome != "no_answer" || got[0].Response != nil {
		t.Errorf("evidence = %+v", got)
	}
}

func TestSubmitConfigLimits(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	srv := replay(t, f, nil)
	for _, n := range []int{-1, MaxSubmitAttempts + 1} {
		if _, err := New(bg, Config{RPCURL: srv.URL, Passphrase: network.TestNetworkPassphrase, SubmitAttempts: n}); err == nil {
			t.Errorf("SubmitAttempts %d was accepted", n)
		}
	}
}

// --- what is checked before anything is sent ---

// ownTransaction builds a transaction of our own with a key we hold, for the cases the recorded
// transaction (signed by a key that no longer exists) cannot serve.
func ownTransaction(t testing.TB, kp *keypair.Full) (chain.Signed, chain.TxHash) {
	t.Helper()
	payee := keypair.MustRandom().Address()
	in := input{source: kp.Address(), payee: payee, amount: 1000}
	in.contract = TestnetAssetContract(t)
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount:        &txnbuild.SimpleAccount{AccountID: kp.Address(), Sequence: 7},
		IncrementSequenceNum: true,
		Operations:           []txnbuild.Operation{transferOp(in)},
		BaseFee:              1000,
		Preconditions:        txnbuild.Preconditions{TimeBounds: txnbuild.NewInfiniteTimeout(), LedgerBounds: &txnbuild.LedgerBounds{MaxLedger: 1000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	hash, err := tx.Hash(network.TestNetworkPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	data, err := kp.Sign(hash[:])
	if err != nil {
		t.Fatal(err)
	}
	payload, err := tx.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	acct := chain.Account{Network: kernel.StellarTestnet, Address: kp.Address()}
	return chain.Signed{Payload: payload, Signatures: []chain.Signature{{Account: acct, Data: data}}}, chain.TxHash(hex.EncodeToString(hash[:]))
}

func TestAnOwnSignedTransactionIsSentWithItsSignature(t *testing.T) {
	kp := keypair.MustRandom()
	signed, hash := ownTransaction(t, kp)
	var sent string
	f := loadFixture(t, "submit_ok")
	srv := replay(t, f, map[string]func() answer{"sendTransaction": func() answer {
		return answer{result: map[string]any{"status": "PENDING", "hash": hash.String(), "latestLedger": 1}}
	}})
	srv.onBody = func(b []byte) { sent = string(b) }
	c, _ := submitClient(t, srv, nil)
	got, err := c.Submit(bg, signed)
	if err != nil || got != hash {
		t.Fatalf("got %q, %v; want %s", got, err, hash)
	}
	// What went on the wire is the envelope with the signature attached.
	gen, err := txnbuild.TransactionFromXDR(extractTransaction(t, sent))
	if err != nil {
		t.Fatal(err)
	}
	tx, _ := gen.Transaction()
	if len(tx.Signatures()) != 1 || string(tx.Signatures()[0].Signature) != string(signed.Signatures[0].Data) {
		t.Fatalf("signatures on the wire: %d", len(tx.Signatures()))
	}
	// The hint tells the network which key to check: the last four bytes of the public key.
	raw, err := strkey.Decode(strkey.VersionByteAccountID, kp.Address())
	if err != nil {
		t.Fatal(err)
	}
	if got := tx.Signatures()[0].Hint; string(got[:]) != string(raw[len(raw)-4:]) {
		t.Errorf("hint = %x; want %x", got, raw[len(raw)-4:])
	}
}

func TestSubmitRefusesWhatIsNotAProperlySignedTransactionAndSendsNothing(t *testing.T) {
	kp, stranger := keypair.MustRandom(), keypair.MustRandom()
	signed, _ := ownTransaction(t, kp)
	strangerSigned, _ := ownTransaction(t, stranger)
	acct := func(a string) chain.Account { return chain.Account{Network: kernel.StellarTestnet, Address: a} }
	with := func(mut func(*chain.Signed)) chain.Signed {
		s := chain.Signed{Payload: append([]byte(nil), signed.Payload...), Signatures: append([]chain.Signature(nil), signed.Signatures...)}
		mut(&s)
		return s
	}
	flipped := append([]byte(nil), signed.Signatures[0].Data...)
	flipped[0] ^= 0xff
	var already xdr.TransactionEnvelope
	if err := xdr.SafeUnmarshal(signed.Payload, &already); err != nil {
		t.Fatal(err)
	}
	already.V1.Signatures = []xdr.DecoratedSignature{{Signature: xdr.Signature(signed.Signatures[0].Data)}}
	alreadyBytes, err := already.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	many := make([]chain.Signature, maxSignatures+1)
	for i := range many {
		many[i] = signed.Signatures[0]
	}

	cases := map[string]chain.Signed{
		"nothing":                         {},
		"no payload":                      {Signatures: signed.Signatures},
		"garbage":                         {Payload: []byte("not xdr at all"), Signatures: signed.Signatures},
		"a huge payload":                  {Payload: make([]byte, maxPayloadBytes+1), Signatures: signed.Signatures},
		"no signature":                    {Payload: signed.Payload},
		"a payload that is signed":        {Payload: alreadyBytes, Signatures: signed.Signatures},
		"a flipped signature":             with(func(s *chain.Signed) { s.Signatures[0].Data = flipped }),
		"a short signature":               with(func(s *chain.Signed) { s.Signatures[0].Data = s.Signatures[0].Data[:63] }),
		"an empty signature":              with(func(s *chain.Signed) { s.Signatures[0].Data = nil }),
		"a signature by a stranger":       {Payload: signed.Payload, Signatures: strangerSigned.Signatures},
		"another transaction's signature": with(func(s *chain.Signed) { s.Signatures = strangerSigned.Signatures }),
		"the source with a bad address":   with(func(s *chain.Signed) { s.Signatures[0].Account = acct("GBAD") }),
		"another network":                 with(func(s *chain.Signed) { s.Signatures[0].Account.Network = "stellar:pubnet" }),
		"a seed as the account":           with(func(s *chain.Signed) { s.Signatures[0].Account = acct(stranger.Seed()) }),
		"the same account twice":          with(func(s *chain.Signed) { s.Signatures = append(s.Signatures, s.Signatures[0]) }),
		"too many signatures":             {Payload: signed.Payload, Signatures: many},
	}
	f := loadFixture(t, "submit_ok")
	srv := replay(t, f, nil)
	c, _ := submitClient(t, srv, nil)
	base := srv.total()
	for name, s := range cases {
		hash, err := c.Submit(bg, s)
		if !errors.Is(err, chain.ErrRejected) || hash != "" || errors.Is(err, chain.ErrAmbiguous) {
			t.Errorf("%s: got %q, %v; want ErrRejected", name, hash, err)
		}
		if err != nil && strings.Contains(err.Error(), stranger.Seed()) {
			t.Errorf("%s: the error repeats a seed", name)
		}
	}
	if srv.total() != base {
		t.Errorf("%d calls were made for transactions that cannot be valid", srv.total()-base)
	}
}

func TestSubmitRequiresTheSourceToHaveSignedAndBoundsTheSigners(t *testing.T) {
	kp := keypair.MustRandom()
	signed, hash := ownTransaction(t, kp)
	hb, _ := hex.DecodeString(hash.String())
	signBy := func(k *keypair.Full) chain.Signature {
		data, err := k.Sign(hb)
		if err != nil {
			t.Fatal(err)
		}
		return chain.Signature{Account: chain.Account{Network: kernel.StellarTestnet, Address: k.Address()}, Data: data}
	}
	f := loadFixture(t, "submit_ok")
	srv := replay(t, f, nil)
	c, _ := submitClient(t, srv, nil)
	base := srv.total()
	// A valid signature over this transaction, but not by its source.
	onlyOther := chain.Signed{Payload: signed.Payload, Signatures: []chain.Signature{signBy(keypair.MustRandom())}}
	if _, err := c.Submit(bg, onlyOther); !errors.Is(err, chain.ErrRejected) {
		t.Errorf("a transaction its source did not sign: err = %v", err)
	}
	// More signers than the network allows, each valid.
	many := chain.Signed{Payload: signed.Payload, Signatures: []chain.Signature{signed.Signatures[0]}}
	for i := 0; i < maxSignatures; i++ {
		many.Signatures = append(many.Signatures, signBy(keypair.MustRandom()))
	}
	if _, err := c.Submit(bg, many); !errors.Is(err, chain.ErrRejected) {
		t.Errorf("%d distinct signers: err = %v", len(many.Signatures), err)
	}
	if srv.total() != base {
		t.Error("a call was made for a transaction that cannot be valid")
	}
}

func TestSubmitAcceptsAnExtraSignerAlongsideTheSource(t *testing.T) {
	kp, other := keypair.MustRandom(), keypair.MustRandom()
	signed, hash := ownTransaction(t, kp)
	hb, _ := hex.DecodeString(hash.String())
	data, err := other.Sign(hb)
	if err != nil {
		t.Fatal(err)
	}
	signed.Signatures = append(signed.Signatures, chain.Signature{Account: chain.Account{Network: kernel.StellarTestnet, Address: other.Address()}, Data: data})
	f := loadFixture(t, "submit_ok")
	srv := replay(t, f, map[string]func() answer{"sendTransaction": func() answer {
		return answer{result: map[string]any{"status": "PENDING", "hash": hash.String()}}
	}})
	c, _ := submitClient(t, srv, nil)
	if got, err := c.Submit(bg, signed); err != nil || got != hash {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestSubmitIsSafeForConcurrentUse(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	srv := replay(t, f, nil)
	c, _ := submitClient(t, srv, nil)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if h, err := c.Submit(bg, f.signed(t)); err != nil || h.String() != f.Hash {
				t.Errorf("got %q, %v", h, err)
			}
		}()
	}
	wg.Wait()
}

// --- the RPC client itself ---

func TestRPCClientRefusesWhatIsNotAnAnswer(t *testing.T) {
	f := loadFixture(t, "native_ok") // a whole prepare is recorded in it, so only the answer under test fails
	const ok = `"result":{"id":"00","protocolVersion":25,"sequence":1000}`
	huge := strings.Repeat("a", maxResponseBytes+10)
	for name, ans := range map[string]answerFn{
		"a result that is a string": func() answer { return answer{result: "nope"} },
		"a literal null result":     func() answer { return answer{raw: `{"jsonrpc":"2.0","id":1,"result":null}`} },
		"a null result":             func() answer { return answer{result: nil} },
		"an HTTP error":             func() answer { return answer{status: 502, err: "bad gateway"} },
		"an error object":           func() answer { return answer{err: "x"} },
		"an oversized answer":       func() answer { return answer{raw: `{"jsonrpc":"2.0","id":1,` + ok + `,"pad":"` + huge + `"}`} },
		"a result with an error": func() answer {
			return answer{raw: `{"jsonrpc":"2.0","id":1,` + ok + `,"error":{"code":1,"message":"x"}}`}
		},
		"a good body, bad status": func() answer { return answer{status: 500, raw: `{"jsonrpc":"2.0","id":1,` + ok + `}`} },
	} {
		t.Run(name, func(t *testing.T) {
			srv := replay(t, f, map[string]func() answer{"getLatestLedger": ans})
			c := connect(t, srv)
			if _, err := c.Prepare(bg, f.request(t)); !errors.Is(err, chain.ErrUnavailable) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestSubmitRefusesATransactionWithNoLastLedger(t *testing.T) {
	kp := keypair.MustRandom()
	in := input{source: kp.Address(), payee: keypair.MustRandom().Address(), amount: 1000, contract: TestnetAssetContract(t)}
	for name, pre := range map[string]txnbuild.Preconditions{
		"time bounds only":     {TimeBounds: txnbuild.NewInfiniteTimeout()},
		"a ledger lower bound": {TimeBounds: txnbuild.NewInfiniteTimeout(), LedgerBounds: &txnbuild.LedgerBounds{MinLedger: 5}},
	} {
		tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
			SourceAccount: &txnbuild.SimpleAccount{AccountID: kp.Address(), Sequence: 7}, IncrementSequenceNum: true,
			Operations: []txnbuild.Operation{transferOp(in)}, BaseFee: 1000, Preconditions: pre,
		})
		if err != nil {
			t.Fatal(err)
		}
		hash, _ := tx.Hash(network.TestNetworkPassphrase)
		data, err := kp.Sign(hash[:])
		if err != nil {
			t.Fatal(err)
		}
		payload, _ := tx.MarshalBinary()
		signed := chain.Signed{Payload: payload, Signatures: []chain.Signature{{Account: chain.Account{Network: kernel.StellarTestnet, Address: kp.Address()}, Data: data}}}
		f := loadFixture(t, "submit_ok")
		srv := replay(t, f, nil)
		c, _ := submitClient(t, srv, nil)
		base := srv.total()
		if _, err := c.Submit(bg, signed); !errors.Is(err, chain.ErrRejected) || !strings.Contains(err.Error(), "last ledger") {
			t.Errorf("%s: err = %v", name, err)
		}
		if srv.total() != base {
			t.Errorf("%s: a call was made", name)
		}
	}
}

func TestTheRPCClientDoesNotFollowRedirectsAndLeavesACallersClientAlone(t *testing.T) {
	f := loadFixture(t, "submit_ok")
	other := replay(t, f, nil) // where a redirect would send the signed transaction
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirector.Close)
	mine := &http.Client{Timeout: 5 * time.Second}
	_, err := New(bg, Config{RPCURL: redirector.URL, Passphrase: network.TestNetworkPassphrase, HTTPClient: mine})
	if !errors.Is(err, chain.ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
	if other.total() != 0 {
		t.Errorf("the redirect was followed: %d calls reached the other host", other.total())
	}
	if mine.CheckRedirect != nil {
		t.Error("the caller's HTTP client was changed")
	}
}

func TestSeenClosedIsExactAboutTheLastLedger(t *testing.T) {
	for name, c := range map[string]struct {
		s      seen
		max    uint32
		closed bool
	}{
		"the next ledger is the last allowed": {seen{latest: 99}, 100, true},
		"one more ledger is still allowed":    {seen{latest: 98}, 100, false},
		"past the end":                        {seen{latest: 500}, 100, true},
		"found is never closed":               {seen{found: true, latest: 500}, 100, false},
		"an RPC that reports no ledger":       {seen{latest: 0}, 1, false},
		"no bound":                            {seen{latest: 500}, 0, false},
	} {
		if got := c.s.closed(c.max); got != c.closed {
			t.Errorf("%s: closed = %v", name, got)
		}
	}
}

func TestANullResultIsNotAnAnswerToGetNetwork(t *testing.T) {
	f := loadFixture(t, "native_ok")
	srv := replay(t, f, map[string]func() answer{"getNetwork": func() answer { return answer{raw: `{"jsonrpc":"2.0","id":1,"result":null}`} }})
	if _, err := New(bg, Config{RPCURL: srv.URL, Passphrase: network.TestNetworkPassphrase}); !errors.Is(err, chain.ErrUnavailable) || errors.Is(err, ErrNotTestnet) {
		t.Errorf("err = %v; a broken endpoint is not a mainnet one", err)
	}
}
