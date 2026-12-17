package stellar

import (
	"errors"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/strkey"
)

func TestCanonicalAddressAcceptsAnAccountAndReturnsItUnchanged(t *testing.T) {
	for i := 0; i < 20; i++ {
		addr := keypair.MustRandom().Address()
		got, err := CanonicalAddress(addr)
		if err != nil || got != addr {
			t.Errorf("%s: %q, %v", addr, got, err)
		}
	}
}

func TestCanonicalAddressRefusesWhatIsNotAnAccount(t *testing.T) {
	good := keypair.MustRandom().Address()
	flip := func(s string, i int, c byte) string { return s[:i] + string(c) + s[i+1:] }
	seed := keypair.MustRandom().Seed()
	contract, err := strkey.Encode(strkey.VersionByteContract, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	var muxed strkey.MuxedAccount
	if err := muxed.SetAccountID(good); err != nil {
		t.Fatal(err)
	}
	muxed.SetID(7)
	muxedAddr, err := muxed.Address()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := strkey.Encode(strkey.VersionByteHashX, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	shortKey, err := strkey.Encode(strkey.VersionByteAccountID, make([]byte, 31))
	if err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]string{
		"empty":                    "",
		"a space":                  " ",
		"too short":                good[:55],
		"too long":                 good + "A",
		"leading space":            " " + good[:55],
		"trailing space":           good[:55] + " ",
		"trailing newline":         good[:55] + "\n",
		"lower case":               strings.ToLower(good),
		"mixed case":               good[:30] + strings.ToLower(good[30:]),
		"a digit out of range":     flip(good, 10, '1'),
		"a symbol":                 flip(good, 10, '-'),
		"a changed character":      flip(good, 20, map[bool]byte{true: 'B', false: 'A'}[good[20] == 'A']),
		"a wrong checksum":         flip(good, 55, map[bool]byte{true: 'B', false: 'A'}[good[55] == 'A']),
		"a secret seed":            seed,
		"a contract":               contract,
		"a muxed account":          muxedAddr,
		"a hash-x signer":          hash,
		"a 31-byte key":            shortKey,
		"the null account":         "GAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAWHF",
		"an EVM address":           "0x71C7656EC7ab88b098defB751B7401B5f6d8976F",
		"unicode look-alike":       strings.Replace(good, good[1:2], "А", 1),
		"a NUL byte":               good[:55] + "\x00",
		"a long string":            strings.Repeat("G", 5000),
		"an account with a prefix": "stellar:" + good,
	} {
		got, err := CanonicalAddress(in)
		if err == nil || !errors.Is(err, ErrInvalidAddress) || got != "" {
			t.Errorf("%s: got %q, %v; want ErrInvalidAddress and nothing", name, got, err)
			continue
		}
		if mid := len(in) / 2; len(in) >= 16 && strings.Contains(err.Error(), in[mid:mid+8]) {
			t.Errorf("%s: the error repeats the input: %v", name, err)
		}
	}
}

func TestACanonicalAddressErrorNeverRepeatsASecretSeed(t *testing.T) {
	seed := keypair.MustRandom().Seed()
	_, err := CanonicalAddress(seed)
	if err == nil || strings.Contains(err.Error(), seed) || strings.Contains(err.Error(), seed[:10]) {
		t.Errorf("err = %v", err)
	}
}
