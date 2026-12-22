package db

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func countRows(t *testing.T, ex Executor) int {
	t.Helper()
	var n int
	if err := ex.QueryRowContext(t.Context(), "SELECT count(*) FROM items").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTransactorCommitsAndRollsBack(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	if _, err := d.ExecContext(t.Context(), "CREATE TABLE items(v TEXT)"); err != nil {
		t.Fatal(err)
	}
	tx := Transactor{DB: d}
	insert := func(ctx context.Context) error {
		_, err := Conn(ctx, d).ExecContext(ctx, "INSERT INTO items(v) VALUES ('x')")
		return err
	}

	if err := tx.InTx(t.Context(), insert); err != nil {
		t.Fatalf("InTx: %v", err)
	}
	if got := countRows(t, d); got != 1 {
		t.Fatalf("after commit: %d rows, want 1", got)
	}

	boom := errors.New("boom")
	err := tx.InTx(t.Context(), func(ctx context.Context) error {
		if err := insert(ctx); err != nil {
			return err
		}
		if got := countRows(t, Conn(ctx, d)); got != 2 { // the transaction sees its own write
			t.Errorf("inside tx: %d rows, want 2", got)
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("InTx error = %v, want boom", err)
	}
	if got := countRows(t, d); got != 1 {
		t.Fatalf("after rollback: %d rows, want 1", got)
	}
}

func TestTransactorNestedCallsJoinTheOuterTransaction(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	if _, err := d.ExecContext(t.Context(), "CREATE TABLE items(v TEXT)"); err != nil {
		t.Fatal(err)
	}
	tx := Transactor{DB: d}
	err := tx.InTx(t.Context(), func(ctx context.Context) error {
		// With one connection in the pool, a second BEGIN would deadlock; the nested call must reuse the tx.
		if err := tx.InTx(ctx, func(ctx context.Context) error {
			_, err := Conn(ctx, d).ExecContext(ctx, "INSERT INTO items(v) VALUES ('x')")
			return err
		}); err != nil {
			return err
		}
		return errors.New("roll back everything")
	})
	if err == nil {
		t.Fatal("want error")
	}
	if got := countRows(t, d); got != 0 {
		t.Fatalf("nested write survived the outer rollback: %d rows", got)
	}
}

func TestConnWithoutTransactionUsesTheDB(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	if Conn(t.Context(), d) != Executor(d) {
		t.Fatal("Conn without a transaction must return the DB")
	}
}

// KIN-596: a change in memory follows the outermost commit; its lock is held from before the commit until it is applied.
func TestAtCommitFollowsTheOuterCommit(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	if _, err := d.ExecContext(t.Context(), "CREATE TABLE items(v TEXT)"); err != nil {
		t.Fatal(err)
	}
	tx := Transactor{DB: d}
	for name, c := range map[string]struct {
		end       func(cancel func()) error
		committed bool
	}{
		"committed":     {func(func()) error { return nil }, true},
		"rolled back":   {func(func()) error { return errors.New("boom") }, false},
		"commit failed": {func(cancel func()) error { cancel(); return nil }, false},
	} {
		if _, err := d.ExecContext(t.Context(), "DELETE FROM items"); err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		memory := 0
		ctx, cancel := context.WithCancel(t.Context())
		seen := make(chan [2]int, 1)
		err := tx.InTx(ctx, func(ctx context.Context) error {
			for range 2 { // two changes under one lock
				if err := tx.InTx(ctx, func(ctx context.Context) error {
					tx.AtCommit(ctx, &mu, func() { memory++ })
					_, err := Conn(ctx, d).ExecContext(ctx, "INSERT INTO items(v) VALUES ('x')")
					return err
				}); err != nil {
					return err
				}
			}
			mu.Lock() // free, and nothing is applied yet: the nested calls did not commit
			if memory != 0 {
				t.Errorf("%s: applied before the commit", name)
			}
			mu.Unlock()
			go func() { // the next in line for the only connection
				var got [2]int
				_ = tx.InTx(t.Context(), func(ctx context.Context) error {
					mu.Lock()
					defer mu.Unlock()
					got = [2]int{countRows(t, Conn(ctx, d)), memory}
					return nil
				})
				seen <- got
			}()
			return c.end(cancel)
		})
		cancel()
		if (err == nil) != c.committed {
			t.Fatalf("%s: %v", name, err)
		}
		want := [2]int{}
		if c.committed {
			want = [2]int{2, 2}
		}
		if got := <-seen; got != want {
			t.Errorf("%s: the next transaction sees rows, memory %v, want %v", name, got, want)
		}
		if !mu.TryLock() {
			t.Errorf("%s: the lock is still held", name)
		}
	}
	var mu sync.Mutex
	applied := false
	tx.AtCommit(t.Context(), &mu, func() { applied = true })
	if !applied || !mu.TryLock() {
		t.Error("without a transaction the change is applied at once")
	}
}
