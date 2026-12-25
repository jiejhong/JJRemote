# Alma 架构借鉴与 JJRemote 落地建议（2026-12-25）

**定位：** 技术评审与后续 PR 的验收建议，不代表已实现。保留原设计 Go Gateway + Web/Electron 共用 UI、Tailscale/Headscale 私网（无自研 Relay）。不因参考项目而推翻 PR1–PR3。

## 来源及验证边界

- [原帖（Orlando Liu）](https://x.com/xiaoyushui2022/status/2136360788453437528)，已读全文。
- Alma 源码基线：[9cd6e00258c5f1f01275acb1ada0d0c01c606743](https://github.com/yetone/alma/tree/9cd6e00258c5f1f01275acb1ada0d0c01c606743)，README、[AGENTS](https://github.com/yetone/alma/blob/9cd6e00258c5f1f01275acb1ada0d0c01c606743/AGENTS.md)、[WASM 入口](https://github.com/yetone/alma/blob/9cd6e00258c5f1f01275acb1ada0d0c01c606743/desktop-native/main_js.go)、[TS ledger](https://github.com/yetone/alma/blob/9cd6e00258c5f1f01275acb1ada0d0c01c606743/shared/lib/threadStateLedger.ts)、[Go ledger](https://github.com/yetone/alma/blob/9cd6e00258c5f1f01275acb1ada0d0c01c606743/desktop-native/internal/ledger/ledger.go)、[Node 按需启动](https://github.com/yetone/alma/blob/9cd6e00258c5f1f01275acb1ada0d0c01c606743/server-go/internal/server/lazy.go)、[PM-011](https://github.com/yetone/alma/blob/9cd6e00258c5f1f01275acb1ada0d0c01c606743/postmortem/011-thread-state-snapshot-clobber.md) 已直接核对。仓库树当前有 451 个 `server-go/contract/*_test.go` 文件、529 个 `postmortem/数字*.md` 文件（文件数而非测试用例数/准确事故数）。帖子其它细节如三层记忆整理、升级兼容、安全协议、视频延时未逐项实测；不视为本项目的已证实能力。

## 优先级与验收

| 级别 | 原则 | JJRemote 落地 |
|---|---|---|
| P0 | 单一权威状态与单调协调 | SQLite 原子提交事件 + 状态；scope=(LabSessionID, bindingID, nativeSessionID)；递增 seq、稳定事件/消息 ID、clientRequestID、turnID、stream item ID；命令幂等日志和显式失败/中断/不确定状态。客户端 snapshot 带服务端 watermark；从该 seq 续读，晚到快照不得覆盖更新事件，删除/branch switch 需权威证据，不允许 cache flag 更新替换消息数组。乐观发送用 stable request key。 |
| P0 | 独立服务与协议 | Web/Electron 只是操作与渲染端；关闭客户端不杀正在运行的 Agent；持久日志与状态由 Go Gateway 管理。现有 REST 鉴权增量轮询先保正确性，再增加同契约的 WSS 低延迟推送（重连由 cursor 回放）。Gateway 退出后未确认的 native turn 不自动重发；验证实际可恢复边界，不宣称任意进程崩溃无损。 |
| P0 | 跨端契约 + 回归 | 共享版本化 JSON schema 和 fixture 向量；Go/TS 实现同契约（后续原生客户端再复用）。测试：乱序/延迟 snapshot、重复/丢失/重连 delta、切 Session、进程中断、相邻 thread 隔离、乐观气泡合并、真实 browser 远程断网重连，命令不得因重连重复。 |
| P1 | 子进程按需生命周期 | Go 常驻；引擎 adapter、设备插件、视频采集独立启停/health/资源使用与权限；启用时再启动、闲置可退出但不取消活跃 turn。不能为节能牺牲执行中的任务。整合受控终端的明确 native ID 和状态，不猜测已打开的个人会话。 |
| P1 | 能力按需发现 | 插件 manifest+ capability catalog 提供简短摘要；Agent 实际需要时查到对应指令/工具 schema，最小权限、用户显式授权和审计不随能力加载而放宽。尽量用同样 CLI/MCP 与版本化文档，不堆每轮固定工具 schema；缓存命中率实测而非承诺。 |
| P1 | 视频/控制双平面 | 保持两路独立视频，利用现有 RTSP/H264 与受控采集源，WebRTC 视频不挤占控制/串口/Agent 队列；TS 私网可达候选，直连/DERP 路径均实测，鉴权之外加 TLS、访问隔离和 lease，不开放原始调试口。采集资源和 UI 关闭解耦；设备画面和摄像头独立验收。 |
| P1 | 工程复盘 | 每个有效故障记录现象、复现、根因证据、修复点、回归用例及未确定项，写入 docs/postmortem/；PR 审查关联已有复盘。禁止以 UI 延时补丁掩盖通信一致性问题。 |
| P2 | 原生桌面/UI 同构 | Alma Go/MyGo+WASM 是值得实测的路线；JJRemote V1 保持 React Web/Electron thin shell，避免引入第二套 UI 或未成熟渲染栈。如果实际内存、启动、双路视频 CPU/GPU 或移动端体验不能达标，再用相同工作负载对比 Electron/WebView 与 Go/MyGo/WASM，测 RSS/PSS、首屏、FPS、输入延迟、视频解码、无障碍及插件开发成本。 |

## 与当前计划的关系

- PR1：插件和 LabSession 基础已验证。
- PR2：Codex native adapter，真实专用 CLI + 确定性测试模型；原生 ID、流式、历史、幂等、重启/中断初步通过。
- PR3：OpenCode native adapter，真实专用 CLI + 确定性测试模型；当前 Draft。PR2/3 不等于任意既有 Desktop/TUI 接管或真实云模型验收。
- PR4：继续 Claude Code native adapter，在现有 contract 上统一三引擎生命周期及拒绝/恢复语义，不中断现有研发。
- PR5 前新增可靠性门槛：统一 event/snapshot fence 规范、跨引擎 replay/regression 与 WSS 推送，完成 UI 关闭/客户端断线/重连（后台任务仍运行）的实测。设备/文件/视频插件都必须使用相同事件 envelope 和访问边界。
- PR7：双路真实视频、TS direct/DERP 路径、端到端延时/FPS/带宽、断流及重连、同时运行 Agent 与串口。
- PR8/9：桌面封装严格复用前端/API，性能基准实验再决定是否需要换渲染架构。

## 刻意不照搬

不自建 Cloudflare Relay、TURN 或另一套加密配对基础设施；不因 Alma 已有双端原生客户端而提前重写两端；不在 JJRemote 做完整长期记忆系统，除非后来实测需要（Agent 自身会话/记忆与任务产物整合优先）；不把底层 macOS 窗口注入作为默认 Agent 接入方式。外部 harness 优先原生协议，受控终端作为后备，不窃取其他个人进程的输入或凭据。

**验收原则：** 只有真实入口、明确版本、可复测结果及未验证边界一起记录才算完成；局部模型 fixture 不冒充真实 hosted 交互，Tailscale 已连通不等于 WebRTC 媒体真的可解码。
