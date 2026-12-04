package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type snapshot struct {
	kind     string
	created  time.Time
	query    searchArgs
	items    []session
	warnings []string
	session  session
	turns    []turn
	bytes    int
}

type cursor struct {
	Version   int    `json:"v"`
	Snapshot  string `json:"s"`
	Kind      string `json:"k"`
	Start     int    `json:"a"`
	End       int    `json:"b"`
	Turn      int    `json:"t"`
	Message   int    `json:"m"`
	Offset    int    `json:"o"`
	Requested int    `json:"n"`
}

type service struct {
	cfg       config
	mu        sync.Mutex
	secret    []byte
	snapshots map[string]*snapshot
}

// newService 为当前进程生成游标签名密钥，源文件和数据库始终只读。
func newService(c config) (*service, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return &service{cfg: c, secret: key, snapshots: map[string]*snapshot{}}, nil
}

// catalog 收集指定来源，会明确报告部分失败，所有来源失败时返回错误。
func (s *service) catalog(ctx context.Context, agent string) ([]session, []string, error) {
	items := []session{}
	warnings := []string{}
	success := 0
	for _, name := range []string{"codex", "zcode"} {
		if agent != "" && name != agent {
			continue
		}
		var got []session
		var err error
		if name == "codex" {
			got, err = listCodex(ctx, s.cfg.CodexHome)
		} else {
			got, err = listZCode(ctx, s.cfg.ZCodeDB)
		}
		if err != nil {
			warnings = append(warnings, name+": "+err.Error())
		} else {
			success++
			items = append(items, got...)
		}
	}
	if success == 0 {
		return nil, nil, fmt.Errorf("来源读取失败: %s", strings.Join(warnings, "; "))
	}
	assignProjects(items)
	// 先按更新时间倒序，再以来源 ID 消除同一时间的顺序不确定性。
	sort.Slice(items, func(i, j int) bool {
		a, _ := time.Parse(time.RFC3339Nano, items[i].UpdatedAt)
		b, _ := time.Parse(time.RFC3339Nano, items[j].UpdatedAt)
		if !a.Equal(b) {
			return a.After(b)
		}
		return items[i].SessionID < items[j].SessionID
	})
	return items, warnings, nil
}

// Search 按当前名称和项目组合筛选，以不可变快照提供稳定列表分页。
func (s *service) Search(ctx context.Context, a searchArgs) (searchResult, error) {
	result := searchResult{Sessions: []session{}}
	if a.Agent != "" && a.Agent != "codex" && a.Agent != "zcode" {
		return result, fmt.Errorf("agent 必须为 codex 或 zcode")
	}
	if a.Archive == "" {
		a.Archive = "all"
	}
	if a.Archive != "all" && a.Archive != "active" && a.Archive != "archived" {
		return result, fmt.Errorf("archive 必须为 all、active 或 archived")
	}
	limit := 20
	if a.Limit != nil {
		limit = *a.Limit
	}
	if limit < 1 || limit > 100 {
		return result, fmt.Errorf("limit 必须为 1～100")
	}
	var snap *snapshot
	var cur cursor
	var err error
	if a.Cursor != "" {
		cur, snap, err = s.decode(a.Cursor, "list")
		if err != nil {
			return result, err
		}
		if (a.Agent != "" && a.Agent != snap.query.Agent) || (a.Project != "" && a.Project != snap.query.Project) || (a.Query != "" && a.Query != snap.query.Query) || (a.Archive != "all" && a.Archive != snap.query.Archive) {
			return result, fmt.Errorf("续页筛选条件与原查询不一致")
		}
	} else {
		items, warnings, e := s.catalog(ctx, a.Agent)
		if e != nil {
			return result, e
		}
		selected := []session{}
		for _, item := range items {
			if a.Archive == "active" && item.Archived || a.Archive == "archived" && !item.Archived {
				continue
			}
			if !contains(item.Name, a.Query) {
				continue
			}
			if a.Project != "" && !contains(item.Project, a.Project) && !contains(item.ProjectPath, a.Project) && !contains(item.Directory, a.Project) && item.ProjectID != a.Project {
				continue
			}
			selected = append(selected, item)
		}
		snap = &snapshot{kind: "list", items: selected, warnings: warnings, query: a}
		id, e := s.save(snap)
		if e != nil {
			return result, e
		}
		cur = cursor{Version: 1, Snapshot: id, Kind: "list"}
	}
	if cur.Start < 0 || cur.Start > len(snap.items) {
		return result, fmt.Errorf("无效分页位置")
	}
	end := min(cur.Start+limit, len(snap.items))
	result.Sessions = append(result.Sessions, snap.items[cur.Start:end]...)
	result.Warnings = snap.warnings
	if end < len(snap.items) {
		cur.Start = end
		result.NextCursor = s.encode(cur)
	}
	return result, nil
}

