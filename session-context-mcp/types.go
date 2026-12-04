package main

import (
	"encoding/json"
	"fmt"
)

type session struct {
	Name             string `json:"name"`
	SessionID        string `json:"session_id"`
	Agent            string `json:"agent"`
	Project          string `json:"project"`
	ProjectID        string `json:"project_id"`
	ProjectPath      string `json:"project_path"`
	ProjectConfirmed bool   `json:"project_confirmed"`
	Directory        string `json:"directory"`
	UpdatedAt        string `json:"updated_at"`
	Archived         bool   `json:"archived"`
	rawID            string
	paths            []string
	ownerPath        string
}

type message struct {
	Speaker   string `json:"speaker"`
	Type      string `json:"type"`
	Content   string `json:"content"`
	MessageID string `json:"message_id"`
	Offset    int    `json:"offset"`
	Partial   bool   `json:"partial,omitempty"`
}

type turn struct {
	ID       string    `json:"turn_id"`
	Status   string    `json:"status"`
	Messages []message `json:"messages"`
}

type transcript struct {
	Turns    []turn
	Warnings []string
}

type searchArgs struct {
	Agent   string `json:"agent,omitempty" jsonschema:"来源 codex 或 zcode；省略时跨来源搜索"`
	Project string `json:"project,omitempty" jsonschema:"项目名、项目 ID 或路径片段，同仓库工作目录合并"`
	Query   string `json:"query,omitempty" jsonschema:"当前会话名称片段；省略时列出近期会话"`
	Archive string `json:"archive,omitempty" jsonschema:"all、active 或 archived；省略时 all"`
	Limit   *int   `json:"limit,omitempty" jsonschema:"每页 1 至 100 条，默认 20"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"上一页 next_cursor；续页沿用原筛选条件"`
}

type searchResult struct {
	Sessions   []session `json:"sessions"`
	NextCursor string    `json:"next_cursor,omitempty"`
	Warnings   []string  `json:"warnings,omitempty"`
}

type readArgs struct {
	SessionID    string `json:"session_id" jsonschema:"search_sessions 返回的来源前缀 ID，也可使用唯一裸 ID"`
	Turns        *int   `json:"turns,omitempty" jsonschema:"本次最近轮数 1 至 100；省略时环境默认值或 10，不修改环境配置"`
	Before       string `json:"before,omitempty" jsonschema:"返回的 before，继续读取更早轮次"`
	Continuation string `json:"continuation,omitempty" jsonschema:"续读同一窗口未返回的内容；不可与 before 或 turns 同传"`
}

type readResult struct {
	Session        session  `json:"session"`
	RequestedTurns int      `json:"requested_turns"`
	SelectedTurns  int      `json:"selected_turns"`
	ReturnedTurns  int      `json:"returned_turns"`
	Turns          []turn   `json:"turns"`
	HasMore        bool     `json:"has_more"`
	Before         string   `json:"before,omitempty"`
	WindowComplete bool     `json:"window_complete"`
	Continuation   string   `json:"continuation,omitempty"`
	Warnings       []string `json:"warnings,omitempty"`
}

// jsonObject 解析来源记录，损坏内容作为错误上报，避免伪装成空消息。
func jsonObject(raw []byte) (map[string]any, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, fmt.Errorf("记录不是 JSON 对象")
	}
	return obj, nil
}

// objField 安全读取可选对象字段，兼容不同版本的元数据结构。
func objField(obj map[string]any, key string) map[string]any {
	v, _ := obj[key].(map[string]any)
	return v
}

// strField 读取字符串字段；缺失字段由各来源的回退规则处理。
func strField(obj map[string]any, key string) string { v, _ := obj[key].(string); return v }

// boolField 读取来源中的布尔标记，不把任意字符串强制转成真值。
func boolField(obj map[string]any, key string) bool { v, _ := obj[key].(bool); return v }
