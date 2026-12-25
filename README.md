# JJRemote

> 多 Agent 插件化远程设备研发工作台 · Web First / Electron 可选

JJRemote 是研发主机上的统一工作台，可以在手机、电脑浏览器或 Electron 桌面端远程查看及控制本机托管的 Codex、Claude Code、OpenCode 原生会话，并组合设备屏幕、摄像头直播、UART/ADB/Telnet、终端、日志及 Session 文件产物。

## 核心设计

- **一个研发 Session，多条 Agent 原生会话、多台设备、多种 Panel 实例。** 原生 session/thread ID 不替换为伪造会话。权限、断线恢复、历史和产物由主机服务管理。
- **插件化工作台。** 每个窗口以 manifest + 前端 Panel + 后端 Provider 注册。新增设备监控、功耗/OTA/FPS 等只需增加插件，不修改工作台核心。
- **Go 后端 + React/TypeScript Web 前端 + SQLite。** Electron 只复用 Web 前端并提供桌面外壳。
- **TS 优先且唯一远程组网方案。** 用户现有 Tailscale / Headscale 网络负责私网连接、打洞及必要的 DERP。JJRemote 不自研 Relay Server，不部署额外 TURN 作为首版依赖；应用层仍需身份、权限、TLS、审计。两路 WebRTC 媒体走 Tailnet 可达地址，实测 ICE/延迟后处理兼容问题。
- 本地真实设备与真实 Agent 适配必须独立验收。CI fixture 或模拟界面不代表设备/真实托管模型已通过。

## 文档

- [技术设计与插件契约](docs/ARCHITECTURE.md)
- [开发排期与验收标准](docs/ROADMAP.md)
- [ADR-001：Tailscale/Headscale 组网，不开发独立 Relay](docs/adr/001-tailscale-network.md)

## 项目进度

- [x] V0.1 总体设计及阶段划分
- [ ] PR1：插件注册、Session 管理、布局恢复与 Web 基础框架
- [ ] PR2–4：Codex / Claude Code / OpenCode 原生适配
- [ ] PR5–7：调试终端、产物、双路视频
- [ ] MVP 联调和 Electron / Windows V1

当前仅为立项初始代码仓库，功能未完成。第一阶段不要求接入真实设备或 Agent，可用明确标注的 fixture 验收框架；严禁将 fixture 当作已完成原生接入。

## 参考

[Codex App Server](https://learn.chatgpt.com/docs/app-server) · [Claude Code CLI](https://code.claude.com/docs/en/cli-reference) · [OpenCode API](https://opencode.ai/docs/build/api/) · [Alma](https://github.com/yetone/alma) · [Magpie](https://github.com/yetone/magpie) · [Tailscale](https://tailscale.com/) · [MediaMTX](https://mediamtx.org/)
