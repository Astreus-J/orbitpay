package signer

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	modulePath = "github.com/Astreus-J/orbitpay/"
	testSigner = modulePath + "services/payment-engine/signer/signertest"
)

// Production code must never import the test signer: a key generated for tests, one import away
// from the real payment path, is a key a payment could end up signed with. depguard enforces this
// in lint; this test enforces it again, over every source file of the module, so a change to the
// lint configuration cannot quietly remove it.
func TestNoProductionCodeImportsTheTestSigner(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	fset := token.NewFileSet()
	checked, withSigner := 0, 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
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
		checked++
		inside := strings.Contains(filepath.ToSlash(path), "/signer/signertest/")
		if inside {
			withSigner++
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if (p == testSigner || strings.HasPrefix(p, testSigner+"/")) && !inside {
				t.Errorf("%s imports the test signer: only _test.go files may", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 20 || withSigner == 0 {
		t.Fatalf("the walk found %d source files (%d of the test signer): the root is wrong, so nothing was checked", checked, withSigner)
	}
}

// The test signer reaches nothing that could write a key out: no files, no network, no log. This
// is the list of what it may import; adding to it is a decision to make on purpose.
func TestTheTestSignerImportsNothingThatCouldWriteAKeyOut(t *testing.T) {
	allowed := map[string]bool{
		"bytes": true, "context": true, "crypto/ed25519": true, "crypto/rand": true, "crypto/sha256": true,
		"encoding/base32": true, "encoding/binary": true, "fmt": true, "io": true,
		modulePath + "services/kernel":                true,
		modulePath + "services/payment-engine/chain":  true,
		modulePath + "services/payment-engine/signer": true,
	}
	files, err := filepath.Glob(filepath.Join("signertest", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files: %v", err)
	}
	fset := token.NewFileSet()
	seen := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		seen++
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if !allowed[p] {
				t.Errorf("%s imports %q, which is not on the list the test signer may use", name, p)
			}
		}
	}
	if seen == 0 {
		t.Fatal("no non-test source files in signertest")
	}
}
