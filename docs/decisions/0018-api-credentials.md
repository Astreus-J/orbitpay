# ADR-0018: API credentials and the access module

- **Date:** 2026-12-17
- **Origin:** issue #48 (E02-08), threat T-09 ([threat model](../security/threat-model.md)); every endpoint that follows (E02-07 and the approval, policy and receipt endpoints) depends on it

## Status

Accepted. What would overturn it: a decision to delegate human sign-in to an OIDC provider (this ADR keeps the door open: the `approver` scope only needs *some* way to identify an approver), or a security review that asks for asymmetric credentials (signed tokens) instead of opaque ones.

## Context

[api.md](../architecture/api.md) already fixes the rules: agents authenticate with credentials, only a hash is stored, a credential is shown once and is never accepted in a URL; approvers use a separate scope. This ADR records the mechanism and the places where the rules could still be broken by accident.

The threats it addresses are T-09 (authentication and authorisation flaws) and, through the database role, T-02 (an unauthorised caller executing a payment). Attacks considered:

1. **A copy of the database.** A backup, a read replica or an SQL injection that can read must not yield credentials, and must not let anyone check guesses offline.
2. **A compromised API process.** It can read what its database role can read. It must not be able to give itself an approver credential.
3. **A credential in a URL.** URLs are logged by proxies, browsers and servers, and sent in `Referer`. A credential there is already leaked.
4. **Probing.** Telling a caller "this id exists but the secret is wrong" lets them enumerate ids.
5. **Timing.** Comparing a presented secret with a stored one byte by byte.
6. **Accidental printing.** A credential in a log line, an error message or a JSON document through `%v` or a struct dump.

## Decision

1. **Opaque credentials, not signed tokens.** A credential is `opk_<id>_<secret>`: `opk_` (a fixed marker that secret scanners and log filters can match), the 26 characters of its public id (`crd_<id>`), and 43 characters of unpadded base64url carrying **32 bytes from `crypto/rand`**. 74 characters in all, parsed strictly (one canonical spelling); a malformed value is refused before any hashing or lookup. Opaque credentials can be revoked at once and carry no claims to leak; the cost is one database read per request, which the API already pays.
2. **A keyed hash, not a password hash.** The database stores `HMAC-SHA256(key, "orbitpay.credential.v1\n" + credential id + "\n" + secret)` in hex. The secret already has 256 bits of entropy, so a slow hash adds nothing; what matters is that a stolen table cannot be tested against guesses *at all*, and that is what the key (the **credential key**, outside the database) gives. Binding the credential id means a row cannot be moved under another id. Rotating the key invalidates every credential: they are reissued. That is a deliberate limitation, written here so nobody finds it in an incident.
3. **Constant time, and the same answer for every wrong credential.** The stored hash is compared with `hmac.Equal`. A malformed, an unknown and a wrong credential give one error (`ErrInvalidCredential`, HTTP 401 `invalid-credential`); the hash is computed before the lookup, so an unknown id costs the same work as a known one. "Revoked" is told only to a caller that proved it knows the secret. A failing store is **not** a 401: it is a 503, so an outage never looks like "your credential is wrong".
4. **Header only.** `Authorization: Bearer <credential>`: one header, scheme `Bearer`, nothing else (no `Basic`, no cookie, no `X-Api-Key`, no query). A request whose URL contains a credential id (`opk_` and 26 base32 characters and `_`, in the path or the query, under up to 8 layers of percent-encoding; the bare four characters `opk_` are not enough, base64url text can contain them), or a query parameter that other APIs use for credentials (`access_token`, `api_key`, ...), is refused with 400 `credential-in-url` **before routing**, even if its header is also right, because the credential has already been exposed and the caller must treat it as such. The access log writes the path only, with anything that looks like a credential redacted (a path that hides the marker under further encoding is withheld whole), and a request id that looks like one is replaced. Nothing in a response body repeats any part of a credential.
5. **Two scopes, one per credential.** `agent` (subject `agt_...`, acts for one agent) and `approver` (subject `apv_...`, decides approvals, EPIC-06). A credential has exactly one scope, so an agent credential cannot approve its own `REVIEW`; a wrong scope is 403 `insufficient-scope`. The database enforces that the subject is of the kind the scope names. The `Principal` an endpoint receives has no exported fields and can only come from a successful check.
6. **The API process can only read credentials.** `orbitpay_api` has `SELECT` on `access_credentials` and nothing else. Issuing and revoking is done by the operator tool `apps/credctl`, connected as the database owner, run where an operator runs and not where the API runs. A trigger allows exactly one change to a row, for every role: `revoked_at` from null to a time. The hash, scope and subject never change; nothing is deleted or truncated. So a compromised API cannot mint an approver credential, and the owner cannot silently swap a hash.
7. **A credential never prints itself.** `Token`, `Pepper` and `VerifierHash` print `[redacted]` under every `fmt` verb and in `slog`; a `Token` refuses to marshal to JSON or text. `Reveal()` is called in one place: `credctl issue`, which writes the credential alone to standard output (all metadata goes to standard error), once.
8. **A new module, `services/access`.** Credentials are not part of the payment lifecycle, and the approval flow, the agents registry and rate limiting will grow beside them. The module imports only the standard library and the kernel (tested), defines the `Reader` and `Writer` ports, and its table prefix is `access_`. `adapters/postgres` implements both ports ([ADR-0017](0017-postgresql-driver-and-store-placement.md)); `apps/api` wires the reader, `apps/credctl` the writer. The kernel gains the ID prefixes `crd` and `apv`.

## Alternatives considered

- **JWT or another signed token.** No database read, but revocation needs a list anyway, claims can leak, and a verification key in the API process is one more secret that can mint credentials if it is a signing key. Rejected for this stage.
- **Argon2id or bcrypt of the secret.** Right for human passwords; for a 256-bit random secret it only adds latency per request, and it still allows offline guessing of the (small) space of weak credentials a human might choose. Not applicable: users never choose these.
- **A plain `SHA-256` of the credential.** Safe against guessing for 256-bit secrets, but a stolen table then verifies any credential candidate (a leaked log line, a pasted value) offline. The key removes that for the price of one HMAC.
- **The API creating credentials** (a `POST /v1/credentials`). Simpler to use, but the API process would then be able to mint an approver credential, which is exactly the escalation T-09 names. Bootstrapping and self-service issuing for agents is a later issue and can sit behind an approver credential.
- **Credentials in the query for convenience** (`?access_token=`). Refused outright, see decision 4.

## Consequences

- Required configuration: `ORBITPAY_CREDENTIAL_SECRET` (or `ORBITPAY_CREDENTIAL_SECRET_FILE`, preferred), 64 or more hex characters (`openssl rand -hex 32`), read by `credctl` and by the API. The API serves the payment endpoints only when it has both this key and its database password, and refuses to start with only one of them (E02-07); with neither it serves `/healthz` and `/v1/meta` and says so in its log. See [environment-configuration.md](../development/environment-configuration.md).
- The key and the database are two secrets that must not be stored together: a backup of one is harmless without the other.
- **Not done here, and the docs say so:** writing credential use to the audit log; per-credential rate limiting (Redis); ownership checks on resources other than payment intents (for those, the engine's `GetIntent` answers another agent's intent exactly like an unknown one); a bootstrap and rotation procedure for the credential key; expiry of credentials; any endpoint that issues credentials; an OIDC option for approvers.
- Not verified: TLS (`verify-full`) from `credctl` to a real server, PostgreSQL versions other than 17, and the behaviour of `Authorization` handling behind a proxy that rewrites or drops headers.
