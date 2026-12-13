// Package idempotency implements the contract's Idempotency-Key semantics for
// import commits on the schema's idempotency_keys table: the same key with the
// same request replays the stored result, the same key with a different request
// is a conflict, and a failed commit leaves no record so a retry can run
// cleanly. Records expire so keys cannot pin stale results forever.
package idempotency

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

// ErrConflict reports the key was already used with a different request.
var ErrConflict = errors.New("idempotency key reuse with different request")

const (
	maxKeyLen = 200
	ttlMS     = 24 * 60 * 60 * 1000
)

// Digest returns the hex SHA-256 of the raw request body.
func Digest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// Valid reports whether key can be used as an Idempotency-Key value.
func Valid(key string) bool {
	return len(key) >= 1 && len(key) <= maxKeyLen
}

// keys are stored as digests so arbitrary client text never lands in the
// database; scope separates endpoint families sharing one key namespace.
func keyDigest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// Queryer is satisfied by both *sql.Tx and *sql.DB.
type Queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Try consults the store. A nil body means proceed with the operation; a
// non-nil body must be replayed as the successful result. Call Save in the
// same transaction as the state change so a crash cannot leave a
// half-committed result. Expired records are ignored.
func Try(ctx context.Context, q Queryer, scope, key, requestDigest string) (body []byte, conflict bool, err error) {
	var storedHash, storedBody string
	e := q.QueryRowContext(ctx, `SELECT request_hash,response_json FROM idempotency_keys WHERE scope=? AND key=? AND expires_ms>?`, scope, keyDigest(key), time.Now().UTC().UnixMilli()).Scan(&storedHash, &storedBody)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, false, nil
	}
	if e != nil {
		return nil, false, e
	}
	if storedHash != requestDigest {
		return nil, true, nil
	}
	return []byte(storedBody), false, nil
}

// Save records the successful outcome inside the caller's transaction.
func Save(ctx context.Context, tx *sql.Tx, scope, key, requestDigest string, response any) error {
	raw, e := json.Marshal(response)
	if e != nil {
		return e
	}
	if !json.Valid(raw) {
		return errors.New("response is not valid JSON")
	}
	_, e = tx.ExecContext(ctx, `INSERT OR REPLACE INTO idempotency_keys(scope,key,request_hash,response_json,expires_ms) VALUES(?,?,?,?,?)`, scope, keyDigest(key), requestDigest, string(raw), time.Now().UTC().UnixMilli()+ttlMS)
	return e
}
