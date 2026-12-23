package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5/stdlib"
)

// 本文件是 PostgreSQL 的驱动兼容层。
//
// 项目里 300+ 处 SQL 全部用 SQLite 的 `?` 占位符书写。直接换驱动要逐条改成
// `$1,$2…`，改动面太大且极易漏。这里包一层 driver，在执行前把 `?` 重写成
// `$N`，业务 SQL 一行都不用动。
//
// 只做占位符重写，不碰其它语法：`INSERT OR IGNORE`、`AUTOINCREMENT` 这类
// 方言差异在 schema / 具体语句里单独处理。

var (
	pgOnce   sync.Once
	pgDriver driver.Driver // 包装后的 pgx 驱动
)

// registerPGDriver 注册（并返回）包装过的 pgx 驱动。
// database/sql 的驱动注册是全局的，用 sync.Once 保证只注册一次。
func registerPGDriver() driver.Driver {
	pgOnce.Do(func() {
		base, err := driverInstance()
		if err != nil {
			// 注册失败时 pgDriver 保持 nil，Open 会返回明确错误
			return
		}
		pgDriver = &rebindDriver{base: base}
		sql.Register("pgxq", pgDriver)
	})
	return pgDriver
}

// driverInstance 取出 pgx 已经注册好的 "pgx" 驱动实例。
func driverInstance() (driver.Driver, error) {
	for _, d := range sql.Drivers() {
		if d == "pgx" {
			// stdlib 在 init 时已 sql.Register("pgx", ...)，这里通过反射拿不到实例，
			// 改用 GetDefaultDriver（stdlib 提供）。
			return stdlib.GetDefaultDriver(), nil
		}
	}
	return stdlib.GetDefaultDriver(), nil
}

// rebindDriver 把 ? 重写成 $N 的驱动包装。
type rebindDriver struct{ base driver.Driver }

func (d *rebindDriver) Open(name string) (driver.Conn, error) {
	c, err := d.base.Open(name)
	if err != nil {
		return nil, err
	}
	return &rebindConn{base: c, noPrepare: pgNeedsNoPrepare(name)}, nil
}

type rebindConn struct {
	base      driver.Conn
	noPrepare bool // pooler 模式（transaction pooling）：不能用 server-side prepared statement
}

// pgNeedsNoPrepare 判断这个 DSN 是否连的是不支持 prepared statement 的 pooler。
// Supabase 6543 是 pgbouncer transaction pooling，pgx 的 Prepare 会发
// `Parse stmt_<hash>`，跨连接复用同名语句会撞 "already exists"（SQLSTATE 42P05）。
func pgNeedsNoPrepare(dsn string) bool {
	low := strings.ToLower(dsn)
	return strings.Contains(low, "pooler.supabase.com") ||
		strings.Contains(dsn, ":6543") ||
		strings.Contains(low, "default_query_exec_mode=simple_protocol")
}

func (c *rebindConn) Prepare(query string) (driver.Stmt, error) {
	q := rebindPlaceholders(query)
	if c.noPrepare {
		return &simpleStmt{conn: c, query: q}, nil
	}
	st, err := c.base.Prepare(q)
	if err != nil {
		return nil, err
	}
	return &rebindStmt{base: st, conn: c, query: q}, nil
}

func (c *rebindConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	q := rebindPlaceholders(query)
	if c.noPrepare {
		return &simpleStmt{conn: c, query: q}, nil
	}
	if pc, ok := c.base.(driver.ConnPrepareContext); ok {
		st, err := pc.PrepareContext(ctx, q)
		if err != nil {
			return nil, err
		}
		return &rebindStmt{base: st, conn: c, query: q}, nil
	}
	return c.Prepare(query)
}

func (c *rebindConn) Close() error { return c.base.Close() }

func (c *rebindConn) Begin() (driver.Tx, error) { return c.base.Begin() }

func (c *rebindConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if b, ok := c.base.(driver.ConnBeginTx); ok {
		return b.BeginTx(ctx, opts)
	}
	return c.base.Begin()
}

func (c *rebindConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if e, ok := c.base.(driver.ExecerContext); ok {
		return e.ExecContext(ctx, rebindPlaceholders(query), args)
	}
	return nil, driver.ErrSkip
}

func (c *rebindConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if q, ok := c.base.(driver.QueryerContext); ok {
		return q.QueryContext(ctx, rebindPlaceholders(query), args)
	}
	return nil, driver.ErrSkip
}

