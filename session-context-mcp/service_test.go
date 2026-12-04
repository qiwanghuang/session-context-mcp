package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// intPtr 用指针区分未传参数和显式传入零。
func intPtr(n int) *int { return &n }

// fixtureService 生成超过十轮的测试记录，覆盖默认窗口而非仅测试短会话。
func fixtureService(t *testing.T, turnCount int, large bool) *service {
	t.Helper()
	path := makeZCodeFixture(t)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i := 2; i <= turnCount; i++ {
		text := fmt.Sprintf("问题%d", i)
		if large {
			text = strings.Repeat("中文🙂\\\"\n", 2000) + text
		}
		_, err := db.Exec(`INSERT INTO message VALUES(?, 's1',?, '{"role":"user","semantics":{"origin":"real_user"}}',?);`, fmt.Sprintf("u%d", i), i+10, i+10)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec(`INSERT INTO part VALUES(?,?, 's1',?,json_object('type','text','text',?),?);`, fmt.Sprintf("p%d", i), fmt.Sprintf("u%d", i), i+10, text, i+10)
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := newService(config{ZCodeDB: path, CodexHome: t.TempDir(), DefaultTurns: 10, MaxBytes: 100000})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestReadDefaultsAndPagination 验证优先级、前翻轮次、边界和裸 ID 读取。
func TestReadDefaultsAndPagination(t *testing.T) {
	s := fixtureService(t, 25, false)
	ctx := context.Background()
	got, err := s.Read(ctx, readArgs{SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	if got.SelectedTurns != 10 || got.Turns[0].ID != "u16" || !got.HasMore {
		t.Fatalf("default %+v", got)
	}
	older, err := s.Read(ctx, readArgs{SessionID: "zcode:s1", Turns: intPtr(3), Before: got.Before})
	if err != nil {
		t.Fatal(err)
	}
	if older.SelectedTurns != 3 || older.Turns[0].ID != "u13" {
		t.Fatalf("before %+v", older)
	}
	s.cfg.DefaultTurns = 20
	got, err = s.Read(ctx, readArgs{SessionID: "s1"})
	if err != nil || got.SelectedTurns != 20 {
		t.Fatalf("env %+v %v", got, err)
	}
	got, err = s.Read(ctx, readArgs{SessionID: "s1", Turns: intPtr(3)})
	if err != nil || got.SelectedTurns != 3 {
		t.Fatalf("override %+v %v", got, err)
	}
	for _, n := range []int{0, 101, -1} {
		if _, err := s.Read(ctx, readArgs{SessionID: "s1", Turns: &n}); err == nil {
			t.Fatalf("accepted %d", n)
		}
	}
	for _, n := range []int{1, 100} {
		if _, err := s.Read(ctx, readArgs{SessionID: "s1", Turns: &n}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestContinuationReconstructs 验证 Unicode 长轮次分片无损、快照隔离和游标签名。
func TestContinuationReconstructs(t *testing.T) {
	s := fixtureService(t, 3, true)
	s.cfg.MaxBytes = 8192
	ctx := context.Background()
	original, err := readZCode(ctx, s.cfg.ZCodeDB, "s1")
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.Read(ctx, readArgs{SessionID: "s1", Turns: intPtr(2)})
	if err != nil {
		t.Fatal(err)
	}
	if page.WindowComplete || page.Continuation == "" {
		t.Fatal("missing continuation")
	}
	db, e := sql.Open("sqlite", s.cfg.ZCodeDB)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`UPDATE part SET data=json_object('type','text','text','后来替换') WHERE message_id='u3'`)
	db.Close()
	if e != nil {
		t.Fatal(e)
	}
	joined := map[string]string{}
	for i := 0; ; i++ {
		if i > 300 {
			t.Fatal("continuation stalled")
		}
		for _, tr := range page.Turns {
			for _, m := range tr.Messages {
				if m.Offset != len(joined[m.MessageID]) {
					t.Fatal("offset gap")
				}
				joined[m.MessageID] += m.Content
			}
		}
		if page.WindowComplete {
			break
		}
		page, err = s.Read(ctx, readArgs{SessionID: "s1", Continuation: page.Continuation})
		if err != nil {
			t.Fatal(err)
		}
		if page.RequestedTurns != 2 {
			t.Fatal("window size changed")
		}
	}
	for _, tr := range original.Turns[1:] {
		for _, m := range tr.Messages {
			if joined[m.MessageID] != m.Content {
				t.Fatal("content lost")
			}
		}
	}
	if _, err := s.Read(ctx, readArgs{SessionID: "s1", Before: page.Before + "x"}); err == nil {
		t.Fatal("tampered token accepted")
	}
}

// TestSearchArchiveAndStablePages 验证默认含归档、分页快照和筛选错误。
func TestSearchArchiveAndStablePages(t *testing.T) {
	s := fixtureService(t, 2, false)
	db, e := sql.Open("sqlite", s.cfg.ZCodeDB)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	_, e = db.Exec(`INSERT INTO session VALUES('s2','归档 TM-test','/missing/repo','',2000,1800,NULL)`)
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	page, err := s.Search(ctx, searchArgs{Agent: "zcode", Limit: intPtr(1)})
	if err != nil {
		t.Fatal(err)
	}
	if !page.Sessions[0].Archived || page.NextCursor == "" {
		t.Fatal("archive omitted")
	}
	_, e = db.Exec(`UPDATE session SET time_updated=5000 WHERE id='s1'`)
	if e != nil {
		t.Fatal(e)
	}
	next, err := s.Search(ctx, searchArgs{Cursor: page.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Sessions) != 1 || next.Sessions[0].rawID != "s1" {
		t.Fatal("unstable list")
	}
	for _, state := range []string{"active", "archived"} {
		p, err := s.Search(ctx, searchArgs{Agent: "zcode", Archive: state})
		if err != nil || len(p.Sessions) != 1 {
			t.Fatalf("%s %+v %v", state, p, err)
		}
	}
	if _, err := s.Search(ctx, searchArgs{Agent: "unknown"}); err == nil {
		t.Fatal("unknown agent accepted")
	}
}

// TestProjectWorktrees 验证同一共享 Git 目录合并，同名独立仓库不合并。
func TestProjectWorktrees(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	git := filepath.Join(repo, ".git")
	worktree := filepath.Join(root, "wt", "repo")
	if err := os.MkdirAll(filepath.Join(git, "worktrees", "x"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(worktree, 0700); err != nil {
		t.Fatal(err)
	}
	for p, value := range map[string]string{filepath.Join(git, "HEAD"): "ref: refs/heads/main", filepath.Join(git, "worktrees/x/commondir"): "../..", filepath.Join(worktree, ".git"): "gitdir: " + filepath.Join(git, "worktrees/x")} {
		if err := os.WriteFile(p, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a, b := projectFor(repo, ""), projectFor(worktree, "")
	if a.id != b.id || !b.confirmed {
		t.Fatalf("not merged %+v %+v", a, b)
	}
	other := filepath.Join(root, "other", "repo")
	if err := os.MkdirAll(filepath.Join(other, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, ".git/HEAD"), []byte("ref: main"), 0600); err != nil {
		t.Fatal(err)
	}
	if projectFor(other, "").id == a.id {
		t.Fatal("same basename merged")
	}
}

// TestConfigValidation 验证环境设置范围，不把非法设置默默降为默认值。
func TestConfigValidation(t *testing.T) {
	t.Setenv("SESSION_MCP_DEFAULT_TURNS", "20")
	c, e := loadConfig()
	if e != nil || c.DefaultTurns != 20 {
		t.Fatal(c, e)
	}
	for _, value := range []string{"0", "101", "1.5", ""} {
		t.Setenv("SESSION_MCP_DEFAULT_TURNS", value)
		if _, err := loadConfig(); err == nil {
			t.Fatal("accepted", value)
		}
	}
}

// TestSourceFailuresAndReadOnly 验证来源损坏不会伪装成空结果，并确认连接拒绝写入。
func TestSourceFailuresAndReadOnly(t *testing.T) {
	s := fixtureService(t, 2, false)
	ctx := context.Background()
	db, err := openReadDB(ctx, s.cfg.ZCodeDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM session"); err == nil {
		t.Fatal("read-only connection accepted a write")
	}
	db.Close()
	page, err := s.Search(ctx, searchArgs{})
	if err != nil || len(page.Sessions) != 1 || len(page.Warnings) != 1 {
		t.Fatalf("partial source result %+v %v", page, err)
	}
	if _, err := s.Read(ctx, readArgs{SessionID: "zcode:missing"}); err == nil {
		t.Fatal("missing ID accepted")
	}
	s.cfg.ZCodeDB = filepath.Join(t.TempDir(), "missing.sqlite")
	if _, err := s.Search(ctx, searchArgs{}); err == nil {
		t.Fatal("all sources failed silently")
	}
}

// TestExpiredAndConflictingCursors 验证过期、跨会话及混合续读参数均有明确错误。
func TestExpiredAndConflictingCursors(t *testing.T) {
	s := fixtureService(t, 20, false)
	ctx := context.Background()
	page, err := s.Read(ctx, readArgs{SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(ctx, readArgs{SessionID: "other", Before: page.Before}); err == nil {
		t.Fatal("cross-session cursor accepted")
	}
	if _, err := s.Read(ctx, readArgs{SessionID: "s1", Before: page.Before, Continuation: page.Before}); err == nil {
		t.Fatal("conflicting cursors accepted")
	}
	for _, snap := range s.snapshots {
		snap.created = time.Now().Add(-16 * time.Minute)
	}
	if _, err := s.Read(ctx, readArgs{SessionID: "s1", Before: page.Before}); err == nil {
		t.Fatal("expired cursor accepted")
	}
}

// TestZCodeLockedAndLegacyOrdering 验证独占锁错误、缺序号回退和缺来源完整性提示。
func TestZCodeLockedAndLegacyOrdering(t *testing.T) {
	s := fixtureService(t, 2, false)
	db, err := sql.Open("sqlite", s.cfg.ZCodeDB)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE message SET sequence=NULL; INSERT INTO message VALUES('legacy','s1',100,'{"role":"user"}',NULL);`); err != nil {
		t.Fatal(err)
	}
	tr, err := readZCode(context.Background(), s.cfg.ZCodeDB, "s1")
	if err != nil || len(tr.Turns) != 2 || len(tr.Warnings) != 2 {
		t.Fatalf("legacy %+v %v", tr, err)
	}
	if _, err := db.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = readZCode(ctx, s.cfg.ZCodeDB, "s1")
	if _, rollbackErr := db.Exec("ROLLBACK"); rollbackErr != nil {
		t.Fatal(rollbackErr)
	}
	if err == nil {
		t.Fatal("exclusive lock returned a success")
	}
}
