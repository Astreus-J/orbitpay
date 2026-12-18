package stellar

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// OrbitPay never holds, receives or generates a key, so nothing in this package may be able to: it
// does not import the SDK's key package (keypair), signs nothing (no call named Sign...), and
// reaches only what it lists below. A change to the list is a decision to make on purpose.
func TestTheAdapterCannotHoldOrUseAKey(t *testing.T) {
	allowed := map[string]bool{
		"bytes": true, "context": true, "crypto/ed25519": true, "crypto/sha256": true, "encoding/base64": true, "encoding/hex": true, "encoding/json": true, "errors": true, "fmt": true, "io": true, "math": true, "math/rand/v2": true, "net": true, "net/http": true, "net/url": true, "strings": true, "time": true,
		"github.com/stellar/go-stellar-sdk/network":                   true,
		"github.com/stellar/go-stellar-sdk/protocols/rpc":             true,
		"github.com/stellar/go-stellar-sdk/strkey":                    true,
		"github.com/stellar/go-stellar-sdk/txnbuild":                  true,
		"github.com/stellar/go-stellar-sdk/xdr":                       true,
		"github.com/Astreus-J/orbitpay/services/kernel":               true,
		"github.com/Astreus-J/orbitpay/services/payment-engine/chain": true,
	}
	port := map[string]bool{"SigningRequirement": true, "SignTransaction": true, "SignAuthEntry": true, "Signature": true, "Signatures": true, "Signed": true, "SignatureHint": true, "SignatureSize": true}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name) //nolint:gosec // a source file of this package, from the glob above
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if !allowed[p] {
				t.Errorf("%s imports %q, which is not on the list this package may use", name, p)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			// What the port calls a signing requirement or kind is data, not an act of signing.
			if sel, ok := n.(*ast.SelectorExpr); ok && strings.HasPrefix(sel.Sel.Name, "Sign") && !port[sel.Sel.Name] {
				t.Errorf("%s: %s uses %s: the adapter must not sign", name, fset.Position(sel.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
	if checked < 4 {
		t.Fatalf("only %d source files were checked", checked)
	}
}
