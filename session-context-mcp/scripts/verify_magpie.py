#!/usr/bin/env python3
"""通过 Magpie 现有转发验收 stdio 服务，只输出统计，不保存对话正文。"""

import json
import time
import urllib.request

from verify_stdio import Client, read_complete


class MagpieClient(Client):
    """复用工具结果检查，通过 Magpie 的本机 MCP 转发发送请求。"""

    def __init__(self):
        """初始化独立的 MCP 连接，保留网关返回的会话标识。"""
        self.url = "http://127.0.0.1:3425/mcp/run/session-context"
        self.session = None
        self.serial = 0
        result = self.call("initialize", {
            "protocolVersion": "2024-11-05", "capabilities": {},
            "clientInfo": {"name": "independent-magpie-verifier", "version": "1"},
        })
        assert result["serverInfo"]["name"] == "session-context-mcp", result
        assert self.session, "Magpie 未返回 Mcp-Session-Id"
        self.notify("notifications/initialized", {})

    def send(self, payload):
        """发送 JSON-RPC，兼容普通 JSON 和 SSE 包装，不打印工具正文。"""
        headers = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
        if self.session:
            headers["Mcp-Session-Id"] = self.session
        request = urllib.request.Request(self.url, json.dumps(payload).encode(), headers=headers)
        with urllib.request.urlopen(request, timeout=60) as response:
            self.session = response.headers.get("Mcp-Session-Id", self.session)
            raw = response.read().decode()
            if not raw.strip():
                return None
            if response.headers.get_content_type() == "text/event-stream":
                for event in raw.replace("\r\n", "\n").split("\n\n"):
                    data = "\n".join(line[5:].lstrip() for line in event.splitlines() if line.startswith("data:"))
                    if data:
                        item = json.loads(data)
                        if item.get("id") == payload.get("id"):
                            return item
                raise RuntimeError("SSE 中没有对应请求的响应")
            return json.loads(raw)

    def call(self, method, params):
        """按请求标识检查协议响应，协议错误直接停止验收。"""
        self.serial += 1
        response = self.send({"jsonrpc": "2.0", "id": self.serial, "method": method, "params": params})
        assert response is not None and response.get("id") == self.serial, "响应 ID 不匹配"
        if "error" in response:
            raise RuntimeError(response["error"])
        return response["result"]

    def notify(self, method, params):
        """发送 initialized 通知，不把无响应视为错误。"""
        self.send({"jsonrpc": "2.0", "method": method, "params": params})

    def close(self):
        """只关闭本脚本创建的网关连接，不停止 Magpie 或用户的 Agent。"""
        if self.session:
            request = urllib.request.Request(self.url, method="DELETE", headers={"Mcp-Session-Id": self.session})
            with urllib.request.urlopen(request, timeout=10) as response:
                assert response.status in (200, 202, 204), response.status


def main():
    """验收 Magpie 列工具、组合搜索和三个真实会话的完整窗口续读。"""
    start = time.monotonic()
    client = MagpieClient()
    try:
        tools = client.call("tools/list", {})["tools"]
        assert {item["name"] for item in tools} == {"search_sessions", "read_session"}
        print(json.dumps({"transport": "magpie-forwarding-to-stdio", "tools": [item["name"] for item in tools]}, ensure_ascii=False))
        summaries = []
        for session_id in [
            "zcode:sess_262bf033-b06d-4d88-b3bc-51b86f966e38",
            "zcode:sess_5f265601-552a-416e-85ae-66e37e6e4624",
            "codex:01a2074f-b497-7ad1-b305-535c42f8a691",
        ]:
            summary = read_complete(client, session_id)
            summaries.append(summary)
            print(json.dumps(summary, ensure_ascii=False), flush=True)
        assert len({item["project_id"] for item in summaries}) == 1, "同仓库未合并"
        for agent, query in [("zcode", "TM-180"), ("codex", "开发 2026-11-16（6）")]:
            result = client.tool("search_sessions", {"agent": agent, "project": "teammate", "query": query})
            assert result["sessions"] and all(item["agent"] == agent for item in result["sessions"])
            print(json.dumps({"search": agent, "matches": len(result["sessions"]), "warnings": result.get("warnings", [])}, ensure_ascii=False))
        print(json.dumps({"status": "passed", "elapsed_seconds": round(time.monotonic() - start, 2)}, ensure_ascii=False))
    finally:
        client.close()


if __name__ == "__main__":
    main()
