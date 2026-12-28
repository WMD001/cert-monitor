// Package store 负责 SQLite 存储：连接封装、迁移与全部数据访问函数。
//
// 这里刻意不引入 ORM：查询语句与 TypeScript 版一一对应，
// 便于对照排查差异，也让 SQL 的行为（排序、索引、事务边界）一目了然。
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	// modernc.org/sqlite 是纯 Go 实现的 SQLite 驱动，不需要 CGO 与 gcc。
	_ "modernc.org/sqlite"
)

// ISOLayout 是库内所有时间戳的固定格式。
//
// 固定成 JS 的 toISOString() 样式（3 位毫秒 + Z）有两个原因：
// 1. 与 TypeScript 版写入的值完全一致，旧的数据库文件可以直接继续用；
// 2. 字典序等于时间序，SQL 里可以直接用字符串比较。
const ISOLayout = "2006-01-02T15:04:05.000Z"

// NowISO 返回当前时刻的 ISO 串。
func NowISO() string {
	return time.Now().UTC().Format(ISOLayout)
}

// Execer 是 database/sql 里 *sql.DB 与 *sql.Tx 的公共接口，
// 让 repository 函数既能单独执行，也能放进事务里执行。
type Execer interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// DB 数据库句柄。
type DB struct {
	sql *sql.DB
}

// Open 打开（必要时创建）数据库文件并设置 PRAGMA。
//
// path 为 ":memory:" 时使用内存库，主要给测试用。
func Open(path string) (*DB, error) {
	dsn := path
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("创建数据目录失败：%w", err)
		}
		dsn = path + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)"
	}

	handle, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败：%w", err)
	}

	// SQLite 同一时刻只允许一个写者，且 PRAGMA 是连接级的。
	// 限制成单连接可以保证外键开关与 WAL 设置始终生效，也避免 database is locked。
	handle.SetMaxOpenConns(1)
	handle.SetMaxIdleConns(1)
	handle.SetConnMaxLifetime(0)

	db := &DB{sql: handle}
	if err := handle.Ping(); err != nil {
		handle.Close()
		return nil, fmt.Errorf("连接数据库失败：%w", err)
	}

	for _, pragma := range []string{
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA foreign_keys = ON;",
	} {
		if _, err := handle.Exec(pragma); err != nil {
			handle.Close()
			return nil, fmt.Errorf("设置数据库参数失败：%w", err)
		}
	}
	// WAL 模式对内存库无意义，失败也无所谓。
	_, _ = handle.Exec("PRAGMA journal_mode = WAL;")

	return db, nil
}

// SQL 暴露底层句柄，供少量需要定制查询的场景使用。
func (db *DB) SQL() *sql.DB {
	return db.sql
}

// Exec 执行一条不返回结果的语句。
func (db *DB) Exec(query string, args ...any) (sql.Result, error) {
	return db.sql.Exec(query, args...)
}

// Query 执行一条返回多行的查询。
func (db *DB) Query(query string, args ...any) (*sql.Rows, error) {
	return db.sql.Query(query, args...)
}

// QueryRow 执行一条返回单行的查询。
func (db *DB) QueryRow(query string, args ...any) *sql.Row {
	return db.sql.QueryRow(query, args...)
}

// Close 关闭数据库连接。
func (db *DB) Close() error {
	return db.sql.Close()
}

// InTransaction 在一个事务里执行 fn，出错时回滚。
//
// 保留策略清理用得上：先数后删必须原子完成，否则统计值与实际删除量会对不上。
func (db *DB) InTransaction(fn func(tx Execer) error) error {
	tx, err := db.sql.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Insert 执行插入语句并返回自增主键。
func Insert(ex Execer, query string, args ...any) (int64, error) {
	result, err := ex.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}
