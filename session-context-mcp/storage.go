package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// openReadDB 仅打开已有数据库，禁止建库、迁移或写入，并限制锁等待时间。
func openReadDB(ctx context.Context, path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if _, err = os.Stat(abs); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: abs}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "busy_timeout(1500)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// tableColumns 探测固定来源表的列名，查询仅插入已确认存在的列。
func tableColumns(ctx context.Context, tx *sql.Tx, table string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, kind string
		var dflt any
		if err := rows.Scan(&cid, &name, &kind, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("缺少 %s 表", table)
	}
	return cols, nil
}

// sqlColumn 对可选列使用明确回退，不假设旧版数据库拥有新字段。
func sqlColumn(cols map[string]bool, name, fallback string) string {
	if cols[name] {
		return `COALESCE("` + name + `",` + fallback + `)`
	}
	return fallback
}

// timestamp 将明确的毫秒或秒时间戳统一为 UTC 文本，避免排序单位混用。
func timestamp(n int64) string {
	if n > 100000000000 {
		return time.UnixMilli(n).UTC().Format(time.RFC3339Nano)
	}
	return time.Unix(n, 0).UTC().Format(time.RFC3339Nano)
}

// addWarning 只记录一次同类完整性提示，防止大量旧记录挤占正文预算。
func addWarning(warnings *[]string, value string) {
	for _, w := range *warnings {
		if w == value {
			return
		}
	}
	*warnings = append(*warnings, value)
}
