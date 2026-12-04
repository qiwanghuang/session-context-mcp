# 依赖与上游参考

本项目独立编写，不导入或复制 Magpie 的 gateway 或 internal 包。参考了 Magpie 会话检索的接口思路，所有数据读取、过滤、游标与 MCP 入口均为本项目实现。

- 参考项目：[yetone/magpie](https://github.com/yetone/magpie)，核验版本提交 `8bb18dec0512b9710c6d3a0a570aee245d4e1f9c`，MIT 许可。
- [modelcontextprotocol/go-sdk](https://github.com/modelcontextprotocol/go-sdk) v1.9.0，MIT 许可，用于标准 MCP 协议。
- [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) v1.61.0，BSD 3 Clause 许可，用于纯 Go SQLite 只读访问；SQLite 本身为 public domain。
- [klauspost/compress](https://github.com/klauspost/compress) v1.18.3，BSD 3 Clause 许可，用于 zstd 解压。

所有直接与间接依赖版本锁定在 go.mod 和 go.sum。分发二进制时一并附上 THIRD_PARTY_LICENSES.txt，其中包含构建模块内的许可和通知文件。
