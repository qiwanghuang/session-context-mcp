package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// makeZCodeFixture 建立独立测试数据库，不接触真实 Agent 的记录。
func makeZCodeFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "zcode.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
CREATE TABLE session(id TEXT, title TEXT, directory TEXT, owner_project_path TEXT, time_updated INTEGER, time_archived INTEGER, time_deleted INTEGER);
CREATE TABLE message(id TEXT,session_id TEXT,time_created INTEGER,data TEXT,sequence INTEGER);
CREATE TABLE part(id TEXT,message_id TEXT,session_id TEXT,time_created INTEGER,data TEXT,sequence INTEGER);
INSERT INTO session VALUES('s1','TM-test','/missing/repo','',1000,NULL,NULL);
INSERT INTO message VALUES('u','s1',1,'{"role":"user","semantics":{"origin":"real_user"}}',1);
INSERT INTO message VALUES('runtime','s1',2,'{"role":"user","semantics":{"origin":"agent_runtime"}}',2);
INSERT INTO message VALUES('a','s1',3,'{"role":"assistant","finish":"stop"}',3);
INSERT INTO part VALUES('p1','u','s1',1,'{"type":"text","text":"# AGENTS.md 用户贴出的代码"}',1);
INSERT INTO part VALUES('p2','runtime','s1',2,'{"type":"text","text":"不要带出运行时提醒"}',2);
INSERT INTO part VALUES('p3','a','s1',3,'{"type":"reasoning","text":"保存的思考"}',3);
INSERT INTO part VALUES('p4','a','s1',4,'{"type":"tool","state":{"output":"secret tool output"}}',4);
INSERT INTO part VALUES('p5','a','s1',5,'{"type":"text","text":"最终回答"}',5);`)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// TestZCodeRealTurns 验证真实用户边界、原文保留以及思考和工具的结构化过滤。
func TestZCodeRealTurns(t *testing.T) {
	path := makeZCodeFixture(t)
	items, err := listZCode(context.Background(), path)
	if err != nil || len(items) != 1 {
		t.Fatalf("list: %v %v", items, err)
	}
	got, err := readZCode(context.Background(), path, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Turns) != 1 || len(got.Turns[0].Messages) != 3 {
		t.Fatalf("wrong turns: %+v", got)
	}
	want := []string{"# AGENTS.md 用户贴出的代码", "保存的思考", "最终回答"}
	for i, m := range got.Turns[0].Messages {
		if m.Content != want[i] {
			t.Fatalf("message %d: %+v", i, m)
		}
	}
	if got.Turns[0].Status != "complete" {
		t.Fatal(got.Turns[0].Status)
	}
}
