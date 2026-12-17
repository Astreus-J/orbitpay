package chain

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/Astreus-J/orbitpay/"

// The port and its test doubles depend on the kernel and each other, never on adapters, apps or
// another module, and on no third-party package: an adapter's SDK stays in the adapter.
func TestChainPackagesImportOnlyTheKernelAndEachOther(t *testing.T) {
	var files []string
	for _, pattern := range []string{"*.go", "mockchain/*.go", "conformance/*.go"} {
		m, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) < 3 {
		t.Fatalf("no source files: %v", files)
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
					t.Errorf("%s imports third-party %q: standard library plus the module only", name, path)
				}
				continue
			}
			if rest != "services/kernel" && !strings.HasPrefix(rest, "services/payment-engine/chain") {
				t.Errorf("%s imports %q: only the kernel and the chain packages are allowed", name, path)
			}
		}
	}
}
