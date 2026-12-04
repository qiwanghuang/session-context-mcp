package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

var rolloutID = regexp.MustCompile(`([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})\.jsonl(?:\.zst)?$`)

// scanRollout 在固定文件长度内读取完整 JSONL，忽略正在追加的末尾半行并报告。
func scanRollout(ctx context.Context, path string, visit func(map[string]any) error) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	var reader io.Reader = io.LimitReader(f, info.Size())
	if strings.HasSuffix(path, ".zst") {
		dec, e := zstd.NewReader(reader, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(256<<20))
		if e != nil {
			return false, e
		}
		defer dec.Close()
		reader = dec
	}
	buf := bufio.NewReaderSize(reader, 64*1024)
	for lineNo := 1; ; lineNo++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		line, e := buf.ReadBytes('\n')
		if e == io.EOF && len(line) == 0 {
			return false, nil
		}
		if e != nil && e != io.EOF {
			return false, fmt.Errorf("%s: %w", filepath.Base(path), e)
		}
		if len(line) > 64<<20 {
			return false, fmt.Errorf("%s 第 %d 行超过 64 MiB", filepath.Base(path), lineNo)
		}
		if strings.TrimSpace(string(line)) != "" {
			d, err := jsonObject(line)
			if err != nil {
				if e == io.EOF && !strings.HasSuffix(path, ".zst") {
					return true, nil
				}
				return false, fmt.Errorf("%s 第 %d 行损坏: %w", filepath.Base(path), lineNo, err)
			}
			if err := visit(d); err != nil {
				return false, err
			}
		}
		if e == io.EOF {
			return false, nil
		}
	}
}

