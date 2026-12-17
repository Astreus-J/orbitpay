// Package postgres implements the payment engine's IntentStore on PostgreSQL, over the
// schema in db/migrations (tables core_payment_intents and core_audit_events).
//
// It connects as the API's database role (orbitpay_api), which can insert intents, change
// only their state and updated_at, and append audit events: the store has no way to do more,
// and the database refuses a state change the lifecycle does not allow even if this code
// were wrong. The caller owns the connection pool: its configuration, credentials and TLS
// belong to the composition root, never to this package.
//
// Every change commits together with its audit event, in one transaction. An intent is created
// only together with the idempotency key of its request (CreateWithKey): there is no unkeyed way.
package postgres
