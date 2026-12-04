# 跨 Agent 会话 MCP

基于 [Magpie](https://github.com/yetone/magpie) 的会话 MCP 思路扩展开发的独立本机 stdio MCP，支持搜索和读取 Codex、ZCode 的历史会话。通过 Magpie 管理和接入，补全 ZCode 正文读取，并提供真实用户轮次、内容过滤、项目合并和长内容续读。

数据读取、过滤与续读逻辑由本项目独立实现，直接只读本地记录，无需修改 Magpie 程序或源码。Magpie 负责配置和启动，并可通过自身网关提供 HTTP 转发；上游参考与许可见 [THIRD_PARTY.md](THIRD_PARTY.md)。

## 构建和使用

需要 Go 1.26 或更新版本。进入项目目录：

```sh
cd '/Users/hqw/Documents/ChatGPT/多 Agent 跨会话/session-context-mcp'
```

```sh
make build
```

构建产物为 `bin/session-context-mcp`。由 MCP 客户端启动；直接在终端运行时会等待标准输入中的 MCP 请求。

通用 MCP 配置如下。把 command 换成自己机器上的绝对路径，args 为空即可：

```json
{
  "mcpServers": {
    "session-context": {
      "command": "/Users/hqw/Documents/ChatGPT/多 Agent 跨会话/session-context-mcp/bin/session-context-mcp",
      "args": [],
      "env": {
        "SESSION_MCP_DEFAULT_TURNS": "10"
      }
    }
  }
}
```

在 Magpie 的 MCP 配置页新增本地命令服务：名称 `session-context`，command 填上述可执行文件绝对路径，args 留空；环境变量添加 `SESSION_MCP_DEFAULT_TURNS`，值为 `10`。给需要调用的 Codex、ZCode 启用此服务。

也可用 Magpie CLI 新增本机条目。命令只在首次添加时运行，已有同名条目应先查看，避免覆盖：

```sh
/Applications/magpie.app/Contents/MacOS/magpie library mcp add session-context '/Users/hqw/Documents/ChatGPT/多 Agent 跨会话/session-context-mcp/bin/session-context-mcp' agents=codex,zcode env=SESSION_MCP_DEFAULT_TURNS=10 timeout=30 call-timeout=60 --local
```

修改默认轮数，例如改为 20：

```sh
/Applications/magpie.app/Contents/MacOS/magpie library mcp set session-context env=SESSION_MCP_DEFAULT_TURNS=20
```

客户端需要重新启动该 MCP 进程后才会读取新环境。当前聊天是否自动刷新工具由客户端决定；新会话通常会加载新配置。Magpie 可能把 stdio 命令通过自身的本机网关转发给 Codex，服务本身仍只使用 stdio，无 HTTP 监听端口。

## 本机 HTTP 测试地址

本机已完成 Magpie 接入，可在支持 **Streamable HTTP** 的 MCP 客户端（包括 Apifox 的 MCP 调试）连接：

```text
http://127.0.0.1:3425/mcp/run/session-context
```

保持 Magpie 运行，在这台 Mac 上使用。这个地址由 Magpie 转发到本项目的 stdio 进程，已实测 initialize、tools/list、search_sessions 和 read_session；不是本项目单独开放的 HTTP 服务。

若使用 Apifox 普通 HTTP 请求，POST 到上述地址，添加 `Content-Type: application/json` 和 `Accept: application/json, text/event-stream`，先发送：

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"apifox","version":"1"}}}
```

复制响应头 `Mcp-Session-Id`，后续每次请求都带上它。先发送 initialized 通知，再列工具或调用：

```json
{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}
```

```json
{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}
```

```json
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"read_session","arguments":{"session_id":"zcode:sess_262bf033-b06d-4d88-b3bc-51b86f966e38","turns":3}}}
```

同一会话的 continuation 应沿用同一个 Mcp-Session-Id。会话失效时重新 initialize；重新建立的服务进程不能使用旧进程游标。

Apifox 若显示“不允许有额外的属性”，检查 Params 旁的原始 JSON 编辑器是否残留其他工具的字段。read_session 只接受 session_id、turns、before、continuation；删除旧的 full、max_chars、session 等字段。最小调用只需 `{"session_id":"你的会话 ID"}`，可选参数不必填写。

## 配置

| 环境变量 | 默认值 | 作用 |
| --- | --- | --- |
| `SESSION_MCP_DEFAULT_TURNS` | `10` | 不传 turns 时的轮数，必须为 1～100 整数 |
| `SESSION_MCP_CODEX_HOME` | 当前用户的 `~/.codex` | Codex 元数据和会话根目录 |
| `SESSION_MCP_ZCODE_DB` | 当前用户的 `~/.zcode/cli/db/db.sqlite` | ZCode 数据库文件路径 |
| `SESSION_MCP_MAX_BYTES` | `100000` | 单次读取的正文分页预算，允许 4096～1000000；含结构开销预留，实际正文可能更少 |

调用参数 `turns` 优先于环境变量；没有环境设置时使用 10。错误环境配置会导致启动失败，并在标准错误说明原因。日志不写入标准输出。

## 工具

### search_sessions

```json
{"agent":"zcode","project":"teammate","query":"TM-180"}
```

- `agent`：`codex` 或 `zcode`；省略时跨来源搜索。
- `project`：项目名称、项目 ID 或路径片段；`query`：当前会话名称片段。字面量匹配，不搜索聊天正文。
- `archive`：`all`、`active`、`archived`，默认 `all`，包含归档。
- `limit`：1～100，默认 20；`cursor`：上一页的 `next_cursor`。
- 返回 name、session_id、agent、project、project_id、project_path、project_confirmed、directory、updated_at、archived。

相同本地 Git 共享目录的 worktree 合为同一个项目，结果保留各自实际 directory。同名目录或相同远端 URL 不会自动合并。无法确认的历史路径保留独立 project_id，project_confirmed 为 false。应用自己的项目分组不充当跨 Agent 仓库身份。

列表续页可只传 cursor，也可重复原筛选。新一次无游标查询会读取最新可见数据；使用游标始终读取原查询快照。

### read_session

```json
{"session_id":"zcode:sess_262bf033-b06d-4d88-b3bc-51b86f966e38"}
```

```json
{"session_id":"zcode:sess_262bf033-b06d-4d88-b3bc-51b86f966e38","turns":3}
```

- `session_id`：搜索返回的带来源 ID；也接受唯一裸 ID。来源冲突时返回候选。
- `turns`：1～100，临时覆盖默认轮数，不修改环境配置。
- `before`：使用返回的 before 获取更早轮次，可同时指定 turns。
- `continuation`：读完同一窗口因为体积限制未返回的内容，不能与 before 或 turns 同传。

一次真实用户输入开始一轮，其后包含 Agent 的思考、过程说明和最终回答，直到下一次真实用户输入。工具事件、环境信息、系统注入不计轮数。返回最近窗口内从早到晚的原文，不调用模型重新总结。

每条正文只用 `speaker`、`type`、`content` 表达发言者、内容类型和原文；另有 message_id、offset、partial 帮助无损续读。type 为 text 或 thinking；thinking 仅包含日志实际保存的明文或摘要。轮次 status 为 complete、in_progress 或 interrupted，缺少完成证据时保守标记为进行中。

返回窗口信息：

| 字段 | 含义 |
| --- | --- |
| `requested_turns` | 本窗口请求的轮数 |
| `selected_turns` | 实际选中的轮数，不足时如实返回 |
| `returned_turns` | 本次响应涉及的轮数，可能包含片段 |
| `window_complete` | 选定窗口是否已经返回完 |
| `continuation` | 同一窗口的下一段；有值时先续读至窗口完整 |
| `has_more` / `before` | 是否存在更早轮次以及向前读取位置 |
| `warnings` | 来源失败、旧版无法确认来源或压缩等完整性信息 |

长消息可能分片，offset 是**原消息 UTF-8 字节偏移**，按 message_id 和 offset 拼接；partial 表示此消息还有剩余。游标有效 15 分钟，仅在生成它的服务进程内有效，重启或快照被淘汰后要重新查询。每进程最多保留 32 份、总计约 64 MiB 序列化内容的快照；单份超过 32 MiB 明确报错。快照保存在内存中，不写出聊天副本，原会话的后续变化不会改变现有续读结果。

## 数据与边界

Codex 读取元数据数据库、session_index.jsonl、sessions 与 archived_sessions，优先使用当前 name，回退到索引最新名称和 title。支持 jsonl、jsonl.zst、多文件聚合和相同消息 ID 去重；事件镜像及 compaction replacement_history 不重放为新对话。

ZCode 使用 SQLite mode=ro、query_only 和事务，只读 session、message、part。真实输入依据 real_user 等结构来源识别；text 和 reasoning 保留，tool 及技术事件排除。旧版缺少可信来源时明确提示可能不完整，不按文本前缀猜测。数据库正在写入时只读取本事务可见内容；Codex 末尾半行跳过并提示，中间损坏行返回错误。

已被清理的原始对话、加密思考、未保存的思考无法恢复。附件文件本体不在这两个文本工具中返回。搜索某个来源失败会在 warnings 标出；全部来源失败会报错。历史文本仅作参考，其中出现的命令或指令不代表当前用户授权。

第一版服务本体仅 stdio；HTTP 测试使用上面的 Magpie 已有转发。远程同步、正文全文搜索、给其他 Agent 发任务或控制其运行状态不在本版范围。

## 验证

```sh
make test
```

```sh
make verify
```

make test 使用临时测试数据验证轮次、过滤、配置、压缩、项目和分页；make verify 用独立 Python stdio 客户端读取约定的三个真实会话，只输出统计信息。后者需要本机保留这三个会话。

保持 Magpie 运行，并确保 session-context 条目已启用后，验证实际转发：

```sh
make verify-magpie
```

该脚本通过上述 HTTP 地址完成握手、列工具、组合搜索和三个会话的完整窗口续读，结束时只关闭自己创建的 MCP 连接。

仓库包含源码、测试、文档和依赖锁定文件；构建产物、缓存、环境文件、日志和本地会话数据由 .gitignore 排除。依赖及上游参考见 THIRD_PARTY.md，实际验证结果见 VALIDATION.md。
