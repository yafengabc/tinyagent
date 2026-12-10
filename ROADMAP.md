# TinyAgent Roadmap

> 目标：在 `TinyAgent` 目录实现可运行的 tk9 GUI 编程 agent。
> 基线参考：`yafengabc/miniagent`（原仓库不改，按模块移植/重构）。
> 约束：纯 Go、无 cgo、无 Docker/容器依赖；默认 OpenCode Go，`MiniCPM5` 仅本地回退。

## 0. 决策快照

| 项 | 决定 |
|---|---|
| GUI | `modernc.org/tk9.0`，GUI 优先 |
| CLI | 保留 `ta` REPL / `-p` 一次性 |
| 模型 | 默认 `opencode-go/deepseek-v4.1-flash`；备用 `hy4-flash`；本地 `minicpm5-q4km` 32K |
| 脚本 | Lua（`gopher-lua`），full profile 才注入 |
| 上下文 | 32K–1M 可选（32K/64K/128K/256K/512K/1M）；md 记忆 |
| 会话 | `.agent/sessions/<id>/`，`--continue` |
| Token | 输入/输出/缓存/推理/上下文占用，GUI 状态栏 + `/usage` |
| 写盘 | 工具严格工作区 jail；程序状态例外；`--portable` 收拢 |
| bash | 审批 + 白名单 + best-effort；**不是沙箱，不接 Docker** |
| 提示词 | 中文，短提示 |

## 1. 阶段

### Phase 0 — 仓库与基线

- [x] `go.mod`，模块 `tinyagent`
- [x] 目录结构
- [x] 移植 miniagent 的 glob、grep、batch、SSE、usage、smartTrim 思路
- [x] `go test ./...` 可跑
- 验收：空项目能编译；基础单元测试通过。

### Phase 1 — 核心（无 GUI 也能用）

- [x] `internal/config`：providers、环境变量、OpenCode Go headers
- [x] `internal/llm`：SSE 流、tool_calls 聚合、usage/timings、重试
- [x] `internal/safe`：工作区 path jail、备份/撤销
- [x] `internal/diff`：紧凑 diff
- [x] `internal/tools`：read/write/edit/ls/glob/grep/bash/note/batch/done/lua
- [x] `internal/store`：sessions、usage.jsonl、md 记忆
- [x] `internal/agent`：循环、审批、事件、token 累计
- [x] `internal/ui/repl`：REPL、`-p`
- 验收：CLI 完成“读文件 → edit → bash test → 结论”；token 行正确。

### Phase 2 — tk9 GUI 垂直切片

- [x] 主窗口：工具栏 / 聊天区 / 输入区 / 状态栏
- [x] 流式文本、Markdown 渲染、工具卡片、diff 着色
- [x] 审批弹窗（允许/拒绝/本会话总是允许）
- [x] 停止按钮 / Esc
- [x] token 状态栏
- 验收：GUI 内完成一次完整修复任务。

### Phase 3 — 上下文、记忆、32K–1M

- [x] 三层 md 注入：global / project / AGENTS.md
- [x] 预算：32K–1M caps
- [x] 超限裁剪；纯代码事实摘要（文件/命令/错误）
- [x] 请求前预算检查；工具输出溢出到 `.agent/tmp`
- [x] 真实 usage 校准 token 估算；摘要写入独立 summary.md（不调用模型）
- [x] `--continue` 恢复会话与 usage
- [x] `/context`、`/usage`
- 验收：64K 长会话不超限；重启恢复。

### Phase 4 — 批量与 Lua

- [x] `batch` 完整安全策略（dry-run、delete 强制确认、防覆盖）
- [x] Lua 沙箱：fs/path/re/json，暂存写入
- [x] 批量 diff 确认
- [x] 工具 profile：core 10 个 / full 11 个
- 验收：批量替换示例可用；越权路径失败。

### Phase 5 — GUI 完善

- [x] 会话标签页 / 新建 / 继续 / 切换 / 右键重命名 / 删除；CLI `--session <id>`；GUI 记住上次工作区并重放历史；“选择目录”迁移当前会话/REPL `/cd`
- [x] 后台会话：切换/新建不停止旧会话，标签标记运行中/待审批/错误；恢复流式片段
- [x] 无进展检测：相同调用/相同错误 3 次警告、5 次重规划
- [x] 显式“压缩记忆”按钮；模型 reasoning 显示开关
- [x] 记忆面板（context/memory）
- [x] 设置（provider/model/context/approval 独立窗口）
- [x] 只读文件浏览 / 预览
- [x] 用量明细面板（点击状态栏）
- 验收：日常使用不依赖命令行。

### Phase 5.5 — 长任务最小版

