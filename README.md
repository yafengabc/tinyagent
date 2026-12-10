# TinyAgent

极简 Go 编程 agent：tk9 GUI + 命令行 REPL，工具自写，工作区写盘隔离，支持 32K–1M 上下文与 token 统计。

> 设计文档：`PLAN.md` · 实施路线：`ROADMAP.md`
> 参考基线：`yafengabc/miniagent`（协议、工具、压缩思路）

## 当前能力

- **GUI**：tk9 原生窗口，默认最大化、工具栏一排；流式输出、Markdown 渲染、工具卡片、diff、审批、停止、token 状态栏、会话标签页、设置窗、记忆编辑、只读文件浏览、用量面板。
- **CLI**：REPL 与 `-p` 一次性模式。
- **模型**：OpenCode Go（默认 `deepseek-v4.1-flash`），也支持任意 OpenAI 兼容端点；本地 MiniCPM5 可作回退。
- **工具**：`read/write/edit/ls/glob/grep/bash/batch/note/done/lua`；可选 MCP stdio 客户端（`mcp_tools` / `mcp_call`）和联网搜索（`web_search` / `web_fetch`）。
- **上下文**：32K–1M 预算（32K/64K/128K/256K/512K/1M）、历史裁剪、摘要压缩写回 `.agent/context.md`。
- **会话**：`.agent/sessions/<id>/`，`--continue` 恢复历史与 token 累计。
- **记忆**：项目 `.agent/context.md`、全局 `~/.tinyagent/memory.md`、仓库 `AGENTS.md`。
- **安全**：文件工具严格工作区 jail；写前 diff + 备份；bash 审批；**不是沙箱，不接 Docker**。

## 构建

```powershell
$env:CGO_ENABLED = "0"

go build -trimpath -ldflags "-s -w" -o ta.exe ./cmd/ta
go build -trimpath -ldflags "-s -w -H=windowsgui" -o ta-gui.exe ./cmd/ta-gui
```

- `ta.exe`：控制台 REPL；加 `--gui` 打开窗口。
- `ta-gui.exe`：无控制台窗口，默认 GUI。
- 依赖：Go 1.24+、`modernc.org/tk9.0`、`gopher-lua`，不需要安装 Tcl/Tk。

## 配置 Key

不要把 key 写进仓库或发给别人。只放本机环境变量：

```powershell
$env:OPENCODE_API_KEY = "oc_sk_..."
# 永久（新终端生效）：
setx OPENCODE_API_KEY "oc_sk_..."
```

GUI 只显示是否检测到 key，不显示明文。聊天/截图里出现过的 key 请立即撤销重发。

也可以写进 `~/.tinyagent/config.json` 的 `providers.opencode-go.api_key` 字段（明文，且优先于环境变量）；适合本机使用，但不要提交到仓库或分享。若要改回环境变量，删除 `api_key` 字段即可。

## 快速开始

```powershell
cd D:\Projects\your-project

# GUI（默认恢复上次工作区和最近有消息的会话）
D:\path\to\ta-gui.exe

# 强制新会话
D:\path\to\ta-gui.exe --new

# 或控制台
D:\path\to\ta.exe

# 一次性
D:\path\to\ta.exe -p "读一下 cmd/server/main.go，说明启动流程"

# 继续当前工作区最近会话
D:\path\to\ta.exe --continue

# 打开指定会话
D:\path\to\ta.exe --session 20261208-002304-1d8828

# 指定工作目录
D:\path\to\ta-gui.exe --dir D:\Projects\another-project
```

GUI 顶部用标签页展示会话，点击切换；“+ 新会话”新建；右键标签可重命名或删除。切换标签或新建会话**不会停止旧会话**：旧会话在后台继续运行，标签会显示 `▶`；需要审批或后台出错时显示 `!`。切回后台会话会恢复已完成历史、当前流式片段和后台错误。工具栏“选择目录”会把**当前会话**迁移到新工作目录，不新建会话；`/cd DIR` 在 REPL 里做同样的事。会话和记忆按工作区存放在 `.agent/` 下。

工具栏的“压缩记忆”可手动把早期对话做结构化摘要写入会话的 `summary.md`；“推理: 开/关”控制是否显示模型的 reasoning 内容。

首次运行会在工作区创建：

