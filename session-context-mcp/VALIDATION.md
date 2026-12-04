# 本机验收记录

验收日期：2026-12-03（Asia/Shanghai）。独立源码、Mac arm64 可执行文件及 Magpie 的 `session-context` 条目已完成。本记录只包含统计和配置位置，不保存会话正文副本。

## 环境与版本

- Go：`go1.26.9 darwin/arm64`，项目要求 Go 1.26 或更新版本。
- Magpie：`0.1.5235`。
- MCP SDK：`github.com/modelcontextprotocol/go-sdk v1.9.0`。
- SQLite：`modernc.org/sqlite v1.61.0`。
- zstd：`github.com/klauspost/compress v1.18.3`。
- 构建产物：`bin/session-context-mcp`，Mach-O 64-bit arm64。

## 自动检查

| 检查 | 结果与覆盖 |
| --- | --- |
| `make test` | `go test -race ./...` 通过；`go vet ./...` 通过 |
| `make verify` | 构建成功；独立 Python stdio 客户端完成 initialize、tools/list、tools/call，三个真实会话均读完默认窗口 |
| `make verify-magpie` | 通过 Magpie HTTP 转发完成握手、列工具、跨来源组合搜索及三个会话的完整窗口续读，约 1.29 秒 |
| Apifox 实际界面 | 清除原始 JSON 中残留的 full、max_chars、session 后，参数校验提示消失；实际 tools/call 成功读取 TM-181-ok，返回 5 轮 |
| 内容过滤 | 测试数据验证工具事件、运行时注入不返回，用户贴出的 AGENTS.md 和 XML 原文保留，明文思考保留 |
| 轮数与配置 | 超过 10 轮的测试样本验证默认 10、默认值改为 20、调用参数 3 优先；1/100 有效；0/101/非整数拒绝；环境变量单独验证范围 |
| 分页和快照 | 前翻轮次、Unicode 长消息无损拼接、原数据后续变更不改变既有快照、列表分页稳定、过期及跨会话游标拒绝 |
| 数据与项目 | jsonl/zstd 解析一致、副本去重、上下文压缩提示、同仓库 worktree 合并、同名不同仓库分开、默认包含归档 |
| 错误与只读 | 只读连接拒绝 DELETE；数据库独占锁、缺来源、旧记录缺序号、半写入末尾、中间损坏行及无效 ID 均有验证 |
| 函数注释 | Go 顶层函数及匿名回调有中文注释，Python 函数有说明；核对与当前实现一致 |

## 三个真实会话

以下结果在独立 stdio 客户端和 Magpie 转发两条路径中一致。正文片段数量按 message_id 去重；分片续读可能使响应中的 text/thinking 片段计数大于唯一消息数。

| 来源与会话 | 真实用户轮数 | 唯一正文片段 | 完整窗口页数 |
| --- | --- | --- | --- |
| ZCode：`TM-180-ok`，`sess_262bf033-b06d-4d88-b3bc-51b86f966e38` | 5 | 102 | 1 |
| ZCode：`TM-179-待决定`，`sess_5f265601-552a-416e-85ae-66e37e6e4624` | 4 | 28 | 1 |
| Codex：`开发 2026-11-16（6）-development/long-memory-context-2026-1…`，`01a2074f-b497-7ad1-b305-535c42f8a691` | 2 | 260 | 3 |

ZCode 第一条返回 28 个 text、74 个 thinking 片段；第二条返回 14 个 text、14 个 thinking 片段。Codex 三页合计 32 个 text、230 个 thinking 响应片段，含跨页拆分；结果明确提示该会话发生过上下文压缩，不把替换摘要重放为新对话。

Codex 的 AGENTS 与环境运行时记录不算真实用户输入。三个会话均少于默认 10 轮，因此如实返回全部可确认轮次；默认最近 10 轮的行为由超过 10 轮的测试样本验证。

三个会话均归入 `git:7413e515ef1980c87b186d44`，对应共享 Git 目录 `/Users/hqw/codes/projects/ogcloud/teammate/.git`，保留每个会话各自的实际工作目录。

组合搜索 `agent=zcode, project=teammate, query=TM-180` 与 `agent=codex, project=teammate, query=开发 2026-11-16（6）` 各找到一条目标记录。

## Magpie 接入

新增独立条目 `session-context`，给 Codex、ZCode 启用，默认环境为 `SESSION_MCP_DEFAULT_TURNS=10`。原 `magpie-sessions` 保留。Magpie 界面实际显示“2 个工具”，分别为本项目的 search_sessions 和 read_session。

本项目只实现 stdio。Magpie 为 Codex 提供其已有的转发地址，已完成真实调用验证：

```text
http://127.0.0.1:3425/mcp/run/session-context
```

客户端选择 Streamable HTTP；Apifox 普通 HTTP 调用步骤见 README。ZCode 配置直接使用 stdio。测试脚本结束仅关闭自己创建的 MCP 连接，没有暂停正在工作的 Agent，也没有重启 Magpie。

实际新增配置位置：

- `/Applications/data/library.json`：独立资源库条目。
- `/Users/hqw/.codex/config.toml`：`mcp_servers.session-context`，由 Magpie 写入转发地址。
- `/Users/hqw/.zcode/cli/config.json`：`mcp.servers.session-context`，本地 stdio 命令。

Magpie 写配置前生成备份：`/Applications/data/backups/2026-12-03_18-46-21.332`。CLI 首次新增后，运行中的 Magpie 转发缓存尚未更新；已在界面原值保存条目刷新，随后实测转发成功。

## 验证边界

已验证解析、构建、独立 MCP 协议、Magpie 界面加载和网关实际工具调用。未向 Codex 或 ZCode 模型发送新任务来验证它们自主选择工具；当前聊天是否自动刷新新工具由各客户端决定。

只验证本机当前格式及测试覆盖的兼容分支。未来 Codex/ZCode 更改存储格式可能需要更新适配器；来源不明确的旧记录保守排除并提示。已删除的原始记录、加密思考及未保存内容无法恢复，附件文件本体不在文本结果中返回。

游标基于进程内只读快照，15 分钟过期；重启或快照淘汰后失效。单份快照最大 32 MiB（对完整解析历史计量），进程内最多 32 份且总计约 64 MiB 序列化内容；超过限制明确报错。

没有修改 Magpie 程序或源码，没有替换其内置 MCP，没有向原始会话文件或数据库执行写入。2026-12-03 验收结束时，项目尚未提交、推送或创建 PR；后续仓库发布按用户授权单独进行。
