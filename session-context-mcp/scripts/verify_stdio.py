#!/usr/bin/env python3
"""通过真实 stdio 进程验收 MCP，只输出结构统计，不保存对话正文。"""

import json
import os
from pathlib import Path
import subprocess
import sys
import time


class Client:
    """最小同步 MCP 客户端，用独立协议实现验证 Go 服务的互操作。"""

    def __init__(self, binary, env=None):
        """启动被测程序，保留标准错误以验证不会混入协议输出。"""
        self.process = subprocess.Popen(
            [str(binary)], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
            stderr=subprocess.PIPE, text=True, env=env,
        )
        self.serial = 0
        result = self.call("initialize", {
            "protocolVersion": "2024-11-05", "capabilities": {},
            "clientInfo": {"name": "independent-stdio-verifier", "version": "1"},
        })
        assert result["serverInfo"]["name"] == "session-context-mcp", result
        self.notify("notifications/initialized", {})

    def notify(self, method, params):
        """发送无需返回值的 MCP 通知。"""
        self.process.stdin.write(json.dumps({"jsonrpc": "2.0", "method": method, "params": params}) + "\n")
        self.process.stdin.flush()

    def call(self, method, params):
        """按请求 ID 等待响应，拒绝非 JSON 输出及协议错误。"""
        self.serial += 1
        self.process.stdin.write(json.dumps({"jsonrpc": "2.0", "id": self.serial, "method": method, "params": params}) + "\n")
        self.process.stdin.flush()
        while True:
            line = self.process.stdout.readline()
            if not line:
                raise RuntimeError("MCP 提前退出: " + self.process.stderr.read())
            response = json.loads(line)
            if response.get("id") == self.serial:
                if "error" in response:
                    raise RuntimeError(response["error"])
                return response["result"]

    def tool(self, name, args):
        """调用工具并同时检查结构化结果和兼容旧客户端的正文结果。"""
        response = self.call("tools/call", {"name": name, "arguments": args})
        if response.get("isError"):
            raise RuntimeError(response)
        result = response.get("structuredContent")
        if result is None:
            result = json.loads(response["content"][0]["text"])
        return result

    def close(self):
        """关闭输入并确认进程正常退出及没有额外错误输出。"""
        self.process.stdin.close()
        self.process.wait(timeout=10)
        error = self.process.stderr.read()
        assert self.process.returncode == 0, error
        assert not error, error


def read_complete(client, session_id):
    """读完默认窗口，按消息 ID 和字节偏移检查续读连续性。"""
    result = client.tool("read_session", {"session_id": session_id})
    first = result
    messages = {}
    kinds = {}
    pages = 0
    while True:
        pages += 1
        for turn in result["turns"]:
            for message in turn["messages"]:
                key = message["message_id"]
                previous = messages.get(key, "")
                assert len(previous.encode()) == message["offset"], key
                messages[key] = previous + message["content"]
                assert message["speaker"] in ("user", "assistant")
                assert message["type"] in ("text", "thinking")
                kinds[message["type"]] = kinds.get(message["type"], 0) + 1
        if result["window_complete"]:
            break
        assert pages < 500, "续读未前进"
        result = client.tool("read_session", {"session_id": session_id, "continuation": result["continuation"]})
    return {
        "session_id": first["session"]["session_id"], "name": first["session"]["name"],
        "selected_turns": first["selected_turns"], "pages": pages,
        "unique_messages": len(messages), "content_kinds": kinds,
        "project_id": first["session"]["project_id"], "warnings": first.get("warnings", []),
    }


def main():
    """验收指定的三个真实会话及跨来源筛选，报告不含正文。"""
    root = Path(__file__).resolve().parents[1]
    client = Client(root / "bin/session-context-mcp")
    start = time.monotonic()
    try:
        tools = client.call("tools/list", {})["tools"]
        assert {t["name"] for t in tools} == {"search_sessions", "read_session"}
        print(json.dumps({"tools": [t["name"] for t in tools]}, ensure_ascii=False))
        summaries = []
        for session_id in [
            "sess_262bf033-b06d-4d88-b3bc-51b86f966e38",
            "sess_5f265601-552a-416e-85ae-66e37e6e4624",
            "codex:01a2074f-b497-7ad1-b305-535c42f8a691",
        ]:
            summary = read_complete(client, session_id)
            summaries.append(summary)
            print(json.dumps(summary, ensure_ascii=False), flush=True)
        assert summaries[0]["selected_turns"] >= 5
        assert summaries[1]["selected_turns"] >= 4
        assert len({s["project_id"] for s in summaries}) == 1, "同仓库未合并"
        for agent, query in [("zcode", "TM-180"), ("codex", "开发 2026-11-16（6）")]:
            result = client.tool("search_sessions", {"agent": agent, "project": "teammate", "query": query})
            assert result["sessions"], (agent, query, result)
            assert all(s["agent"] == agent for s in result["sessions"])
            print(json.dumps({"search": agent, "matches": len(result["sessions"]), "warnings": result.get("warnings", [])}, ensure_ascii=False))
        for turns in [0, 101, 1.5]:
            response = client.call("tools/call", {"name": "read_session", "arguments": {"session_id": "zcode:sess_262bf033-b06d-4d88-b3bc-51b86f966e38", "turns": turns}})
            assert response.get("isError"), response
        print(json.dumps({"status": "passed", "elapsed_seconds": round(time.monotonic() - start, 2)}, ensure_ascii=False))
    finally:
        client.close()


if __name__ == "__main__":
    main()