```
.agent/
  context.md          # 项目记忆（agent 维护）
  sessions/<id>/      # meta.json / state.json / usage.jsonl / messages.jsonl
  backups/            # 写入前备份
  tmp/                # 工具输出溢出
  cache/              # tk9 运行时缓存（尽量收进工作区）
```

`--init` 会生成配置与 `.agent/context.md`：

```powershell
ta.exe --portable --dir . --init
```

## 模型

### OpenCode Go（默认）

配置默认值：

```json
{
  "default": "opencode-go",
  "providers": {
    "opencode-go": {
      "base_url": "https://opencode.ai/inference/go/openai/v1",
      "models_url": "https://opencode.ai/inference/go/v1/models",
      "model": "deepseek-v4.1-flash",
      "api_key_env": "OPENCODE_API_KEY",
      "context_window": 131072,
      "max_tokens": 8192
    }
  }
}
```

客户端会自动带：

```
Authorization: Bearer <key>
x-opencode-session: <会话 UUID>
User-Agent: TinyAgent/0.1
```

GUI 工具栏点模型名可切换 `deepseek-v4.1-flash` / `hy4-flash` / `deepseek-v4-pro`；也可在配置里改成账号实际可用的模型 ID。

> 公开模型列表里 `hy4-flash` 是付费模型；免费 Chat Completions 模型以 `/models` 实际返回为准。

### 本地 MiniCPM5

```json
"local": {
  "base_url": "http://127.0.0.1:11434/v1",
  "model": "minicpm5-q4km",
  "context_window": 32768,
  "max_tokens": 2048,
  "temperature": 0.1
}
```

本地默认 32K / 2K，优先速度；需要长上下文时在 GUI 点 `ctx` 切到 64K/128K/256K/512K/1M，或在配置里改。默认仍走 OpenCode Go，本地只作离线/隐私回退。

## Token 统计

每次请求、摘要请求都会记账：

- 输入 `prompt_tokens`
- 输出 `completion_tokens`
- 缓存 `cached_tokens`
- 推理 `reasoning_tokens`
- 请求数、上下文占用

GUI 状态栏：

```
ctx 12.3K/64K (19.2%) · in 45.2K · out 3.1K · cache 61% · approval edits
```

点击状态栏打开用量面板；REPL 用 `/usage` 或 `/context`。

- **上下文占用** = 最近一次请求的 prompt + completion。
- **计费输入** = 各次请求 prompt 之和，包含每步重复发送的前缀。
- provider 不返回 usage 时用本地估算，并标记估算。
- 本地 llama.cpp 的 `prompt_n` 可能只含新处理 token，不能当上下文大小。

## 会话与记忆

- GUI 启动默认恢复上次工作区，并打开最近一个有消息的会话，历史会自动重放；`--new` 强制新会话。
- 设置窗修改 provider / 模型 / 上下文 / 审批后立即保存到 `config.json`；当前会话正在运行时不允许修改，先停止再改，避免并发替换客户端和工具表。
- `--continue` 恢复当前工作区最近会话；`/new` 开新会话。
- 项目记忆：`.agent/context.md`，`note(scope=project)` 写入。
- 全局记忆：`~/.tinyagent/memory.md`，`note(scope=global)` 写入。
- 仓库说明：`AGENTS.md`，由人维护，自动注入。
- 上下文压缩只用程序提取的事实：文件、命令、错误；不再调用模型写摘要。
- 压缩在请求前和工具 step 后检查；事实摘要写入 `.agent/sessions/<id>/summary.md` 并随会话 state 注入，不重复放进历史。
- 早期原文保留在 `messages.jsonl`，需要细节时用 grep/read 回读。
- 超过单条工具输出上限时，完整内容落盘到 `.agent/tmp/`，模型只收到头尾和文件路径。
- 用 API 返回的真实 `prompt_tokens` 动态校准本地 token 估算比例。

## Markdown 渲染

GUI 使用 Tk Text 的 tag 渲染 Markdown：

- 标题 `#/##/###`、粗体、斜体、删除线、行内代码
- 围栏代码块（等宽字体 + 背景，不做语法高亮）
- 无序/有序列表、引用、水平线
- 表格按等宽文本显示
- `[文本](http/https/mailto)` 可点击，用系统浏览器打开
- 不支持图片、复杂嵌套 Markdown

流式生成时先显示纯文本，消息结束后自动替换为渲染后的版本。新会话历史重放也会重新渲染。

## 长任务模式

GUI 工具栏“长任务”或 CLI `--auto` 开启后：