func (c *rebindConn) Ping(ctx context.Context) error {
	if p, ok := c.base.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (c *rebindConn) CheckNamedValue(nv *driver.NamedValue) error {
	if cnv, ok := c.base.(driver.NamedValueChecker); ok {
		return cnv.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

func (c *rebindConn) ResetSession(ctx context.Context) error {
	if r, ok := c.base.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

func (c *rebindConn) IsValid() bool {
	if v, ok := c.base.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

// simpleStmt 是 pooler 模式下的「伪 prepared statement」：
// 不向服务端发 Parse，只记住 SQL，执行时直接走连接的 ExecContext/QueryContext。
type simpleStmt struct {
	conn  *rebindConn
	query string
}

func (s *simpleStmt) Close() error  { return nil }
func (s *simpleStmt) NumInput() int { return -1 }

func (s *simpleStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.conn.ExecContext(context.Background(), s.query, namedValues(args))
}

func (s *simpleStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.conn.QueryContext(context.Background(), s.query, namedValues(args))
}

func (s *simpleStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	return s.conn.ExecContext(ctx, s.query, args)
}

func (s *simpleStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	return s.conn.QueryContext(ctx, s.query, args)
}

// rebindStmt 包一层 Prepare 出来的语句（用于回退路径）。
//
// 注意：pgx 的 stdlib 把 Stmt.Exec / Stmt.Query 留成了
// "Stmt.Exec deprecated and not implemented" —— 它只实现了 Context 版本。
// 所以这里不能用 base.Exec，必须转回连接的 ExecContext / QueryContext。
type rebindStmt struct {
	base  driver.Stmt
	conn  *rebindConn
	query string // 已经 rebind 过的 SQL
}

func (s *rebindStmt) Close() error  { return s.base.Close() }
func (s *rebindStmt) NumInput() int { return s.base.NumInput() }

func namedValues(args []driver.Value) []driver.NamedValue {
	nv := make([]driver.NamedValue, len(args))
	for i, a := range args {
		nv[i] = driver.NamedValue{Ordinal: i + 1, Value: a}
	}
	return nv
}

func (s *rebindStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.conn.ExecContext(context.Background(), s.query, namedValues(args))
}

func (s *rebindStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.conn.QueryContext(context.Background(), s.query, namedValues(args))
}

// ExecContext / QueryContext 实现 driver.StmtExecContext / StmtQueryContext，
// database/sql 会优先走这两个。
func (s *rebindStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	return s.conn.ExecContext(ctx, s.query, args)
}

func (s *rebindStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	return s.conn.QueryContext(ctx, s.query, args)
}

// rebindPlaceholders 把 SQL 里的 ? 依次替换成 $1,$2,…
//
// 跳过：单引号字符串、双引号标识符、-- 行注释、/* */ 块注释。
// 已经写成 $1 的语句原样返回（不会把 $1 里的字符当占位符）。
func rebindPlaceholders(query string) string {
	if !strings.Contains(query, "?") {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)

	n := 0
	inSingle := false
	inDouble := false
	inLine := false
	inBlock := false

	for i := 0; i < len(query); i++ {
		ch := query[i]

		switch {
		case inLine:
			b.WriteByte(ch)
			if ch == '\n' {
				inLine = false
			}
			continue
		case inBlock:
			b.WriteByte(ch)
			if ch == '*' && i+1 < len(query) && query[i+1] == '/' {
				b.WriteByte('/')
				i++
				inBlock = false
			}
			continue
		case inSingle:
			b.WriteByte(ch)
			if ch == '\'' {
				// '' 是转义的单引号
				if i+1 < len(query) && query[i+1] == '\'' {
					b.WriteByte('\'')
					i++
					continue
				}
				inSingle = false
			}
			continue
		case inDouble:
			b.WriteByte(ch)
			if ch == '"' {
				inDouble = false
			}
			continue
		}

		// 不在引号/注释里
		switch ch {
		case '\'':
			inSingle = true
			b.WriteByte(ch)
		case '"':
			inDouble = true
			b.WriteByte(ch)
		case '-':
			if i+1 < len(query) && query[i+1] == '-' {
				inLine = true
				b.WriteString("--")
				i++
				continue
			}
			b.WriteByte(ch)
		case '/':
			if i+1 < len(query) && query[i+1] == '*' {
				inBlock = true
				b.WriteString("/*")
				i++
				continue
			}
			b.WriteByte(ch)
		case '?':
			n++
			b.WriteByte('$')
			b.WriteString(itoa(n))
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
