package mockchain

import (
	"context"
	"fmt"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

// Op names an operation of chain.Client.
type Op string

const (
	OpDescribe Op = "describe"
	OpPrepare  Op = "prepare"
	OpSubmit   Op = "submit"
	OpGet      Op = "get"
	OpFinality Op = "finality"
	OpBalance  Op = "balance"
)

// FaultKind is a way for the network or the path to it to go wrong.
type FaultKind string

const (
	// Delay makes the call take Fault.Delay longer. If the caller's context ends first, the call
	// returns the context's error and nothing was handled.
	Delay FaultKind = "delay"
	// Drop loses the request on the way: the chain never sees it. The caller gets
	// chain.ErrUnavailable; for Submit it gets chain.ErrAmbiguous, because a caller that sent a
	// transaction cannot tell a lost request from a lost answer.
	Drop FaultKind = "drop"
	// LoseResponse lets the chain handle the request and loses the answer. On Submit this is the
	// ambiguous submission: the transaction is on the chain and the caller is told nothing.
	LoseResponse FaultKind = "lose_response"
	// Duplicate delivers the request twice. The chain handles both, which must be harmless: for
	// Submit, the second is the same transaction again.
	Duplicate FaultKind = "duplicate"
	// WrongResult makes the chain answer wrongly, with the Lie function of the operation: a result
	// that says another amount, another payee, success for what failed, final too early.
	WrongResult FaultKind = "wrong_result"
)

// Fault is one misbehaviour, injected for the next calls of one operation.
type Fault struct {
	Kind FaultKind
	// Delay is how long a Delay fault waits.
	Delay time.Duration
	// Times is how many calls the fault applies to: 0 means one, a negative number every call.
	Times int

	// The lies of a WrongResult fault, one per operation that returns something worth lying about.
	LiePrepared func(chain.Prepared) chain.Prepared
	LieTx       func(chain.TxResult) chain.TxResult
	LieFinality func(chain.FinalityResult) chain.FinalityResult
	LieBalance  func(kernel.Money) kernel.Money

	remaining int
}

// Inject queues the fault for the operation. Faults of one operation apply in the order injected,
// each for its Times.
func (c *Chain) Inject(op Op, f Fault) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f.remaining = f.Times
	if f.remaining == 0 {
		f.remaining = 1
	}
	c.faults[op] = append(c.faults[op], &f)
}

// ClearFaults removes every fault that has not been used.
func (c *Chain) ClearFaults() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.faults = map[Op][]*Fault{}
}

// next takes the fault that applies to this call, if any.
func (c *Chain) next(op Op) *Fault {
	c.mu.Lock()
	defer c.mu.Unlock()
	q := c.faults[op]
	if len(q) == 0 {
		return nil
	}
	f := q[0]
	if f.remaining > 0 {
		f.remaining--
		if f.remaining == 0 {
			c.faults[op] = q[1:]
		}
	}
	snapshot := *f
	return &snapshot
}

func (c *Chain) count(op Op) {
	c.mu.Lock()
	c.calls[op]++
	c.mu.Unlock()
}

func (c *Chain) markHandled(op Op) {
	c.mu.Lock()
	c.handled[op]++
	c.mu.Unlock()
}

// run is the path every call takes: context, then the fault, then the chain.
//
// lost is the error a caller gets when the answer does not arrive (nil means ErrUnavailable).
// lie applies the fault's lie to the result and says whether it did.
func run[T any](c *Chain, ctx context.Context, op Op, lost func() error, do func() (T, error), lie func(*Fault, T) (T, bool)) (T, error) {
	var zero T
	c.count(op)
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	f := c.next(op)
	lose := func() error {
		if lost != nil {
			return lost()
		}
		return fmt.Errorf("%w: no answer", chain.ErrUnavailable)
	}
	if f != nil {
		switch f.Kind {
		case Delay:
			if err := c.sleep(ctx, f.Delay); err != nil {
				return zero, err
			}
		case Drop:
			return zero, lose()
		}
	}
	c.markHandled(op)
	v, err := do()
	if f != nil && f.Kind == Duplicate {
		c.markHandled(op)
		_, _ = do()
	}
	if err != nil {
		return zero, err
	}
	if f != nil {
		switch f.Kind {
		case LoseResponse:
			return zero, lose()
		case WrongResult:
			v, _ = lie(f, v)
		}
	}
	return v, nil
}