// contains 提供字面量、大小写不敏感匹配，不将用户输入拼接为 SQL 或正则。
func contains(value, query string) bool {
	return strings.Contains(strings.ToLower(value), strings.ToLower(query))
}

// Read 读取最新窗口或既有快照的更早轮次及长正文续页。
func (s *service) Read(ctx context.Context, a readArgs) (readResult, error) {
	result := readResult{Turns: []turn{}}
	if strings.TrimSpace(a.SessionID) == "" {
		return result, fmt.Errorf("session_id 必填")
	}
	if a.Before != "" && a.Continuation != "" {
		return result, fmt.Errorf("before 和 continuation 不可同时传入")
	}
	if a.Continuation != "" && a.Turns != nil {
		return result, fmt.Errorf("continuation 沿用原窗口，不可同时指定 turns")
	}
	n := s.cfg.DefaultTurns
	if a.Turns != nil {
		n = *a.Turns
	}
	if n < 1 || n > 100 {
		return result, fmt.Errorf("turns 必须为 1～100")
	}
	var snap *snapshot
	var cur cursor
	var err error
	if a.Before != "" || a.Continuation != "" {
		value, kind := a.Before, "before"
		if a.Continuation != "" {
			value = a.Continuation
			kind = "content"
		}
		cur, snap, err = s.decode(value, kind)
		if err != nil {
			return result, err
		}
		if a.SessionID != snap.session.SessionID && a.SessionID != snap.session.rawID {
			return result, fmt.Errorf("游标与 session_id 不匹配")
		}
		if kind == "before" {
			cur.End = cur.Start
			cur.Start = max(0, cur.End-n)
			cur.Turn = cur.Start
			cur.Message = 0
			cur.Offset = 0
			cur.Requested = n
		}
	} else {
		agent := ""
		id := a.SessionID
		if p, tail, ok := strings.Cut(id, ":"); ok {
			if p != "codex" && p != "zcode" {
				return result, fmt.Errorf("未知会话来源 %s", p)
			}
			agent = p
			id = tail
		}
		items, warnings, e := s.catalog(ctx, agent)
		if e != nil {
			return result, e
		}
		matches := []session{}
		for _, item := range items {
			if item.rawID == id {
				matches = append(matches, item)
			}
		}
		if len(matches) == 0 {
			return result, fmt.Errorf("找不到会话 %s", a.SessionID)
		}
		if len(matches) > 1 {
			ids := []string{}
			for _, m := range matches {
				ids = append(ids, m.SessionID)
			}
			return result, fmt.Errorf("裸 ID 有多个来源，请指定: %s", strings.Join(ids, ", "))
		}
		item := matches[0]
		var tr transcript
		if item.Agent == "zcode" {
			tr, err = readZCode(ctx, s.cfg.ZCodeDB, item.rawID)
		} else {
			tr, err = readCodex(ctx, item)
		}
		if err != nil {
			return result, err
		}
		warnings = append(warnings, tr.Warnings...)
		snap = &snapshot{kind: "read", session: item, turns: tr.Turns, warnings: warnings}
		sid, e := s.save(snap)
		if e != nil {
			return result, e
		}
		cur = cursor{Version: 1, Snapshot: sid, Kind: "content", Start: max(0, len(tr.Turns)-n), End: len(tr.Turns), Requested: n}
		cur.Turn = cur.Start
	}
	if a.Continuation != "" {
		n = cur.Requested
	}
	if cur.Start < 0 || cur.End > len(snap.turns) || cur.Start > cur.End || cur.Turn < cur.Start || cur.Turn > cur.End {
		return result, fmt.Errorf("无效读取位置")
	}
	result.Session = snap.session
	result.RequestedTurns = n
	result.SelectedTurns = cur.End - cur.Start
	result.Warnings = snap.warnings
	result.HasMore = cur.Start > 0
	if result.HasMore {
		prev := cur
		prev.Kind = "before"
		prev.Turn = cur.Start
		prev.Message = 0
		prev.Offset = 0
		result.Before = s.encode(prev)
	}
	result = s.contentPage(result, snap, &cur)
	return result, nil
}

