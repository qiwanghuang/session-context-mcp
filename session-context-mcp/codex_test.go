package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// codexFixture 生成包含注入、真实输入、工具事件及压缩事件的脱敏日志。
func codexFixture(t *testing.T) []byte {
	t.Helper()
	records := []map[string]any{
		{"type": "session_meta", "payload": map[string]any{"id": "s1", "cwd": "/missing/repo"}},
		{"type": "response_item", "payload": map[string]any{"type": "message", "id": "injected", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "环境注入"}}, "internal_chat_message_metadata_passthrough": map[string]any{"content_item_kinds": []string{"environments.environment_context"}}}},
		{"type": "response_item", "payload": map[string]any{"type": "message", "id": "u1", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "<system>这是用户代码</system>"}}, "internal_chat_message_metadata_passthrough": map[string]any{"content_item_metadata": []any{map[string]any{"provenance": map[string]any{"type": "user"}}}}}},
		{"type": "response_item", "payload": map[string]any{"type": "reasoning", "id": "r1", "summary": []any{map[string]any{"type": "summary_text", "text": "已保存的摘要"}}, "encrypted_content": "unreadable"}},
		{"type": "response_item", "payload": map[string]any{"type": "function_call_output", "output": "工具秘密"}},
		{"type": "response_item", "payload": map[string]any{"type": "message", "id": "a1", "role": "assistant", "phase": "final_answer", "content": []any{map[string]any{"type": "output_text", "text": "回答"}}}},
		{"type": "compacted", "payload": map[string]any{"replacement_history": []any{map[string]any{"role": "user", "content": "重放不要计数"}}}},
	}
	var result []byte
	for _, r := range records {
		b, e := json.Marshal(r)
		if e != nil {
			t.Fatal(e)
		}
		result = append(result, append(b, '\n')...)
	}
	return result
}

// TestCodexPlainCompressed 验证两种编码得到同样的原文，合并副本不会重复。
func TestCodexPlainCompressed(t *testing.T) {
	root := t.TempDir()
	plain := filepath.Join(root, "test.jsonl")
	compressed := plain + ".zst"
	data := codexFixture(t)
	if err := os.WriteFile(plain, data, 0600); err != nil {
		t.Fatal(err)
	}
	encoder, e := zstd.NewWriter(nil)
	if e != nil {
		t.Fatal(e)
	}
	defer encoder.Close()
	if err := os.WriteFile(compressed, encoder.EncodeAll(data, nil), 0600); err != nil {
		t.Fatal(err)
	}
	for _, paths := range [][]string{{plain}, {compressed}, {plain, compressed}} {
		got, err := readCodex(context.Background(), session{rawID: "s1", paths: paths})
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Turns) != 1 || len(got.Turns[0].Messages) != 3 {
			t.Fatalf("wrong transcript %+v", got)
		}
		if got.Turns[0].Messages[0].Content != "<system>这是用户代码</system>" || got.Turns[0].Messages[1].Type != "thinking" || got.Turns[0].Status != "complete" {
			t.Fatalf("wrong content %+v", got)
		}
	}
}

// TestCodexPartialTail 允许活动日志最后一条尚未写完，但拒绝中间损坏行。
func TestCodexPartialTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.jsonl")
	data := codexFixture(t)
	if err := os.WriteFile(path, append(data, []byte(`{"type":`)...), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readCodex(context.Background(), session{rawID: "s1", paths: []string{path}})
	if err != nil || len(got.Warnings) < 2 {
		t.Fatalf("partial: %+v %v", got, err)
	}
	if err := os.WriteFile(path, append(data, []byte("not json\n{}\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readCodex(context.Background(), session{rawID: "s1", paths: []string{path}}); err == nil {
		t.Fatal("corruption silently ignored")
	}
}
