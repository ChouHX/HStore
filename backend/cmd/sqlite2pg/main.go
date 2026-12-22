// sqlite2pg 把 SQLite 里的业务数据整库搬到 PostgreSQL。
//
// 用法：
//
//	sqlite2pg -sqlite /path/to/faka.db -pg 'postgres://...'
//
// 流程：
//  1. 连 PG（会先建表 + migrate + seed，和线上启动一致）
//  2. 清空 PG 里全部业务表
//  3. 逐表把 SQLite 的行灌进去（批量 multi-row INSERT）
//  4. 把自增序列 setval 到 MAX(id)，避免后续插入撞主键
//
// 幂等：全部 INSERT 带 ON CONFLICT DO NOTHING；重跑前会先 TRUNCATE，
// 所以重复执行等价于「以 SQLite 为准重新覆盖」。
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"

	"hstore/backend/internal/db"
)

// 与 schema 里的建表顺序一致（无外键约束，仅保持稳定顺序）。
var tables = []string{
	"categories", "products", "orders", "order_notifications", "cards",
	"users", "ledger", "audit_logs", "pricing_rules", "product_tier_discounts",
	"levels", "redeem_batches", "redeem_codes", "redeem_failures", "self_stock",
	"bybit_pool", "crypto_orders", "alipay_orders", "alipay_amount_slots",
	"alipay_ledger_entries", "alipay_scan_state", "guest_purchases",
	"announcements", "sync_meta", "email_codes", "image_cache",
}

func main() {
	sqlitePath := flag.String("sqlite", "", "SQLite 数据库文件路径")
	pgDSN := flag.String("pg", os.Getenv("FAKA_PG_DSN"), "PostgreSQL DSN")
	batchSize := flag.Int("batch", 500, "每批插入行数")
	flag.Parse()

	if *sqlitePath == "" || *pgDSN == "" {
		fmt.Println("用法: sqlite2pg -sqlite /path/to/faka.db -pg 'postgres://...'")
		os.Exit(2)
	}

	// 先让 db 包把 PG 的 schema 建好（createTables + migrate + seed）
	if err := os.Setenv("FAKA_PG_DSN", *pgDSN); err != nil {
		fatal(err)
	}
	if _, err := db.Open(); err != nil {
		fatal(fmt.Errorf("初始化 PostgreSQL 失败: %w", err))
	}
	pg := db.Must()

	sq, err := sql.Open("sqlite", "file:"+*sqlitePath+"?_pragma=busy_timeout(10000)&_pragma=query_only(1)")
	if err != nil {
		fatal(err)
	}
	defer sq.Close()
	if err := sq.Ping(); err != nil {
		fatal(fmt.Errorf("打开 SQLite 失败: %w", err))
	}

	// 清空 PG 里的业务表（保留 schema）。用一条 TRUNCATE 一起做，避免逐表事务开销。
	quoted := make([]string, len(tables))
	for i, t := range tables {
		quoted[i] = quoteIdent(t)
	}
	if _, err := pg.Exec("TRUNCATE TABLE " + strings.Join(quoted, ", ")); err != nil {
		fatal(fmt.Errorf("清空 PG 表失败: %w", err))
	}

	totalRows := 0
	for _, table := range tables {
		n, err := copyTable(sq, pg, table, *batchSize)
		if err != nil {
			fatal(fmt.Errorf("迁移 %s 失败: %w", table, err))
		}
		totalRows += n
		fmt.Printf("%-24s %8d 行\n", table, n)
	}

	if err := resetSequences(pg); err != nil {
		fatal(fmt.Errorf("重置自增序列失败: %w", err))
	}
	fmt.Printf("完成：共 %d 行，自增序列已对齐\n", totalRows)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "错误:", err)
	os.Exit(1)
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// copyTable 把单表从 SQLite 复制到 PG，返回复制的行数。
func copyTable(sq *sql.DB, pg *sql.DB, table string, batchSize int) (int, error) {
	sqCols, err := sqliteColumns(sq, table)
	if err != nil {
		return 0, err
	}
	pgCols, err := pgColumns(pg, table)
	if err != nil {
		return 0, err
	}
	// 取交集：两边都有的列才搬（旧库可能缺新增列）
	set := map[string]bool{}
	for _, c := range pgCols {
		set[c] = true
	}
	var cols []string
	for _, c := range sqCols {
		if set[c] {
			cols = append(cols, c)
		}
	}
	if len(cols) == 0 {
		return 0, nil
	}

	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = quoteIdent(c)
	}
	sel := "SELECT " + strings.Join(quoted, ",") + " FROM " + quoteIdent(table)
	rows, err := sq.Query(sel)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	tx, err := pg.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	n := 0
	batch := make([][]any, 0, batchSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		var sb strings.Builder
		sb.WriteString("INSERT INTO " + quoteIdent(table) + " (" + strings.Join(quoted, ",") + ") VALUES ")
		args := make([]any, 0, len(batch)*len(cols))
		for i, row := range batch {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('(')
			for j, v := range row {
				if j > 0 {
					sb.WriteByte(',')
				}
				args = append(args, v)
				sb.WriteByte('$')
				sb.WriteString(strconv.Itoa(len(args)))
			}
			sb.WriteByte(')')
		}
		sb.WriteString(" ON CONFLICT DO NOTHING")
		if _, err := tx.Exec(sb.String(), args...); err != nil {
			return err
		}
		n += len(batch)
		batch = batch[:0]
		return nil
	}

	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return n, err
		}
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				vals[i] = string(b)
			}
		}
		batch = append(batch, vals)
		if len(batch) >= batchSize {
			if err := flush(); err != nil {
				return n, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return n, err
	}
	if err := flush(); err != nil {
		return n, err
	}
	if err := tx.Commit(); err != nil {
		return n, err
	}
	return n, nil
}

func sqliteColumns(sq *sql.DB, table string) ([]string, error) {
	rows, err := sq.Query("PRAGMA table_info(" + quoteIdent(table) + ")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols = append(cols, name)
	}
	return cols, rows.Err()
}

func pgColumns(pg *sql.DB, table string) ([]string, error) {
	rows, err := pg.Query(`SELECT column_name FROM information_schema.columns
		WHERE table_schema='public' AND table_name=$1 ORDER BY ordinal_position`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}

// resetSequences 把所有 BIGSERIAL 序列对齐到当前 MAX(id)。
func resetSequences(pg *sql.DB) error {
	rows, err := pg.Query(`SELECT table_name, column_name FROM information_schema.columns
		WHERE table_schema='public' AND column_default LIKE 'nextval%'`)
	if err != nil {
		return err
	}
	type pair struct{ table, col string }
	var pairs []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.table, &p.col); err != nil {
			rows.Close()
			return err
		}
		pairs = append(pairs, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range pairs {
		q := fmt.Sprintf(`SELECT setval(pg_get_serial_sequence('%s','%s'),
			COALESCE(MAX(%s), 1), MAX(%s) IS NOT NULL) FROM %s`,
			p.table, p.col, quoteIdent(p.col), quoteIdent(p.col), quoteIdent(p.table))
		if _, err := pg.Exec(q); err != nil {
			return fmt.Errorf("%s.%s: %w", p.table, p.col, err)
		}
	}
	return nil
}
