package lifecycle

import "testing"

func TestValidTransitions(t *testing.T) {
	cases := []struct {
		route    Route
		from, to State
	}{
		{SingleChain, Requested, Authorized},
		{SingleChain, Authorized, Submitted},
		{SingleChain, Submitted, SourceChainConfirmed},
		{SingleChain, SourceChainConfirmed, Verified},
		{CrossChain, SourceChainConfirmed, MessageDelivered},
		{CrossChain, MessageDelivered, DestinationChainSettled},
		{CrossChain, DestinationChainSettled, Verified},
		{CrossChain, SourceChainConfirmed, DestinationChainSettled},
	}
	for _, c := range cases {
		if !CanTransition(c.route, c.from, c.to) {
			t.Errorf("%s: %s -> %s should be allowed", c.route, c.from, c.to)
		}
	}
}

func TestInvalidTransitions(t *testing.T) {
	cases := []struct {
		name     string
		route    Route
		from, to State
	}{
		{"submitted is not settled", SingleChain, Submitted, Verified},
		{"cannot skip authorization", SingleChain, Requested, Submitted},
		{"cannot verify an unconfirmed payment", SingleChain, Authorized, Verified},
		{"single chain has no message step", SingleChain, SourceChainConfirmed, MessageDelivered},
		{"cross chain cannot verify before destination", CrossChain, SourceChainConfirmed, Verified},
		{"cross chain cannot verify from message delivered", CrossChain, MessageDelivered, Verified},
		{"no going backwards", CrossChain, Authorized, Requested},
		{"verified is terminal", SingleChain, Verified, Failed},
		{"failed is terminal", CrossChain, Failed, Authorized},
		{"unknown route allows nothing but failure", Route("NOPE"), Requested, Authorized},
	}
	for _, c := range cases {
		if CanTransition(c.route, c.from, c.to) {
			t.Errorf("%s: %s -> %s on %s must be rejected", c.name, c.from, c.to, c.route)
		}
	}
}

func TestEveryNonTerminalStateCanFail(t *testing.T) {
	for _, r := range []Route{SingleChain, CrossChain} {
		for _, s := range States() {
			got := CanTransition(r, s, Failed)
			if want := !s.IsTerminal(); got != want {
				t.Errorf("%s: %s -> FAILED = %v, want %v", r, s, got, want)
			}
		}
	}
}

// Every path to VERIFIED must pass through SOURCE_CHAIN_CONFIRMED, and on a
// cross-chain route also through DESTINATION_CHAIN_SETTLED.
func TestVerifiedRequiresConfirmationAndSettlement(t *testing.T) {
	for _, r := range []Route{SingleChain, CrossChain} {
		mustPass := []State{SourceChainConfirmed}
		if r == CrossChain {
			mustPass = append(mustPass, DestinationChainSettled)
		}
		for _, required := range mustPass {
			if reachable(r, Requested, Verified, required) {
				t.Errorf("%s: VERIFIED is reachable from REQUESTED without passing %s", r, required)
			}
		}
		if !reachable(r, Requested, Verified, "") {
			t.Errorf("%s: VERIFIED is not reachable at all", r)
		}
	}
}

// reachable reports whether target can be reached from start without visiting avoid.
func reachable(r Route, start, target, avoid State) bool {
	seen := map[State]bool{}
	var walk func(State) bool
	walk = func(s State) bool {
		if s == avoid || seen[s] {
			return false
		}
		if s == target {
			return true
		}
		seen[s] = true
		for _, n := range allowed(r, s) {
			if walk(n) {
				return true
			}
		}
		return false
	}
	return walk(start)
}

func TestTransition(t *testing.T) {
	got, err := Transition(SingleChain, Requested, Authorized)
	if err != nil || got != Authorized {
		t.Fatalf("Transition = %v, %v; want AUTHORIZED, nil", got, err)
	}
	got, err = Transition(SingleChain, Submitted, Verified)
	if err == nil || got != Submitted {
		t.Fatalf("Transition = %v, %v; want unchanged SUBMITTED and an error", got, err)
	}
}

func TestParseState(t *testing.T) {
	for _, s := range States() {
		got, err := ParseState(string(s))
		if err != nil || got != s {
			t.Errorf("ParseState(%q) = %v, %v", s, got, err)
		}
	}
	if _, err := ParseState("settled"); err == nil {
		t.Error(`ParseState("settled") must fail: there is no such state`)
	}
}