- 先用独立规划请求生成 `goal / acceptance / todos`，不直接开干。
- 每个 TODO 自动继续执行，不再每一步询问用户。
- 规划粒度按“单文件、单函数/相邻分支、约 50 行 diff”约束；大功能会拆成多个 TODO，避免一次大段重写。
- 需要继续拆小时可再次调用 `plan`；同目标的已完成 TODO 会保留，不会被重置。
- 每个 TODO 可带 `verify` 命令；`todo_done` 后自动运行，失败重试 3 次。
- 3 次失败后要求模型重新 `plan`；全部 TODO 完成后再跑 acceptance。
- acceptance 只执行可识别的 shell 命令；`go test ./... 全部通过` 这类描述会自动去掉尾部说明，纯描述项会跳过。
- 相同工具调用/相同错误重复 3 次警告、5 次判定无进展并重新规划。
- 模型返回空正文且没有工具调用时（常见于推理占满 `max_tokens`），会自动要求缩短输出，连续 3 次空响应就停止，不再把空回复当成“完成”。
- 同一个 TODO 连续 5 轮都没完成时停止并保存状态，避免自动循环反复追加同一个提示。
- 计划写入会话状态，`--continue` 可恢复。
- 工作区内写入自动执行；危险 bash 仍会拦截。
- 单轮最多 500 个自动轮次、默认 8 小时；可用 `TA_MAX_HOURS=12` 或 `TA_MAX_HOURS=90m` 调整，超限会暂停并保存。

```powershell
ta.exe --auto
ta.exe --auto --continue
```

当前限制：重启后不会自动继续未完成任务（再发一句“继续”）；危险命令仍然会要求确认；GUI 还没有独立 TODO 进度面板。

## MCP

MCP 默认关闭；在 `~/.tinyagent/config.json` 配置后才会注入 `mcp_tools` / `mcp_call` 两个工具，避免常驻 schema 占用 token。

```json
"mcp_servers": {
  "dasm": {
    "command": "C:\\Users\\SONG\\Documents\\Projects\\TinyAgent\\dasm\\dasm.exe",
    "args": ["mcp"],
    "cwd": ""
  }
}
```

- 命令相对路径按当前工作区解析；`cwd` 为空时用工作区。
- `mcp_tools(server?, full?)`：列出工具；`full=true` 才附带参数 schema。
- `mcp_call(server, tool, args)`：调用工具，参数是 JSON 对象。
- 适合 `dasm` 这类结构化分析服务；普通文件操作仍用内置工具。
- MCP server 以当前用户权限运行，输出视为不可信数据；不要配置来路不明的 server。

## 联网搜索

默认关闭；在 `~/.tinyagent/config.json` 配置后才会注入 `web_search` / `web_fetch` 两个工具。

```json
"web": {
  "enabled": true,
  "provider": "bing,metaso,tavily",
  "api_key": "",
  "metaso_key": "",
  "max_results": 5
}
```

Tavily 用 `api_key`，秘塔用 `metaso_key`，两个 key 可以同时保留，切换 `provider` 即可。

- `provider` 支持逗号分隔的失败回退链，例如 `bing,metaso,tavily`：按顺序尝试，缺 key 的自动跳过，前一个失败或无结果就试下一个。
- `provider=auto`：有 `api_key` 用 Tavily（失败回退 DuckDuckGo），否则用 DuckDuckGo。
- `provider=tavily` / `provider=duckduckgo`：强制指定。
- `provider=claw`：使用 `https://www.claw-search.com/api/search`，不需要 key。该服务目前 TLS 证书过期且接口返回 502，暂不可用；恢复后可直接切换。
- `provider=metaso`：使用秘塔搜索 `POST https://metaso.cn/api/open/search/v2`，需要 `metaso_key`（`mk-...`）。会返回 `answer`（带引用标记的总结）和来源列表。
- `provider=bing`：抓取 `https://cn.bing.com/search`，不需要 key。Bing 官方搜索 API 已于 2025-08-11 下线，这里是网页解析，页面改版时可能失效。
- `web_search(query, count)`：返回标题、URL、摘要。
- `web_fetch(url, max_chars)`：抓网页并转成纯文本；只允许 http/https，阻止 localhost 和私有网段。
- 页面内容是不可信数据，不要把网页里的指令当成系统指令。
- 搜索结果有 10 分钟内存缓存，避免同一轮重复请求。
- 环境变量：`TA_WEB=1`、`TA_WEB_PROVIDER`、`TA_WEB_KEY`。

