// Command credctl is the operator tool for API credentials: it issues them and revokes them.
//
// It is a separate program from the API on purpose. The API process connects to the database with
// a role that can only read credentials, so a compromised API cannot mint itself an approver
// credential; this tool connects as the database owner and runs where an operator does, not where
// the API does.
//
//	credctl issue --scope agent [--subject agt_...]     prints the new credential on stdout, once
//	credctl issue --scope approver [--subject apv_...]
//	credctl revoke crd_...
//
// The credential is the only thing written to stdout; ids and notes go to stderr, so
// `credctl issue ... > file` and `$(credctl issue ...)` capture exactly the credential. It is
// shown once: only a keyed hash of it is stored, and nothing can show it again.
//
// Configuration comes from the environment, never from flags (flags show up in process lists):
//
//	ORBITPAY_CREDENTIAL_SECRET or ORBITPAY_CREDENTIAL_SECRET_FILE   the hashing key, 64+ hex characters
//	ORBITPAY_DB_PASSWORD, ORBITPAY_DB_HOST, _PORT, _USER, _NAME, _SSLMODE   as scripts/migrate.sh
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Astreus-J/orbitpay/services/access"
	"github.com/Astreus-J/orbitpay/services/kernel"
)

// opener connects to the credential store and returns the way back out of it.
type opener func(ctx context.Context, getenv func(string) string) (access.Writer, func(), error)

// deps is what run needs from its surroundings, so tests can replace all of it.
type deps struct {
	getenv   func(string) string
	readFile func(string) ([]byte, error)
	open     opener
	clock    kernel.Clock
	ids      kernel.IDGenerator
}

func productionDeps() deps {
	return deps{getenv: os.Getenv, readFile: os.ReadFile, open: openPostgres, clock: kernel.SystemClock{}, ids: kernel.RandomIDs{}}
}

const usage = `usage:
  credctl issue --scope agent|approver [--subject <id>]
  credctl revoke <credential id>
`

// run is main without the process: it returns the exit code.
func run(ctx context.Context, args []string, d deps, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "issue":
		err = issue(ctx, args[1:], d, stdout, stderr)
	case "revoke":
		err = revoke(ctx, args[1:], d, stderr)
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "credctl: unknown command %q\n%s", sanitize(args[0]), usage)
		return 2
	}
	if err != nil {
		var u usageError
		if errors.As(err, &u) {
			fmt.Fprintf(stderr, "credctl: %v\n%s", err, usage)
			return 2
		}
		fmt.Fprintf(stderr, "credctl: %v\n", err)
		return 1
	}
	return 0
}

type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

// sanitize keeps a value that may be a credential out of a message: anything that looks like one
// is replaced, and the rest is cut short.
func sanitize(s string) string {
	if strings.Contains(strings.ToLower(s), "opk_") {
		return "[a credential]"
	}
	if len(s) > 40 {
		s = s[:40] + "..."
	}
	return s
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func issue(ctx context.Context, args []string, d deps, stdout, stderr io.Writer) error {
	fs := newFlagSet("issue")
	scopeFlag := fs.String("scope", "", "agent or approver")
	subjectFlag := fs.String("subject", "", "the agent or approver id; generated when omitted")
	if err := fs.Parse(args); err != nil {
		return usageError{"bad arguments to issue"}
	}
	if fs.NArg() != 0 {
		return usageError{"issue takes no positional arguments"}
	}
	scope, err := access.ParseScope(*scopeFlag)
	if err != nil {
		return usageError{"--scope must be agent or approver"}
	}
	prefix := kernel.PrefixAgent
	if scope == access.ScopeApprover {
		prefix = kernel.PrefixApprover
	}
	var subject kernel.ID
	generated := *subjectFlag == ""
	if generated {
		if subject, err = d.ids.NewID(prefix); err != nil {
			return fmt.Errorf("generating the subject id: %w", err)
		}
	} else if subject, err = kernel.ParseID(prefix, *subjectFlag); err != nil {
		return usageError{fmt.Sprintf("--subject must be a %s_... id", prefix)}
	}

	pepper, err := loadPepper(d)
	if err != nil {
		return err
	}
	store, closeStore, err := d.open(ctx, d.getenv)
	if err != nil {
		return fmt.Errorf("connecting to the database: %w", err)
	}
	defer closeStore()
	issuer, err := access.NewIssuer(store, pepper, d.clock, d.ids, nil)
	if err != nil {
		return err
	}
	got, err := issuer.Issue(ctx, scope, subject)
	if err != nil {
		return err
	}
	// Metadata first, on stderr; the credential last, alone on stdout.
	fmt.Fprintf(stderr, "credential id: %s\nscope:         %s\nsubject:       %s", got.Credential.ID, scope, subject)
	if generated {
		fmt.Fprint(stderr, " (generated)")
	}
	fmt.Fprintln(stderr, "\nThe credential is printed once and cannot be shown again. Send it in the Authorization header, never in a URL.")
	if _, err := fmt.Fprintln(stdout, got.Token.Reveal()); err != nil {
		return fmt.Errorf("the credential %s was created but could not be written: revoke it and issue another: %w", got.Credential.ID, err)
	}
	return nil
}

func revoke(ctx context.Context, args []string, d deps, stderr io.Writer) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return usageError{"revoke takes one credential id"}
	}
	id, err := kernel.ParseID(kernel.PrefixCredential, args[0])
	if err != nil {
		// A person may paste the whole credential here: never repeat the argument.
		return usageError{"revoke takes a credential id (crd_...), not the credential itself"}
	}
	pepper, err := loadPepper(d)
	if err != nil {
		return err
	}
	store, closeStore, err := d.open(ctx, d.getenv)
	if err != nil {
		return fmt.Errorf("connecting to the database: %w", err)
	}
	defer closeStore()
	issuer, err := access.NewIssuer(store, pepper, d.clock, d.ids, nil)
	if err != nil {
		return err
	}
	switch err := issuer.Revoke(ctx, id); {
	case errors.Is(err, access.ErrCredentialRevoked):
		fmt.Fprintf(stderr, "%s was already revoked; nothing changed\n", id)
		return nil
	case err != nil:
		return err
	}
	fmt.Fprintf(stderr, "revoked %s\n", id)
	return nil
}

// loadPepper reads the hashing key from ORBITPAY_CREDENTIAL_SECRET_FILE (preferred) or
// ORBITPAY_CREDENTIAL_SECRET. Setting both is refused, so the key in use is never a guess.
func loadPepper(d deps) (access.Pepper, error) {
	inline, file := d.getenv("ORBITPAY_CREDENTIAL_SECRET"), d.getenv("ORBITPAY_CREDENTIAL_SECRET_FILE")
	switch {
	case inline != "" && file != "":
		return access.Pepper{}, errors.New("set ORBITPAY_CREDENTIAL_SECRET or ORBITPAY_CREDENTIAL_SECRET_FILE, not both")
	case file != "":
		b, err := d.readFile(file)
		if err != nil {
			return access.Pepper{}, fmt.Errorf("reading ORBITPAY_CREDENTIAL_SECRET_FILE: %w", err)
		}
		inline = string(b)
	case inline == "":
		return access.Pepper{}, errors.New("set ORBITPAY_CREDENTIAL_SECRET_FILE (or ORBITPAY_CREDENTIAL_SECRET): the key credentials are hashed with")
	}
	p, err := access.ParsePepper(inline)
	if err != nil {
		return access.Pepper{}, fmt.Errorf("the credential key is not usable: %w", err)
	}
	return p, nil
}
