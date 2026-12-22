package store

import (
	"database/sql"

	"hstore/backend/internal/db"
)

// execer 是 *sql.DB 和 *sql.Tx 共有的执行接口。
type idExecer interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
}

// insertReturningID 执行一条 INSERT 并返回自增主键。
//
// SQLite 用 Result.LastInsertId()；PostgreSQL 不支持它，必须用
// `INSERT ... RETURNING <col>` 让数据库把主键回传。
// col 是主键列名：多数表是 id，users 表是 uid。
//
// inserted=false 表示语句被 ON CONFLICT DO NOTHING 跳过（没插入行），
// 此时 id 为 0。
func insertReturningID(e idExecer, col, query string, args ...any) (id int64, inserted bool, err error) {
	if db.IsPostgres() {
		err = e.QueryRow(query+" RETURNING "+col, args...).Scan(&id)
		if err == sql.ErrNoRows {
			return 0, false, nil
		}
		if err != nil {
			return 0, false, err
		}
		return id, true, nil
	}
	res, err := e.Exec(query, args...)
	if err != nil {
		return 0, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, false, nil
	}
	id, _ = res.LastInsertId()
	return id, true, nil
}
