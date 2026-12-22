package db

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
)

// Executor is what repositories run statements on: the *sql.DB or the current *sql.Tx.
type Executor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type txKey struct{}

// unit is the running transaction with what its commit makes visible in memory.
type unit struct {
	tx     *sql.Tx
	commit []atCommit
}

type atCommit struct {
	mu    sync.Locker
	apply func()
}

// Conn returns the transaction started by Transactor.InTx for ctx, or d when there is none. Repositories call it
// for every statement so a use case can make writes in several bounded contexts atomic without either context
// touching the other's tables (the pool has one connection, so bypassing the tx would also deadlock).
func Conn(ctx context.Context, d *sql.DB) Executor {
	if u, ok := ctx.Value(txKey{}).(*unit); ok {
		return u.tx
	}
	return d
}

// Transactor is the unit of work for application services (implements their TxRunner port).
type Transactor struct{ DB *sql.DB }

// InTx runs fn in one transaction (BEGIN IMMEDIATE via the _txlock DSN option) and commits if fn returns nil.
// A nested call joins the outer transaction.
func (t Transactor) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if _, ok := ctx.Value(txKey{}).(*unit); ok {
		return fn(ctx)
	}
	tx, err := t.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit; releases the only connection if fn panics
	u := &unit{tx: tx}
	if err := fn(context.WithValue(ctx, txKey{}, u)); err != nil {
		return err
	}
	return u.end()
}

// AtCommit makes state kept in memory follow the transaction of ctx, the outermost one: apply runs only once that has
// committed. mu, which guards the state, is taken right before the commit and released after apply: whoever takes a
// transaction first and mu second never sees the one without the other. After a rollback or a failed commit apply is
// dropped, so build the change on a copy and only store it in apply, which must be quick and use neither mu nor the
// database. The caller must not hold mu when the transaction ends, nor may anyone wait for a transaction while holding it.
// Without a transaction in ctx apply runs at once.
func (t Transactor) AtCommit(ctx context.Context, mu sync.Locker, apply func()) {
	u, ok := ctx.Value(txKey{}).(*unit)
	if !ok {
		mu.Lock()
		defer mu.Unlock()
		apply()
		return
	}
	u.commit = append(u.commit, atCommit{mu, apply})
}

// end commits and applies what waited for it.
func (u *unit) end() error {
	held := map[sync.Locker]bool{} // one lock may guard several changes
	for _, c := range u.commit {
		if !held[c.mu] {
			held[c.mu] = true
			c.mu.Lock()
			defer c.mu.Unlock()
		}
	}
	if err := u.tx.Commit(); err != nil {
		return fmt.Errorf("committing transaction: %w", err)
	}
	for _, c := range u.commit {
		c.apply()
	}
	return nil
}
