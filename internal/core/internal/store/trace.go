package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"sync"
	"sync/atomic"

	sqlite "modernc.org/sqlite"
)

// この節は、試験が「ストアから受け取る行の数と問い合わせの数」を数えるための口である。
// 本番の経路は driverName の既定（"sqlite"）のままで、ここへ入らない。

// tracedDriverName は数える版のドライバの名前。
const tracedDriverName = "sqlite-traced"

var (
	driverNameV  atomic.Value // string。既定は "sqlite"
	registerOnce sync.Once
)

// QueryTrace は問い合わせの数と、受け取った行の数。SQL ごとの内訳も持つ。
type QueryTrace struct {
	queries atomic.Int64
	rows    atomic.Int64
	mu      sync.Mutex
	perSQL  map[string]*[2]int64 // [問い合わせ, 行]
}

var activeTrace atomic.Pointer[QueryTrace]

// TraceStats は数えた値。
type TraceStats struct {
	Queries int64
	Rows    int64
	PerSQL  map[string][2]int64
}

// StartTrace は、これ以降に（数える版のドライバで開いた接続が）行う読み取りの問い合わせを数え始める。
func StartTrace() *QueryTrace {
	t := &QueryTrace{perSQL: map[string]*[2]int64{}}
	activeTrace.Store(t)
	return t
}

// StopTrace は数えるのをやめる。
func StopTrace() { activeTrace.Store(nil) }

// Stats は数えた値の写し。
func (t *QueryTrace) Stats() TraceStats {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := TraceStats{Queries: t.queries.Load(), Rows: t.rows.Load(), PerSQL: map[string][2]int64{}}
	for k, v := range t.perSQL {
		out.PerSQL[k] = *v
	}
	return out
}

func (t *QueryTrace) add(q string, rows int64) {
	t.queries.Add(1)
	t.rows.Add(rows)
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.perSQL[q]
	if e == nil {
		e = &[2]int64{}
		t.perSQL[q] = e
	}
	e[0]++
	e[1] += rows
}

// driverName は、ストアを開くときのドライバの名前（既定は "sqlite"）。
func driverName() string {
	if v, ok := driverNameV.Load().(string); ok {
		return v
	}
	return "sqlite"
}

// UseTracedDriver は以後に開くストアを、問い合わせを数えるドライバで開くようにする（試験専用）。
// 返した関数で元の（数えない）ドライバへ戻す。戻した後に開くストアは数えず、取り消しの扱いも本番と同じになる。
func UseTracedDriver() (restore func()) {
	registerOnce.Do(func() { sql.Register(tracedDriverName, &tracedDriver{inner: &sqlite.Driver{}}) })
	driverNameV.Store(tracedDriverName)
	return func() { driverNameV.Store("sqlite") }
}

type tracedDriver struct{ inner driver.Driver }

func (d *tracedDriver) Open(name string) (driver.Conn, error) {
	c, err := d.inner.Open(name)
	if err != nil {
		return nil, err
	}
	return &tracedConn{Conn: c}, nil
}

type tracedConn struct{ driver.Conn }

func (c *tracedConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	qc, ok := c.Conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	r, err := qc.QueryContext(ctx, q, args)
	if err != nil {
		return nil, err
	}
	return wrapRows(q, r), nil
}

func (c *tracedConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	ec, ok := c.Conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	return ec.ExecContext(ctx, q, args)
}

func (c *tracedConn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	var s driver.Stmt
	var err error
	if pc, ok := c.Conn.(driver.ConnPrepareContext); ok {
		s, err = pc.PrepareContext(ctx, q)
	} else {
		s, err = c.Prepare(q)
	}
	if err != nil {
		return nil, err
	}
	return &tracedStmt{Stmt: s, q: q}, nil
}

func (c *tracedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if bc, ok := c.Conn.(driver.ConnBeginTx); ok {
		return bc.BeginTx(ctx, opts)
	}
	return c.Conn.Begin() //nolint:staticcheck // 内側が ConnBeginTx を持たないときの退避
}

func (c *tracedConn) Ping(ctx context.Context) error {
	if p, ok := c.Conn.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

type tracedStmt struct {
	driver.Stmt
	q string
}

func (s *tracedStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	sc, ok := s.Stmt.(driver.StmtQueryContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	r, err := sc.QueryContext(ctx, args)
	if err != nil {
		return nil, err
	}
	return wrapRows(s.q, r), nil
}

func (s *tracedStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	ec, ok := s.Stmt.(driver.StmtExecContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	return ec.ExecContext(ctx, args)
}

func wrapRows(q string, r driver.Rows) driver.Rows {
	t := activeTrace.Load()
	if t == nil {
		return r
	}
	return &tracedRows{Rows: r, q: q, t: t}
}

type tracedRows struct {
	driver.Rows
	q    string
	t    *QueryTrace
	n    int64
	done bool
}

func (r *tracedRows) Next(dest []driver.Value) error {
	err := r.Rows.Next(dest)
	if err == nil {
		r.n++
	}
	return err
}

func (r *tracedRows) Close() error {
	if !r.done {
		r.done = true
		r.t.add(r.q, r.n)
	}
	return r.Rows.Close()
}