// contentPage 按 UTF-8 边界分片，偏移为原消息字节位置，拼接不会丢失字符。
func (s *service) contentPage(result readResult, snap *snapshot, cur *cursor) readResult {
	budget := s.cfg.MaxBytes - 2048
	for cur.Turn < cur.End && budget > 0 {
		source := snap.turns[cur.Turn]
		out := turn{ID: source.ID, Status: source.Status, Messages: []message{}}
		for cur.Message < len(source.Messages) && budget > 0 {
			m := source.Messages[cur.Message]
			if cur.Offset > len(m.Content) || cur.Offset < 0 {
				break
			}
			remaining := m.Content[cur.Offset:]
			size := min(len(remaining), max(0, budget/6-256))
			for size > 0 && !utf8.ValidString(remaining[:size]) {
				size--
			}
			if size == 0 && len(remaining) > 0 {
				budget = 0
				break
			}
			m.Offset = cur.Offset
			m.Content = remaining[:size]
			cur.Offset += size
			m.Partial = cur.Offset < len(source.Messages[cur.Message].Content)
			out.Messages = append(out.Messages, m)
			encoded, _ := json.Marshal(m)
			budget -= len(encoded) + 256
			if m.Partial {
				budget = 0
				break
			}
			cur.Message++
			cur.Offset = 0
		}
		if len(out.Messages) > 0 || len(source.Messages) == 0 {
			result.Turns = append(result.Turns, out)
		}
		if cur.Message < len(source.Messages) {
			break
		}
		cur.Turn++
		cur.Message = 0
		cur.Offset = 0
	}
	result.ReturnedTurns = len(result.Turns)
	result.WindowComplete = cur.Turn == cur.End
	if !result.WindowComplete {
		cur.Kind = "content"
		result.Continuation = s.encode(*cur)
	}
	return result
}

// save 保持十五分钟不可变快照，并限制进程内保存的记录总量。
func (s *service) save(snap *snapshot) (string, error) {
	encoded, _ := json.Marshal(struct {
		Sessions []session
		Turns    []turn
	}{snap.items, snap.turns})
	snap.bytes = len(encoded)
	if snap.bytes > 32<<20 {
		return "", fmt.Errorf("会话快照超过 32 MiB，暂无法读取；源记录未修改")
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	snap.created = time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for key, item := range s.snapshots {
		if time.Since(item.created) > 15*time.Minute {
			delete(s.snapshots, key)
		} else {
			total += item.bytes
		}
	}
	for len(s.snapshots) >= 32 || total+snap.bytes > 64<<20 {
		oldest := ""
		for key, item := range s.snapshots {
			if oldest == "" || item.created.Before(s.snapshots[oldest].created) {
				oldest = key
			}
		}
		if oldest == "" {
			break
		}
		total -= s.snapshots[oldest].bytes
		delete(s.snapshots, oldest)
	}
	s.snapshots[id] = snap
	return id, nil
}

// encode 给游标签名，防止客户端通过修改索引越界或混用游标。
func (s *service) encode(c cursor) string {
	b, _ := json.Marshal(c)
	mac := hmac.New(sha256.New, s.secret)
	mac.Write(b)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// decode 校验签名、类型和有效期；重启或淘汰后的游标明确失效。
func (s *service) decode(value, kind string) (cursor, *snapshot, error) {
	var c cursor
	bad := fmt.Errorf("游标无效或已过期，请重新查询；游标有效期 15 分钟，服务重启后失效")
	a, b, ok := strings.Cut(value, ".")
	if !ok || len(value) > 4096 {
		return c, nil, bad
	}
	raw, e := base64.RawURLEncoding.DecodeString(a)
	if e != nil {
		return c, nil, bad
	}
	sig, e := base64.RawURLEncoding.DecodeString(b)
	if e != nil {
		return c, nil, bad
	}
	mac := hmac.New(sha256.New, s.secret)
	mac.Write(raw)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return c, nil, bad
	}
	if json.Unmarshal(raw, &c) != nil || c.Version != 1 || c.Kind != kind {
		return c, nil, bad
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.snapshots[c.Snapshot]
	if snap == nil || time.Since(snap.created) > 15*time.Minute {
		return c, nil, bad
	}
	if kind == "list" && snap.kind != "list" || kind != "list" && snap.kind != "read" {
		return c, nil, bad
	}
	return c, snap, nil
}
