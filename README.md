# 跨 Agent 会话 MCP

基于 [Magpie](https://github.com/yetone/magpie) 的会话 MCP 思路扩展开发的独立本机服务，用于搜索和读取 Codex、ZCode 的历史会话，让当前 Agent 获取其他会话的上下文。直接只读本地记录，通过 Magpie 管理和接入。

本项目在 Magpie 会话检索思路上补全 ZCode 正文读取，并提供按真实用户轮次读取、内容过滤、项目合并和长内容续读。检索与读取逻辑独立实现，无需修改 Magpie 程序或源码；Magpie 负责服务配置、启动以及可选的 HTTP 转发。

- `search_sessions`：按 Agent、项目、会话名称组合搜索，返回名称和 session_id，默认包含归档。
- `read_session`：默认读取最近 10 个真实用户轮次，环境变量可配置，调用参数可临时覆盖为 1～100。
- 保留发言者、正文和已保存的明文思考，过滤工具事件与自动注入，长内容支持续读。
- 同一 Git 仓库的不同 worktree 合为一个项目，同时保留实际工作目录。

实现代码位于 [session-context-mcp](session-context-mcp/)。详细配置与 Apifox 测试见[使用说明](session-context-mcp/README.md)，本机实际测试见[验收记录](session-context-mcp/VALIDATION.md)，依赖许可见[第三方说明](session-context-mcp/THIRD_PARTY.md)。

## 构建

需要 Go 1.26 或更新版本。

```sh
git clone https://github.com/qiwanghuang/session-context-mcp.git
```

```sh
cd session-context-mcp/session-context-mcp
```

```sh
make build
```

产物为当前目录下的 `bin/session-context-mcp`。在 MCP 客户端配置中填写它的绝对路径，环境变量 `SESSION_MCP_DEFAULT_TURNS=10`，由客户端启动。数据路径默认从当前用户的 `~/.codex`、`~/.zcode/cli/db/db.sqlite` 定位，可通过环境变量覆盖。

## 验证

```sh
make test
```

`make test` 使用独立临时数据执行测试与静态检查。`make verify` 和 `make verify-magpie` 则依赖验收记录中指定的本机会话，其他机器需要替换为自己的会话 ID。

服务本体使用 stdio（进程输入输出）。Magpie 可通过自身网关转发为 Streamable HTTP，具体地址与步骤见使用说明。已删除原始内容、加密或未保存的思考无法恢复。

仓库只包含源码、测试、文档和依赖锁定文件；`.gitignore` 排除二进制、缓存、环境文件、日志和本地会话数据。
