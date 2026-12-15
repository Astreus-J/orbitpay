// Command docscheck validates the repository documentation.
//
// It checks that every relative Markdown link resolves to a file in the repository, that
// every ADR contains the sections the project requires, and that the ADR index lists every ADR.
//
// Usage: go run ./scripts/docscheck [root]
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	linkRe = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	adrRe  = regexp.MustCompile(`^\d{4}-.+\.md$`)
	// requiredADRSections are the headings every ADR must have (docs/decisions/README.md).
	requiredADRSections = []string{"## Status", "## Context", "## Decision", "## Alternatives considered", "## Consequences"}
	skipDirs            = map[string]bool{".git": true, "node_modules": true, "dist": true}
)

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	problems, err := check(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "docscheck:", err)
		os.Exit(2)
	}
	for _, p := range problems {
		fmt.Println(p)
	}
	if len(problems) > 0 {
		fmt.Printf("docscheck: %d problem(s)\n", len(problems))
		os.Exit(1)
	}
	fmt.Println("docscheck: ok")
}

func check(root string) ([]string, error) {
	var problems []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error { //nolint:gosec // G703: developer tool; root is the repository path given on the command line
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".md") {
			return nil
		}
		b, err := os.ReadFile(path) //nolint:gosec // G304: developer tool reading markdown files found under the repository root
		if err != nil {
			return err
		}
		if len(strings.TrimSpace(string(b))) == 0 {
			rel, _ := filepath.Rel(root, path)
			problems = append(problems, fmt.Sprintf("%s: file is empty", rel))
			return nil
		}
		problems = append(problems, checkLinks(root, path, string(b))...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	problems = append(problems, checkADRs(root)...)
	sort.Strings(problems)
	return problems, nil
}

func checkLinks(root, path, body string) []string {
	var out []string
	inFence := false
	for i, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		for _, m := range linkRe.FindAllStringSubmatch(line, -1) {
			target := m[1]
			if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "/") {
				continue
			}
			if j := strings.IndexAny(target, "#?"); j >= 0 {
				target = target[:j]
			}
			if target == "" {
				continue
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(path), target)); err != nil { //nolint:gosec // G703: existence check of a relative link found in a repository markdown file; nothing is read or written
				rel, _ := filepath.Rel(root, path)
				out = append(out, fmt.Sprintf("%s:%d: broken link %q", rel, i+1, m[1]))
			}
		}
	}
	return out
}

func checkADRs(root string) []string {
	dir := filepath.Join(root, "docs", "decisions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil // no ADR directory: nothing to check
	}
	index, _ := os.ReadFile(filepath.Join(dir, "README.md")) //nolint:gosec // G304: fixed path under the repository root
	var out []string
	for _, e := range entries {
		if !adrRe.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // G304: ADR file listed from the repository's own docs/decisions directory
		if err != nil {
			out = append(out, fmt.Sprintf("docs/decisions/%s: %v", e.Name(), err))
			continue
		}
		for _, h := range requiredADRSections {
			if !hasHeading(string(b), h) {
				out = append(out, fmt.Sprintf("docs/decisions/%s: missing section %q", e.Name(), h))
			}
		}
		if !strings.Contains(string(index), e.Name()) {
			out = append(out, fmt.Sprintf("docs/decisions/README.md: ADR %s is not listed in the index", e.Name()))
		}
	}
	return out
}

func hasHeading(body, heading string) bool {
	for _, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == heading {
			return true
		}
	}
	return false
}