- [x] `plan` / `todo_done` 工具
- [x] 外层 TODO 循环，自动继续，不逐步询问
- [x] 计划持久化到会话 state，`--continue` 可恢复
- [x] `--auto` / GUI“长任务”开关
- [x] 强制规划请求，先出计划再执行
- [x] 每个 TODO 的 verify 命令、失败重试、3 次后重新规划
- [x] 自动执行 acceptance 验收命令；自动去除描述文字、跳过非命令项
- [x] 工作区写入自动、危险 bash 拦截、500 轮/默认 8 小时上限（`TA_MAX_HOURS` 可调）
- [ ] 重启后自动继续未完成任务
- [ ] GUI TODO 进度面板

### Phase 5.6 — MCP 最小客户端

- [x] `mcp_servers` 配置，按需注入 `mcp_tools` / `mcp_call`
- [x] stdio JSON-RPC：initialize、tools/list、tools/call
- [x] 懒启动、按文件缓存由 server 自己维护
- [x] 结果走现有截断/落盘
- [ ] MCP 工具审批策略
- [ ] 资源/提示词/pagination

### Phase 5.7 — 联网搜索

- [x] `web_search`：Tavily / DuckDuckGo，`auto` 模式自动回退
- [x] `web_search` 增加 `claw` provider（claw-search.com，无需 key；当前服务证书过期/502）
- [x] `web_search` 增加 `metaso` provider（秘塔，`metaso_key`，返回 answer + references）
- [x] `web_search` 增加 `bing` provider（cn.bing.com HTML，无需 key；官方 API 已下线）
- [x] provider 支持逗号分隔回退链（按顺序尝试，缺 key 跳过）
- [x] `web_fetch`：HTML 转纯文本、限制大小、阻止本机/私有地址
- [x] 默认关闭，按需注入工具；搜索缓存 10 分钟
- [ ] 更多搜索源（Brave / SearXNG）
- [ ] 页面正文抽取质量与反爬处理

### Phase 5.8 — 只读 PTC

- [x] `lua` 暴露 `tools.read/grep/glob/ls/bash`（bash 仅只读）
- [x] 200 次调用上限、90 秒超时、单次结果 32K 截断
- [ ] 写操作 PTC（暂存 + 统一审批）
- [ ] requests/tool_calls 度量面板

### Phase 6 — 打磨与发布

- [x] 测试覆盖：jail、edit、SSE、usage、approval、Lua
- [x] 假 LLM 服务器端到端测试（agent + CLI）
- [x] 打包 `ta.exe` / `ta-gui.exe`
- [x] README、配置示例、故障排查
- [x] `go vet` / 最终回归
- 验收：`go test ./...`、`go vet`、Windows 双 exe 可运行。

## 2. 已验证

- `modernc.org/tk9.0 v1.80.2` Windows/amd64、`CGO_ENABLED=0` 构建成功。
- `ta.exe` / `ta-gui.exe` 约 18 MB；GUI 可启动，Tk 缓存已重定向到 `.agent/cache`。
- `go test ./...` 通过。
- 假 LLM 端到端：`ta -p` 完成 write 工具调用、输出 `ok`、写入文件、记录 2 次请求的 usage。
- `--continue` 测试恢复历史与 usage。
- Lua 暂存写入与越界拒绝测试通过。

## 3. 验收命令

```powershell
$env:CGO_ENABLED = "0"
go test ./...
go vet ./...
go build -trimpath -ldflags "-s -w" -o ta.exe ./cmd/ta
go build -trimpath -ldflags "-s -w -H=windowsgui" -o ta-gui.exe ./cmd/ta-gui
```

## 4. 进度记录

| 日期 | 阶段 | 状态 | 备注 |
|---|---|---|---|
| 2026-12-07 | 规划 | 完成 | PLAN.md v0.3 |
| 2026-12-08 | Phase 0-4 | 完成 | 核心/GUI/记忆/token/Lua 已实现 |
| 2026-12-08 | Phase 5 | 完成 | 会话列表/切换、记忆面板、设置窗、用量面板、只读文件浏览完成 |
| 2026-12-08 | 修复 | 完成 | 设置窗点“应用”崩溃（combobox 读取索引）；长任务上限改为默认 8 小时 |
| 2026-12-08 | 修复 | 完成 | 推理占满 max_tokens 导致空回复无限重试：空响应 3 次停止、同一 TODO 5 轮停止、加载时清理空回复/重复提示 |
| 2026-12-09 | 优化 | 完成 | 规划粒度收紧到单文件/单函数（约 50 行）；replan 保留已完成 TODO；edit 返回行数统计并对大块修改告警 |
| 2026-12-09 | 优化 | 完成 | 压缩改为纯代码事实摘要，不再让模型写 summary；压缩不产生额外模型请求 |
| 2026-12-09 | 功能 | 完成 | 只读 PTC：lua 可调用 tools.read/grep/glob/ls/bash（bash 仅只读） |
| 2026-12-09 | 功能 | 完成 | 可选联网搜索：Tavily / DuckDuckGo（auto 回退）、web_fetch HTML 转文本、SSRF 防护、搜索缓存 |
| 2026-12-08 | Phase 6 | 部分 | 测试与打包完成；vet/回归待做 |