// listCodex 结合数据库当前名称、会话索引和磁盘路径，不依赖 Magpie 网关。
func listCodex(ctx context.Context, home string) ([]session, error) {
	items := map[string]*session{}
	indexNames := map[string]string{}
	indexTimes := map[string]string{}
	index := filepath.Join(home, "session_index.jsonl")
	if _, e := os.Stat(index); e == nil {
		// 同一 ID 可以在索引出现多次，只保留更新时间最新的名称。
		_, err := scanRollout(ctx, index, func(d map[string]any) error {
			id := strField(d, "id")
			at := strField(d, "updated_at")
			if at >= indexTimes[id] {
				indexNames[id] = strField(d, "thread_name")
				indexTimes[id] = at
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("Codex 名称索引: %w", err)
		}
	}
	known := false
	dbs, _ := filepath.Glob(filepath.Join(home, "state_*.sqlite"))
	// 数字版本倒序，避免把 state_9 错排在 state_10 之前。
	sort.Slice(dbs, func(i, j int) bool {
		left, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(dbs[i]), "state_"), ".sqlite"))
		right, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(dbs[j]), "state_"), ".sqlite"))
		return left > right
	})
	if len(dbs) > 0 {
		db, err := openReadDB(ctx, dbs[0])
		if err != nil {
			return nil, err
		}
		defer db.Close()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		cols, err := tableColumns(ctx, tx, "threads")
		if err != nil {
			return nil, err
		}
		for _, c := range []string{"id", "cwd", "title", "updated_at"} {
			if !cols[c] {
				return nil, fmt.Errorf("Codex threads 缺少 %s", c)
			}
		}
		query := `SELECT id, ` + sqlColumn(cols, "name", "''") + `, ` + sqlColumn(cols, "title", "''") + `, ` + sqlColumn(cols, "cwd", "''") + `, ` + sqlColumn(cols, "rollout_path", "''") + `, ` + sqlColumn(cols, "updated_at_ms", `updated_at * 1000`) + `, ` + sqlColumn(cols, "archived", "0") + ` FROM threads`
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var s session
			var title, path string
			var n, a int64
			if err := rows.Scan(&s.rawID, &s.Name, &title, &s.Directory, &path, &n, &a); err != nil {
				rows.Close()
				return nil, err
			}
			if s.Name == "" {
				s.Name = indexNames[s.rawID]
			}
			if s.Name == "" {
				s.Name = title
			}
			s.UpdatedAt = timestamp(n)
			s.Archived = a != 0
			if path != "" {
				s.paths = []string{path}
			}
			items[s.rawID] = &s
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		known = true
	}
	for _, folder := range []string{"sessions", "archived_sessions"} {
		root := filepath.Join(home, folder)
		if _, err := os.Stat(root); os.IsNotExist(err) {
			continue
		}
		known = true
		// 仅收集会话文件路径，列会话时不扫描正文。
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			if !strings.HasSuffix(path, ".jsonl") && !strings.HasSuffix(path, ".jsonl.zst") {
				return nil
			}
			m := rolloutID.FindStringSubmatch(entry.Name())
			if len(m) != 2 {
				return fmt.Errorf("无法识别 Codex 会话文件名 %s", entry.Name())
			}
			id := m[1]
			s := items[id]
			if s == nil {
				s = &session{rawID: id, Archived: folder == "archived_sessions"}
				items[id] = s
			}
			found := false
			for _, p := range s.paths {
				if p == path {
					found = true
				}
			}
			if !found {
				s.paths = append(s.paths, path)
			}
			if s.UpdatedAt == "" {
				info, e := entry.Info()
				if e != nil {
					return e
				}
				s.UpdatedAt = info.ModTime().UTC().Format(time.RFC3339Nano)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if !known {
		return nil, fmt.Errorf("Codex 数据目录不可用: %s", home)
	}
	result := []session{}
	for id, s := range items {
		if s.Name == "" {
			s.Name = indexNames[id]
		}
		if s.Directory == "" && len(s.paths) > 0 {
			// 只读首条 session_meta，避免列会话时扫描所有正文。
			stop := fmt.Errorf("metadata read")
			// 首条记录提供缺失的工作目录，然后主动终止扫描。
			_, err := scanRollout(ctx, s.paths[0], func(d map[string]any) error {
				if strField(d, "type") == "session_meta" {
					p := objField(d, "payload")
					s.Directory = strField(p, "cwd")
				}
				return stop
			})
			if err != nil && err != stop {
				return nil, err
			}
		}
		if s.Name == "" {
			s.Name = id
		}
		s.Agent = "codex"
		s.SessionID = "codex:" + id
		result = append(result, *s)
	}
	return result, nil
}

type codexRecord struct {
	data map[string]any
	at   string
}

// readCodex 提取 response_item 原文，忽略事件镜像和压缩替换历史以免重复计数。
func readCodex(ctx context.Context, s session) (transcript, error) {
	result := transcript{Turns: []turn{}}
	paths := append([]string{}, s.paths...)
	sort.Strings(paths)
	seenPaths := map[string]bool{}
	records := []codexRecord{}
	realEvents := map[string]bool{}
	validPaths := 0
	for _, path := range paths {
		if seenPaths[path] {
			continue
		}
		seenPaths[path] = true
		if _, err := os.Stat(path); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return result, err
		}
		validPaths++
		metaSeen := false
		// 校验来源会话 ID，并收集正文和用于判定用户来源、完成状态的事件。
		partial, err := scanRollout(ctx, path, func(d map[string]any) error {
			kind := strField(d, "type")
			p := objField(d, "payload")
			if kind == "session_meta" {
				id := strField(p, "id")
				if id == "" {
					id = strField(p, "session_id")
				}
				if id != s.rawID {
					return fmt.Errorf("会话文件 ID 不匹配: %s", filepath.Base(path))
				}
				metaSeen = true
			}
			if kind == "event_msg" && strField(p, "type") == "user_message" {
				realEvents[strField(p, "message")] = true
			}
			if kind == "response_item" || kind == "event_msg" || kind == "compacted" {
				records = append(records, codexRecord{d, strField(d, "timestamp")})
			}
			return nil
		})
		if err != nil {
			return result, err
		}
		if !metaSeen {
			return result, fmt.Errorf("%s 缺少 session_meta", filepath.Base(path))
		}
		if partial {
			addWarning(&result.Warnings, "会话末尾存在正在写入的半行，本次只返回完整记录")
		}
	}
	if validPaths == 0 {
		return result, fmt.Errorf("Codex 会话正文文件不存在")
	}
	// 相同时间保留原文件内顺序，避免拆散正文与状态事件。
	sort.SliceStable(records, func(i, j int) bool { return records[i].at < records[j].at })
	seen := map[string]bool{}
	for _, rec := range records {
		d := rec.data
		p := objField(d, "payload")
		kind := strField(d, "type")
		pt := strField(p, "type")
		if kind == "compacted" {
			addWarning(&result.Warnings, "日志发生过上下文压缩；仅提取仍保存的原始记录，不将替换摘要重放为对话")
			continue
		}
		if kind == "event_msg" {
			if len(result.Turns) > 0 {
				current := &result.Turns[len(result.Turns)-1]
				if pt == "task_complete" {
					current.Status = "complete"
				}
				if pt == "turn_aborted" {
					current.Status = "interrupted"
				}
			}
			continue
		}
		if pt != "message" && pt != "reasoning" {
			continue
		}
		id := strField(p, "id")
		if id == "" {
			b, _ := json.Marshal(p)
			h := sha256.Sum256(append([]byte(rec.at), b...))
			id = hex.EncodeToString(h[:])
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		role := strField(p, "role")
		if pt == "reasoning" {
			role = "assistant"
		}
		if role != "user" && role != "assistant" {
			continue
		}
		messages := []message{}
		field := "content"
		mtype := "text"
		if pt == "reasoning" {
			field = "summary"
			mtype = "thinking"
		}
		parts, _ := p[field].([]any)
		for i, raw := range parts {
			part, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			text := strField(part, "text")
			if text == "" {
				continue
			}
			if role == "user" && !codexRealUser(p, i, text, realEvents) {
				continue
			}
			if role == "assistant" && pt == "message" {
				t := strField(part, "type")
				if t != "output_text" && t != "text" {
					continue
				}
			}
			messages = append(messages, message{Speaker: role, Type: mtype, Content: text, MessageID: fmt.Sprintf("%s:%d", id, i)})
		}
		if role == "user" && len(messages) == 0 {
			if objField(p, "internal_chat_message_metadata_passthrough") == nil {
				addWarning(&result.Warnings, "旧版用户记录缺少可信来源且无 user_message 事件佐证，已排除，历史可能不完整")
			}
			continue
		}
		if role == "user" {
			result.Turns = append(result.Turns, turn{ID: id, Status: "in_progress", Messages: []message{}})
		}
		if len(result.Turns) == 0 {
			if len(messages) > 0 {
				addWarning(&result.Warnings, "存在缺少前置真实用户的 Agent 记录，历史可能不完整")
			}
			continue
		}
		current := &result.Turns[len(result.Turns)-1]
		current.Messages = append(current.Messages, messages...)
		if role == "assistant" && (strField(p, "phase") == "final_answer" || strField(p, "phase") == "final") {
			current.Status = "complete"
		}
	}
	if len(result.Turns) == 0 {
		return result, fmt.Errorf("Codex 会话没有可确认的真实用户轮次")
	}
	return result, nil
}

// codexRealUser 按每个内容片段的来源判定用户文本，绝不按正文前缀猜测。
func codexRealUser(p map[string]any, index int, text string, events map[string]bool) bool {
	meta := objField(p, "internal_chat_message_metadata_passthrough")
	if meta == nil {
		return events[text]
	}
	if entries, ok := meta["content_item_metadata"].([]any); ok && index < len(entries) {
		entry, _ := entries[index].(map[string]any)
		prov := strField(objField(entry, "provenance"), "type")
		if prov != "" {
			return prov == "user"
		}
	}
	if kinds, ok := meta["content_item_kinds"].([]any); ok && index < len(kinds) {
		s, _ := kinds[index].(string)
		return strings.HasPrefix(s, "user.")
	}
	return events[text]
}
