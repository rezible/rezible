package ent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"entgo.io/ent/dialect/sql"
)

type TxOption func(*TxOptions)

// DatabaseTimestamp returns the database clock's current time. On a transaction's client it is the time the
// transaction started, which stays the same for the whole transaction.
func (c *Client) DatabaseTimestamp(ctx context.Context) (time.Time, error) {
	rows := &sql.Rows{}
	if queryErr := c.driver.Query(ctx, "SELECT now()", []any{}, rows); queryErr != nil {
		return time.Time{}, fmt.Errorf("query database timestamp: %w", queryErr)
	}
	defer rows.Close()
	if !rows.Next() {
		if rowsErr := rows.Err(); rowsErr != nil {
			return time.Time{}, fmt.Errorf("read database timestamp: %w", rowsErr)
		}
		return time.Time{}, errors.New("read database timestamp: no row")
	}
	var now time.Time
	if scanErr := rows.Scan(&now); scanErr != nil {
		return time.Time{}, fmt.Errorf("scan database timestamp: %w", scanErr)
	}
	return now, nil
}

type transactionRunner interface {
	WithTx(context.Context, func(context.Context, *Client) error, ...TxOption) error
}

// WithTxReturning runs fn using db.WithTx and returns its value only when
// WithTx succeeds. On error it returns the zero value of T.
// It preserves entity transaction bindings; it does not unwrap entities.
// When joining an existing transaction, success does not commit that transaction.
func WithTxReturning[T any](
	ctx context.Context,
	db transactionRunner,
	fn func(context.Context, *Client) (T, error),
	opts ...TxOption,
) (T, error) {
	var result T
	txFn := func(txCtx context.Context, tx *Client) error {
		var callbackErr error
		result, callbackErr = fn(txCtx, tx)
		return callbackErr
	}
	if txErr := db.WithTx(ctx, txFn, opts...); txErr != nil {
		var zero T
		return zero, txErr
	}
	return result, nil
}

type TxOptions struct {
	OnCommit   []CommitHook
	OnRollback []RollbackHook
}

func WithCommitHook(h CommitHook) TxOption {
	return func(opts *TxOptions) {
		opts.OnCommit = append(opts.OnCommit, h)
	}
}

func WithAfterCommitFunc(fn func()) TxOption {
	return WithCommitHook(func(next Committer) Committer {
		return CommitFunc(func(ctx context.Context, tx *Tx) error {
			if commitErr := next.Commit(ctx, tx); commitErr != nil {
				return commitErr
			}
			fn()
			return nil
		})
	})
}

func WithRollbackHook(h RollbackHook) TxOption {
	return func(opts *TxOptions) {
		opts.OnRollback = append(opts.OnRollback, h)
	}
}

func WithLockStrength(strength sql.LockStrength) func(*sql.LockOptions) {
	return func(opts *sql.LockOptions) {
		opts.Strength = strength
	}
}

// KeyShareLock makes a ForShare lock FOR KEY SHARE. Use it for a reader that must block a FOR UPDATE of the row,
// such as one that deletes it, without blocking other readers that also update the row's non-key columns.
var KeyShareLock = WithLockStrength(sql.LockKeyShare)

// KeyUpdateLock makes a ForUpdate lock FOR NO KEY UPDATE. Use it to serialize updates of a row's non-key columns
// without blocking KeyShareLock holders.
var KeyUpdateLock = WithLockStrength(sql.LockNoKeyUpdate)
