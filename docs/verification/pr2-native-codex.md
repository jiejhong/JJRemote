# PR2 真实 Codex App Server 验收记录

2026-12-25，Windows test host 隔离测试；所有 native model 请求只进入测试启动的 127.0.0.1 Responses 流式 fixture，不使用托管模型、真实凭据、用户私人 profile、生产设备或 prior native-agent integration。实际安装/固定版本 Codex CLI 子进程与真实编译 JJRemote Gateway、SQLite、浏览器，因此不是模拟 Codex transport。

## 实际 Windows 验收
- Windows amd64 Go 1.25.5，原生 Codex CLI 0.179.0。
- Native API probe：两个独立 native UUID 与 two LabSessions，原生 persisted history clientUserMessageId、turn ID、精确回复、增量事件；外部 Session ID 拒绝、重复 requestId 不重复模型请求、忙时新消息拒绝、进程重启同 native ID。另通过独立专用 native App Server 创建并 seed 第三个线程，错误 cwd attach 拒绝，正确 attach 使用 exact UUID，再发新 turn；5 个 fixture 请求，无真实模型流量。
- Real Edge Playwright native E2E：两原生 Panel、真实浏览器先看到部分 delta 再看到完整 PONG、读取原生历史、隔离另一个 Session、同 ID Gateway 重启/浏览器重连、原生 turn 中断状态；native fixture calls 去重。PR1 基础工作台 E2E 同时通过。
- 测试期间修复 Windows Gateway 强制进程终止时的原生子进程生命周期（专用 kill-on-close Job Object），并针对 OS 异步句柄释放进行有界临时目录清理重试。正常及重复测试进程均清理，无个人进程中断。
- Go unit/vet，TS/Vite build，Web unit 均通过。

## 实际 Linux WSL 验收
- Linux amd64 Go 1.23.4，0.180.0 musl Codex CLI，独立 CODEX_HOME。
- Native API probe：同 Windows native API 路径，包含预先创建的 exact native thread 显式 attach，foreign cwd 拒绝，5 个 fixture 请求；实际 Linux ELF、HTTP、SQLite、App Server。
- Go test/vet/race 及 CGO_ENABLED=0 Linux ELF 构建检查。

## 安全及故障单测
- PR1 数据库 schema v1→2 保留原始 Panel、Session 与回显。
- OS 数据目录锁阻止第二 Gateway；静态专用 profile 配置 allowlist 拒绝 MCP/hook/env key；未经验证的 CLI 版本、foreign UUID/cwd/原生权限拒绝。
- durable request ledger busy/重复冲突/foreign turn 更新拒绝、Gateway 重启 uncertain 阻止新请求；恢复必须 exact native user client ID，不重新发送；RPC server permission request 拒绝、重复 ID 只记录一次；具体审批交互未实机验证，不声称自动审批。
- PR1 mock E2E 保持可运行；真实模型、任意个人 Desktop/TUI、Claude、OpenCode、视频、设备及 TS 跨机器仍属后续边界。
