package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

type config struct {
	CodexHome    string
	ZCodeDB      string
	DefaultTurns int
	MaxBytes     int
}

// loadConfig 从进程环境读取设置，拒绝无效值而不是静默改变读取范围。
func loadConfig() (config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return config{}, err
	}
	c := config{CodexHome: filepath.Join(home, ".codex"), ZCodeDB: filepath.Join(home, ".zcode", "cli", "db", "db.sqlite"), DefaultTurns: 10, MaxBytes: 100000}
	if v := os.Getenv("SESSION_MCP_CODEX_HOME"); v != "" {
		c.CodexHome = v
	}
	if v := os.Getenv("SESSION_MCP_ZCODE_DB"); v != "" {
		c.ZCodeDB = v
	}
	for _, item := range []struct {
		name     string
		dest     *int
		min, max int
	}{
		{"SESSION_MCP_DEFAULT_TURNS", &c.DefaultTurns, 1, 100},
		{"SESSION_MCP_MAX_BYTES", &c.MaxBytes, 4096, 1000000},
	} {
		if v, ok := os.LookupEnv(item.name); ok {
			n, e := strconv.Atoi(v)
			if e != nil || n < item.min || n > item.max {
				return config{}, fmt.Errorf("%s 必须为 %d～%d 的整数", item.name, item.min, item.max)
			}
			*item.dest = n
		}
	}
	return c, nil
}
