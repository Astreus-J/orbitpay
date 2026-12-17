package signer

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	modulePath = "github.com/Astreus-J/orbitpay/"
	testSigner = modulePath + "services/payment-engine/signer/signertest"
)

// signertestDir is the one directory allowed to hold the test signer's code, relative to the module
// root and with forward slashes. The exemption is anchored to it: a directory of the same name
// elsewhere (adapters/x/signer/signertest) is production code like any other.
const signertestDir = "services/payment-engine/signer/signertest"

// root is the module root, seen from this package.
var root = filepath.Join("..", "..", "..")

// Production code must never import the test signer: a key generated for tests, one import away
// from the real payment path, is a key a payment could end up signed with. depguard enforces this
// in lint; this test enforces it again, over every source file of the module, so a change to the
// lint configuration cannot quietly remove it.
func TestNoProductionCodeImportsTheTestSigner(t *testing.T) {
	checked, inTestSigner, bad := importsOfTheTestSigner(t, root)
	for _, path := range bad {
		t.Errorf("%s imports the test signer: only _test.go files may", path)
	}
	if checked < 20 || inTestSigner == 0 {
		t.Fatalf("the walk found %d source files (%d of the test signer): the root is wrong, so nothing was checked", checked, inTestSigner)
	}
}

// importsOfTheTestSigner walks the module at dir and returns how many non-test source files it
// parsed, how many of them belong to the test signer's own directory, and the ones outside that
// directory that import the test signer.
func importsOfTheTestSigner(t *testing.T, dir string) (checked, inTestSigner int, bad []string) {
	t.Helper()
	fset := token.NewFileSet()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		inside := isInside(filepath.ToSlash(rel), signertestDir)
		checked++
		if inside {
			inTestSigner++
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if (p == testSigner || strings.HasPrefix(p, testSigner+"/")) && !inside {
				bad = append(bad, path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return checked, inTestSigner, bad
}

// The check finds an import from a directory that only shares the name, and lets the real one and
// _test.go files through.
func TestTheBoundaryCheckFindsWhatItLooksFor(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	imp := "package x\n\nimport _ \"" + testSigner + "\"\n"
	write(signertestDir+"/own.go", imp)
	write(signertestDir+"/sub/own.go", imp)
	write("adapters/stellar/signer/signertest/other.go", imp)
	write("apps/api/main.go", imp)
	write("apps/api/main_test.go", imp)
	write("apps/api/sub.go", "package x\n\nimport _ \""+testSigner+"/sub\"\n")
	write("services/x/clean.go", "package x\n")
	checked, inside, bad := importsOfTheTestSigner(t, dir)
	sort.Strings(bad)
	want := []string{
		filepath.Join(dir, "adapters/stellar/signer/signertest/other.go"),
		filepath.Join(dir, "apps/api/main.go"),
		filepath.Join(dir, "apps/api/sub.go"),
	}
	if checked != 6 || inside != 2 || !slices.Equal(bad, want) {
		t.Errorf("checked %d, inside %d, bad %v; want 6, 2, %v", checked, inside, bad, want)
	}
}

func isInside(rel, dir string) bool { return rel == dir || strings.HasPrefix(rel, dir+"/") }

func TestTheExemptionIsAnchoredToTheExactDirectory(t *testing.T) {
	for rel, want := range map[string]bool{
		"services/payment-engine/signer/signertest/signertest.go": true,
		"services/payment-engine/signer/signertest/sub/x.go":      true,
		"adapters/stellar/signer/signertest/x.go":                 false,
		"signer/signertest/x.go":                                  false,
		"services/payment-engine/signer/signertestx/x.go":         false,
		"services/payment-engine/signer/signertest.go":            false,
		"apps/api/services/payment-engine/signer/signertest/x.go": false,
	} {
		if got := isInside(rel, signertestDir); got != want {
			t.Errorf("isInside(%q) = %v; want %v", rel, got, want)
		}
	}
}

// testSignerSources are the non-test source files of the test signer's directory and everything
// below it, parsed with their function bodies.
func testSignerSources(t *testing.T) (map[string]*ast.File, *token.FileSet) {
	t.Helper()
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(signertestDir)), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		files[path] = f
		return err
	})
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files in the test signer: %v", err)
	}
	return files, fset
}

// The test signer reaches nothing that could write a key out: no files, no network, no log. This
// is the list of what it may import; adding to it is a decision to make on purpose. The whole
// subtree is checked, not only the top directory.
func TestTheTestSignerImportsNothingThatCouldWriteAKeyOut(t *testing.T) {
	allowed := map[string]bool{
		"bytes": true, "context": true, "crypto/ed25519": true, "crypto/rand": true, "crypto/sha256": true,
		"encoding/base32": true, "encoding/binary": true, "fmt": true, "io": true, "regexp": true, "strings": true,
		modulePath + "services/kernel":                true,
		modulePath + "services/payment-engine/chain":  true,
		modulePath + "services/payment-engine/signer": true,
	}
	files, _ := testSignerSources(t)
	for name, f := range files {
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if !allowed[p] {
				t.Errorf("%s imports %q, which is not on the list the test signer may use", name, p)
			}
		}
	}
}

// fmt is on the list above because the signer builds error text with it, but fmt can print too, so
// the imports alone do not keep a key out of the output. The test signer must not call any function
// that prints or scans, nor the print builtins; what it may write to is only the fmt.State it is
// given to format itself.
func TestTheTestSignerNeverPrints(t *testing.T) {
	files, fset := testSignerSources(t)
	calls := 0
	for name, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			calls++
			if why := printing(call); why != "" {
				t.Errorf("%s: %s calls %s: the test signer must not print", name, fset.Position(call.Pos()), why)
			}
			return true
		})
	}
	if calls == 0 {
		t.Fatal("no calls found: the walk checked nothing")
	}
}

func printing(call *ast.CallExpr) string {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		if fn.Name == "print" || fn.Name == "println" {
			return fn.Name
		}
	case *ast.SelectorExpr:
		if pkg, ok := fn.X.(*ast.Ident); ok && pkg.Name == "fmt" {
			n := fn.Sel.Name
			if strings.HasPrefix(n, "Print") || strings.HasPrefix(n, "Fprint") || strings.HasPrefix(n, "Scan") || strings.HasPrefix(n, "Fscan") {
				return "fmt." + n
			}
		}
	}
	return ""
}

func TestThePrintingCheckSeesWhatItLooksFor(t *testing.T) {
	for src, want := range map[string]string{
		`fmt.Println(x)`: "fmt.Println", `fmt.Fprintf(w, "%x", k)`: "fmt.Fprintf", `fmt.Printf("")`: "fmt.Printf",
		`println(k)`: "println", `print(k)`: "print", `fmt.Sprintf("%x", k)`: "", `fmt.Errorf("x")`: "", `io.WriteString(f, "x")`: "",
	} {
		e, err := parser.ParseExpr(src)
		if err != nil {
			t.Fatal(err)
		}
		if got := printing(e.(*ast.CallExpr)); got != want {
			t.Errorf("%s: printing = %q; want %q", src, got, want)
		}
	}
}
