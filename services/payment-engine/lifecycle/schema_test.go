package lifecycle

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The database repeats the lifecycle as a second line of defence (the trigger and the check
// constraints of db/migrations/00002_core_payment_intents.up.sql). These tests fail when the
// two drift apart, so a state or a transition cannot be added to one and forgotten in the other.
// If a later migration redefines the trigger, point the test at the migration that now owns it.

const intentsMigration = "../../../db/migrations/00002_core_payment_intents.up.sql"

func readMigration(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // the repository's own migration files, fixed paths in this test
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(b)
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func sameSet(a, b []string) bool {
	a, b = sortedStrings(a), sortedStrings(b)
	return strings.Join(a, ",") == strings.Join(b, ",")
}

func TestSQLTransitionsMatchTheLifecycleTable(t *testing.T) {
	sql := readMigration(t, intentsMigration)

	var inSQL []string
	for _, m := range regexp.MustCompile(`\('(SINGLE_CHAIN|CROSS_CHAIN)', '([A-Z_]+)', '([A-Z_]+)'\)`).FindAllStringSubmatch(sql, -1) {
		inSQL = append(inSQL, m[1]+":"+m[2]+":"+m[3])
	}
	if len(inSQL) == 0 {
		t.Fatal("found no (route, from, to) rows in the migration: did its format change?")
	}

	// FAILED is handled in the trigger's code, not in the list, as in allowed().
	var inGo []string
	for _, r := range []Route{SingleChain, CrossChain} {
		for _, from := range States() {
			for _, to := range States() {
				if to != Failed && CanTransition(r, from, to) {
					inGo = append(inGo, string(r)+":"+string(from)+":"+string(to))
				}
			}
		}
	}
	if !sameSet(inSQL, inGo) {
		t.Errorf("the SQL transitions differ from the lifecycle table\n sql: %v\n  go: %v", sortedStrings(inSQL), sortedStrings(inGo))
	}
}

func quotedList(t *testing.T, sql, after string) []string {
	t.Helper()
	i := strings.Index(sql, after)
	if i < 0 {
		t.Fatalf("%q not found in the migration", after)
	}
	rest := sql[i+len(after):]
	end := strings.Index(rest, "))")
	if end < 0 {
		t.Fatalf("no end of list after %q", after)
	}
	var out []string
	for _, m := range regexp.MustCompile(`'([A-Za-z_]+)'`).FindAllStringSubmatch(rest[:end], -1) {
		out = append(out, m[1])
	}
	return out
}

func TestSQLStateListsMatchTheStates(t *testing.T) {
	var want []string
	for _, s := range States() {
		want = append(want, string(s))
	}

	intents := readMigration(t, intentsMigration)
	if got := quotedList(t, intents, "core_payment_intents_state_valid CHECK (state IN ("); !sameSet(got, want) {
		t.Errorf("intents state check = %v, want %v", sortedStrings(got), sortedStrings(want))
	}
	if got := quotedList(t, intents, "core_payment_intents_route_valid CHECK (route_kind IN ("); !sameSet(got, []string{string(SingleChain), string(CrossChain)}) {
		t.Errorf("intents route check = %v", got)
	}

	audit := readMigration(t, "../../../db/migrations/00004_core_audit_events.up.sql")
	for _, c := range []string{"core_audit_events_from_state_valid CHECK (from_state IS NULL OR from_state IN (", "core_audit_events_to_state_valid CHECK (to_state IS NULL OR to_state IN ("} {
		if got := quotedList(t, audit, c); !sameSet(got, want) {
			t.Errorf("%s = %v, want %v", c, sortedStrings(got), sortedStrings(want))
		}
	}
}