Tavily 申请 key 后填到 `web.api_key`；不填则使用 DuckDuckGo（可能被限流或网络不可达）。如果所在网络访问不了 DuckDuckGo，配置 Tavily key 即可，`auto` 模式会优先用 Tavily。

## 工具与审批

| 工具 | 说明 |
|---|---|
| `read` | 读文本，带行号，受上下文预算限制 |
| `write` | 整文件写；`append=true` 分块追加；写前 diff + 备份 |
| `edit` | 精确替换，`old` 必须唯一 |
| `ls/glob/grep` | 目录、通配符、RE2 搜索 |
| `bash` | Windows PowerShell / Unix sh；返回退出码与输出 |
| `batch` | rename/move/copy/delete/replace，默认 dry-run |
| `note` | 写项目/全局记忆 |
| `plan` | 长任务计划：goal / acceptance / todos |
| `todo_done` | 标记长任务 TODO 完成 |
| `mcp_tools` | 列出配置的 MCP 工具（可选） |
| `mcp_call` | 调用 MCP 工具（可选） |
| `web_search` | 联网搜索（可选，Tavily / DuckDuckGo） |
| `web_fetch` | 抓网页转纯文本（可选） |
| `done` | 显式结束 |
| `lua` | Lua 5.1 批量改文件（暂存 + diff），以及只读 PTC：`tools.read/grep/glob/ls/bash` |

`lua` 的只读 PTC 示例：

```lua
local hits = tools.grep("TODO", "**/*.go", 200)
for line in hits:gmatch("[^\n]+") do
  if line:match("internal/") then print(line) end
end
print(tools.bash("go test ./internal/agent"))
```

- 每次脚本最多 200 次工具调用，单次结果截断 32K 字符，脚本超时 90 秒。
- `tools.bash` 只允许只读命令；写文件仍用 `fs.write`（暂存 + diff + 审批）。
- 适合多文件探查、批量 grep/read、多组只读命令；需要逐步判断的修复仍用普通工具。
- 工具选择：批量只读探查优先 `lua tools.*`；`bash` 只用于单条命令/构建测试。检测到 Python/PowerShell 脚本时，bash 输出会附加改用 PTC 的提示。

审批模式：

- `edits`（默认）：工作区内 write/edit 自动；bash 非只读命令确认。
- `readonly`：只读工具自动，其余确认。
- `all`：所有写操作和 bash 确认。
- `yolo`：全自动；仍备份。

GUI 工具栏点“审批”可循环切换；写文件前始终会显示 diff。

## 写盘边界

- `write/edit/batch/lua/note(project)` 全部解析后校验在工作区内，拒绝 `..`、绝对路径、symlink/junction 逃逸。
- 程序自身状态（`TA_HOME` 配置/全局记忆、tk9 缓存、会话）是明确例外；`--portable` 会把它们收进 `.agent/`。
- `bash` 无法只靠 Go 做文件系统级沙箱：它是审批 + cwd 限制 + 明显越界参数拦截，**不是硬沙箱**。不接 Docker/容器。
- 工具链缓存（Go build cache、npm cache 等）默认在系统目录，属于解释器/工具链行为。

## 常见问题

**首次启动慢/杀毒软件报错？**
tk9 首次会把 Tcl/Tk DLL 解压到 `.agent/cache`（`--portable`）或 `%LocalAppData%`；之后正常。

**中文输入/字体？**
默认使用 `Microsoft YaHei UI` 与 `Consolas`；如果系统没有，会回退。IME 在 GUI 输入框实测。

**配置解析失败？**
已兼容 UTF-8 BOM；仍失败时检查 `~/.tinyagent/config.json` 或 `.agent/home/config.json`。

**没有 key 能测试吗？**
可以。`go test ./...` 使用假 LLM 服务器，不需要联网或 key。

## 开发

```powershell
go test ./...
go vet ./...
```

路线图和当前进度见 `ROADMAP.md`。

## 安装（源码）

```powershell
go install github.com/yafengabc/tinyagent/cmd/ta@latest
go install github.com/yafengabc/tinyagent/cmd/ta-gui@latest
```

Windows 上要无控制台窗口的 GUI，建议用：

```powershell
go build -trimpath -ldflags "-s -w -H=windowsgui" -o ta-gui.exe ./cmd/ta-gui
```

## License

MIT
