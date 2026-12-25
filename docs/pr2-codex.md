# PR2：Codex 原生 App Server（Draft）

PR2 承接 PR1 Session/Panel/Event/鉴权；增加一个真实 `agent.chat` 原生 Codex Provider，不是终端屏幕模拟或另一个模型的假回复。当前专用用户可显式创建原生 Thread，或使用已有 **专用工作区内** exact native UUID 绑定，再通过原生协议读历史、发送文字、显示增量和中断本轮。Claude Code/OpenCode、真实设备、TS 远程及 Electron 均未实现。

## 运行

- 先按 README 编译 Go 与 Web。可选 `-codex-bin` 必须是绝对的实际 Codex CLI **0.179.0 或 0.180.0** 二进制路径（测试版本固定，不使用 PATH 自动发现、不接受未知版本；升级须单独验证协议）。
- 使用私有 `-data`。Gateway 管理 `codex-profile/`（CODEX_HOME）及 `agent-workspaces/<labSessionID>/`，专用 profileRef 为 jjremote-codex。不要复制或链接个人 `.codex`、已有凭据、私人项目和历史。启动时不自动登录或复制 key。
- 如需实际托管模型，由用户在此专用 profile 按官方 Codex CLI 流程登录或由管理员配置允许的 model/provider；不要在前端输入 key。PR2 不继承环境中的 API token、代理/MCP 配置。默认无授权，不会自动进行真实模型验证。
- 专用 config.toml 仅支持最小 model/provider、read-only/never、analytics、web_search 等允许字段。拒绝 hooks、插件/MCP 配置、任意 env key 注入、其他配置字段及非普通/过大文件。CLI 启动强制 read-only、approval=never、web_search disabled、file credential store、analytics off；原生返回的 cwd/UUID/history mode/权限不匹配则失败。每次 turn/start 显式 environments=[]，不开放任何 raw App Server RPC、终端、设备或 MCP 转接 API。该约束不是操作系统/模型的完整安全证明，专用 profile 和工作区仍必须保持隔离、不得载入私有上下文。
- 只接受同一 Gateway 指定工作区的 existing UUID；绑定前先 metadata-only thread/read 验证 cwd/id/historyMode，检查数据库全局唯一 native thread，然后 thread/resume（不覆盖 cwd/权限，不传 path/history），不自动创建替代 Thread。对于未完成首次持久化 turn 的空线程，重启后若原生卷标不存在，明确显示不可恢复，不创造新 ID。
- 使用官方 App Server v2 JSONL stdio、initialize/initialized、thread/start/read/resume/items/list、turn/start/interrupt；仅本机私有子进程，无公开 WebSocket、Relay/TURN 或 TS 配置。Windows Job Object 管理本 Gateway 启动的子进程树，Linux 独立进程组；同一 data 目录持有独占 OS 锁，不允许第二 Gateway 并发接管。停止服务清理自身子进程，不触碰个人 CLI。

Windows 启动示例（替换真实已安装 CLI 的绝对路径）：

    .\bin\jjremote.exe -data "$env:LOCALAPPDATA\JJRemote" -codex-bin "C:\path\to\codex.exe"

Linux：

    ./bin/jjremote -data "$HOME/.local/share/JJRemote" -codex-bin /absolute/path/to/codex

未指定参数则只启用 PR1 模拟插件；不声称 native 可用。

## 交互及数据契约

`internal/agent.Adapter` 提供 engine、create、attach、ready、history、turn list、start/signaled events、interrupt、close 公共边界。Codex 实现在 internal/agent/codex；agenthub 负责 Session 归属、持久化及请求生命周期。未来 adapter 有意只通过同一受控 hub 接口，不暴露通用 RPC。

与 PR1 相同 owner-token 和同源 Host/Origin 安全限制：

| 方法 | 路径（/api/v1/sessions/{sid} 下） | 用途 |
| --- | --- | --- |
| POST | /agents | {mode: create/attach, nativeThreadId, label}，创建 native/Panel/Binding 或显式绑定原 UUID |
| GET | /agents/{bid}/history?cursor=... | 原生 paginated thread/items/list；只投影 user/assistant 文本、批准范围内的工具事件类型，不返回 reasoning 或原始工具参数/输出 |
| POST | /agents/{bid}/messages | {requestId,text}；持久化独立用户请求 ID，HTTP 202 新接收；重复同 ID 同内容返回 200 相同状态，不再次调用 native；ID 内容冲突/忙时 409 |
| POST | /agents/{bid}/resume | {}；同 ID 本地 native resume，或依据已持久化的精确 clientUserMessageId 尝试恢复未确定 turn |
| POST | /agents/{bid}/interrupt | {requestId}；仅当前绑定的已识别原生 turn，重复请求不再次中断 |

SQLite schema user_version=2，自动迁移 PR1 保留数据。AgentBinding 保存 LabSession、PanelID、独立 bindingID、engine、native UUID、cwd、profileRef、CLI version。原生 ID 全局唯一。Agent request ledger 独立于 Session event seq，记录 start/running/interrupting/completed/failed/interrupted/uncertain；一绑定最多一个活动请求。先写请求再 native turn/start，传 clientUserMessageId；不重放未知结果。精确 thread+turn 过滤增量、完成/工具事件，完成前另从 native history 检查 client ID 和原始 user text，防止将其他 turn 当本轮。浏览器显示按事件序号每 900ms REST 增量检查后刷新一致快照（不是 WSS/SSE 浏览器流；native SSE 响应通过真实 App Server JSONL delta 接入）。

断线/进程退出时非终态 ledger 标记 uncertain，阻止继续发送；恢复只查近 50 turns/有限页，通过 exact native message ID 恢复可确认终态，不能确证保持 uncertain，不重试、不中断外部 turn、不创建替代会话。实际 native delta 受控保存上限 64 KiB；工作台投影每 binding 最新 20 请求，原始 native history 独立分页。Known native permission requests 拒绝、未知 server request 错误返回；同一 server request ID 仅记录一次，绝不自动批准或伪造人工回答。真实人工审批 UI 属于后续 PR。

PR2 仍是单 Owner, 不包含多用户 RBAC 或任意个人 Desktop/TUI 注入；不宣称连接到已有非 JJRemote 专用 cwd 的个人桌面会话。

## 验收与边界

- `go test ./...`：PR1 回归、迁移、请求账本/隔离/重复投递、数据锁、profile allowlist、permission request 拒绝及重复 server request。
- `tests/native_codex_probe.py`：编译的真实 Gateway，实际 Codex CLI；两线程、多 Session、exact native client ID/turn、增量、忙时拒绝、重复 ID、重启同 ID；另由独立 native App Server 预先创建专用线程，绑定原 UUID，错误 cwd 拒绝。全部使用本机 HTTP Responses fixture，不调用真实模型。
- Web Playwright: PR1 和 native 场景；真实编译 Gateway + 真实 native App Server + loopback fixture，浏览器可观察分段回复、原生历史、两 Session、重启恢复、中断。设置 JJREMOTE_CODEX_BIN 为支持的真实 CLI；没有时 native 场景明确 skip，CI 安装固定版本运行。
- 实际托管模型、外部用户会话、macOS、远程 Tailnet、设备、视频都未验收。待 PR review，未合并部署。
