package main

import (
	"context"
	"fmt"
	"strings"
)

// listZCode 从只读快照读取活动和归档会话，排除已删除记录。
func listZCode(ctx context.Context, path string) ([]session, error) {
	db, err := openReadDB(ctx, path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	cols, err := tableColumns(ctx, tx, "session")
	if err != nil {
		return nil, err
	}
	for _, c := range []string{"id", "title", "directory", "time_updated"} {
		if !cols[c] {
			return nil, fmt.Errorf("ZCode session 缺少 %s", c)
		}
	}
	query := `SELECT id, COALESCE(title,''), COALESCE(directory,''), ` + sqlColumn(cols, "owner_project_path", "''") + `, time_updated, ` + sqlColumn(cols, "time_archived", "0") + ` FROM session`
	if cols["time_deleted"] {
		query += ` WHERE COALESCE(time_deleted,0)=0`
	}
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []session{}
	for rows.Next() {
		var s session
		var updated, archived int64
		if err := rows.Scan(&s.rawID, &s.Name, &s.Directory, &s.ownerPath, &updated, &archived); err != nil {
			return nil, err
		}
		s.Agent = "zcode"
		s.SessionID = "zcode:" + s.rawID
		s.UpdatedAt = timestamp(updated)
		s.Archived = archived > 0
		items = append(items, s)
	}
	return items, rows.Err()
}

// readZCode 用消息来源识别真实轮次，仅提取 text 和 reasoning 片段。
func readZCode(ctx context.Context, path, id string) (transcript, error) {
	result := transcript{Turns: []turn{}}
	db, err := openReadDB(ctx, path)
	if err != nil {
		return result, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	mcols, err := tableColumns(ctx, tx, "message")
	if err != nil {
		return result, err
	}
	pcols, err := tableColumns(ctx, tx, "part")
	if err != nil {
		return result, err
	}
	// 部分历史缺序号时整组回退到时间与 ID，避免不可传递的混合比较。
	morder := "time_created,id"
	porder := "time_created,id"
	for _, spec := range []struct {
		table string
		cols  map[string]bool
		order *string
	}{{"message", mcols, &morder}, {"part", pcols, &porder}} {
		if spec.cols["sequence"] {
			var missing int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+spec.table+" WHERE session_id=? AND sequence IS NULL", id).Scan(&missing); err != nil {
				return result, err
			}
			if missing == 0 {
				*spec.order = "sequence,time_created,id"
			} else {
				addWarning(&result.Warnings, "部分记录缺少 sequence，已按创建时间和 ID 稳定排序")
			}
		} else {
			addWarning(&result.Warnings, "旧版记录没有 sequence，已按创建时间和 ID 稳定排序")
		}
	}
	prows, err := tx.QueryContext(ctx, "SELECT id,message_id,data FROM part WHERE session_id=? ORDER BY "+porder, id)
	if err != nil {
		return result, err
	}
	parts := map[string][]message{}
	for prows.Next() {
		var pid, mid, raw string
		if err = prows.Scan(&pid, &mid, &raw); err != nil {
			prows.Close()
			return result, err
		}
		d, e := jsonObject([]byte(raw))
		if e != nil {
			prows.Close()
			return result, fmt.Errorf("ZCode part %s: %w", pid, e)
		}
		if boolField(d, "synthetic") || boolField(d, "ignored") {
			continue
		}
		kind := strField(d, "type")
		if kind != "text" && kind != "reasoning" {
			continue
		}
		text := strField(d, "text")
		if text == "" {
			continue
		}
		if kind == "reasoning" {
			kind = "thinking"
		}
		parts[mid] = append(parts[mid], message{Type: kind, Content: text, MessageID: pid})
	}
	err = prows.Err()
	prows.Close()
	if err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,data FROM message WHERE session_id=? ORDER BY "+morder, id)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var mid, raw string
		if err = rows.Scan(&mid, &raw); err != nil {
			return result, err
		}
		d, e := jsonObject([]byte(raw))
		if e != nil {
			return result, fmt.Errorf("ZCode message %s: %w", mid, e)
		}
		role := strField(d, "role")
		sem := objField(d, "semantics")
		origin := strField(sem, "origin")
		if boolField(d, "synthetic") || boolField(d, "ignored") || origin == "system" {
			continue
		}
		if role == "user" {
			real := origin == "real_user" || strField(objField(d, "anchor"), "origin") == "realUser"
			if !real {
				if origin == "" {
					addWarning(&result.Warnings, "有旧版用户记录缺少可信来源，已排除，历史可能不完整")
				}
				continue
			}
			if len(parts[mid]) == 0 {
				addWarning(&result.Warnings, "真实用户记录没有可读文本或仅有附件")
			}
			result.Turns = append(result.Turns, turn{ID: mid, Status: "in_progress", Messages: []message{}})
		} else if role != "assistant" {
			continue
		}
		if len(result.Turns) == 0 {
			if role == "assistant" {
				addWarning(&result.Warnings, "存在缺少前置真实用户的 Agent 记录，未计为完整轮次")
			}
			continue
		}
		current := &result.Turns[len(result.Turns)-1]
		for _, m := range parts[mid] {
			m.Speaker = role
			current.Messages = append(current.Messages, m)
		}
		if role == "assistant" {
			finish := strField(d, "finish")
			current.Status = "in_progress"
			if finish == "stop" || finish == "completed" || finish == "end_turn" {
				current.Status = "complete"
			}
			if objField(d, "error") != nil {
				current.Status = "interrupted"
			}
		}
	}
	if err = rows.Err(); err != nil {
		return result, err
	}
	if len(result.Turns) == 0 {
		return result, fmt.Errorf("ZCode 会话 %s 没有可确认的真实用户轮次", strings.TrimSpace(id))
	}
	return result, nil
}
