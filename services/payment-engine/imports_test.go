package paymentengine

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/Astreus-J/orbitpay/"

// The payment engine's non-test code never imports adapters or apps, and reaches other
// modules only through the kernel and its own packages. This repeats what depguard
// enforces, with a message that names the offending import.
func TestEngineDoesNotImportAdaptersOrApps(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files: %v", err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			rest, ours := strings.CutPrefix(path, modulePath)
			if !ours {
				if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") {
					t.Errorf("%s imports third-party %q: this package is standard library plus the module only", name, path)
				}
				continue
			}
			switch {
			case strings.HasPrefix(rest, "adapters"), strings.HasPrefix(rest, "apps"):
				t.Errorf("%s imports %q: services must not depend on adapters or apps", name, path)
			case rest != "services/kernel" && !strings.HasPrefix(rest, "services/payment-engine/"):
				t.Errorf("%s imports %q: only the kernel and the engine's own packages are allowed", name, path)
			}
		}
	}
}
