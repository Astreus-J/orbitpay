package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

const goodADR = "# ADR\n## Status\nx\n## Context\nx\n## Decision\nx\n## Alternatives considered\nx\n## Consequences\nx\n"

func TestCheckPasses(t *testing.T) {
	root := t.TempDir()
	write(t, root, "README.md", "[doc](docs/a.md#anchor) [web](https://example.com) [self](#top)\n")
	write(t, root, "docs/a.md", "ok\n")
	write(t, root, "docs/decisions/README.md", "- [0001](0001-x.md)\n")
	write(t, root, "docs/decisions/0001-x.md", goodADR)

	got, err := check(root)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want no problems", got, err)
	}
}

func TestCheckFindsProblems(t *testing.T) {
	root := t.TempDir()
	write(t, root, "README.md", "[gone](docs/missing.md)\n```\n[ignored](nope.md)\n```\n")
	write(t, root, "docs/decisions/README.md", "empty index\n")
	write(t, root, "docs/decisions/0001-x.md", "# ADR\n## Status\nx\n")

	got, err := check(root)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(got, "\n")
	for _, want := range []string{
		`README.md:1: broken link "docs/missing.md"`,
		`missing section "## Context"`,
		`missing section "## Consequences"`,
		`ADR 0001-x.md is not listed`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected problem containing %q in:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "nope.md") {
		t.Errorf("links inside code fences must be ignored:\n%s", joined)
	}
}

func TestCheckFlagsEmptyMarkdown(t *testing.T) {
	root := t.TempDir()
	write(t, root, "docs/empty.md", "  \n")

	got, err := check(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.Contains(got[0], "docs/empty.md: file is empty") {
		t.Fatalf("got %v; want one empty-file problem", got)
	}
}
