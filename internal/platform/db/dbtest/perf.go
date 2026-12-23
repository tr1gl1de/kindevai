package dbtest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Performance limits that hold on a loaded machine (KIN-253): the number of SQL statements, which is exact, and the
// processor time of the process instead of the time on the wall.

// Counter counts the SQL statements a database ran.
type Counter struct {
	n   atomic.Int64
	mu  sync.Mutex
	log *[]Statement // set while Record runs
}

// Statement is one statement as the repository issued it, with its arguments: what a query plan is asked of.
type Statement struct {
	SQL  string
	Args []any
}

// Record runs fn and returns the statements it ran, in order.
func (c *Counter) Record(fn func()) []Statement {
	var out []Statement
	c.mu.Lock()
	c.log = &out
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.log = nil
		c.mu.Unlock()
	}()
	fn()
	return out
}

func (c *Counter) ran(q string, args []driver.NamedValue) {
	c.n.Add(1)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.log == nil {
		return
	}
	s := Statement{SQL: q}
	for _, a := range args {
		s.Args = append(s.Args, a.Value)
	}
	*c.log = append(*c.log, s)
}

// Count runs fn and returns how many statements it ran.
func (c *Counter) Count(fn func()) int {
	before := c.n.Load()
	fn()
	return int(c.n.Load() - before)
}

// OpenCounted is Open with a count of the statements run on the database.
func OpenCounted(t testing.TB) (*sql.DB, *Counter) {
	t.Helper()
	plain := Open(t) // also sets the file up (WAL)
	path := ""
	if err := plain.QueryRowContext(context.Background(), "SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	q := url.Values{"_pragma": {"foreign_keys(ON)", "busy_timeout(5000)", "synchronous(NORMAL)"}, "_txlock": {"immediate"}}
	c := &Counter{}
	d := sql.OpenDB(connector{driver: plain.Driver(), dsn: "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + q.Encode(), counter: c})
	d.SetMaxOpenConns(1)
	if err := plain.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d, c
}

type connector struct {
	driver  driver.Driver
	dsn     string
	counter *Counter
}

func (c connector) Driver() driver.Driver { return c.driver }

func (c connector) Connect(context.Context) (driver.Conn, error) {
	inner, err := c.driver.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &countedConn{sqliteConn: inner.(sqliteConn), counter: c.counter}, nil
}

// sqliteConn is what database/sql uses of the SQLite driver's connection.
type sqliteConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.SessionResetter
	driver.Validator
}

type countedConn struct {
	sqliteConn
	counter *Counter
}

func (c *countedConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	c.counter.ran(q, args)
	return c.sqliteConn.ExecContext(ctx, q, args)
}

func (c *countedConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	c.counter.ran(q, args)
	return c.sqliteConn.QueryContext(ctx, q, args)
}

// CPUTime runs fn n times and returns the median processor time of a run: other processes on the machine do not count.
// Everything this process does counts, so the test must not be parallel.
func CPUTime(t testing.TB, n int, fn func()) time.Duration {
	t.Helper()
	times := make([]time.Duration, n)
	for i := range times {
		before := cpu(t)
		fn()
		times[i] = cpu(t) - before
	}
	slices.Sort(times)
	return times[n/2]
}

func cpu(t testing.TB) time.Duration {
	t.Helper()
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		t.Fatal(err)
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}
