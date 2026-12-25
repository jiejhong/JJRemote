# JJRemote

> 多 Agent 插件化远程设备研发工作台 · Web First / Electron 可选

JJRemote 的产品目标是研发主机上的统一工作台，未来可在手机、电脑浏览器或 Electron 桌面端远程查看及控制本机托管的 Codex、Claude Code、OpenCode 原生会话，并组合设备屏幕、摄像头直播、UART/ADB/Telnet、终端、日志及 Session 文件产物。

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
- [x] PR1：插件注册、Session 管理、布局恢复与 Web 基础框架（本地模拟工作台，Draft）
- [x] PR2：Codex 原生 App Server（本地专用会话，Draft）
- [ ] PR3–4：Claude Code / OpenCode 原生适配
- [ ] PR5–7：调试终端、产物、双路视频
- [ ] MVP 联调和 Electron / Windows V1

PR1 已实现本地模拟工作台，可实际新增面板、拖动布局、关闭/重开、断线恢复和持久化。真实 Agent、设备及远程连接尚未接入，不以模拟验收代替实机。

## 参考

[Codex App Server](https://learn.chatgpt.com/docs/app-server) · [Claude Code CLI](https://code.claude.com/docs/en/cli-reference) · [OpenCode API](https://opencode.ai/docs/build/api/) · [Alma](https://github.com/yetone/alma) · [Magpie](https://github.com/yetone/magpie) · [Tailscale](https://tailscale.com/) · [MediaMTX](https://mediamtx.org/)

## PR1 本地启动

要求 Go 1.23+、Node.js 22、现代浏览器。首次运行先构建前端；Go Gateway 直接服务同源静态 Web 资源及认证 API。

**Windows PowerShell（推荐）**

    cd JJRemote
    Push-Location web
    npm ci
    npm run build
    Pop-Location
    New-Item -ItemType Directory -Force bin
    go build -trimpath -o bin/jjremote.exe ./cmd/jjremote
    .\bin\jjremote.exe -data "$env:LOCALAPPDATA\JJRemote"

**Linux / WSL**

    cd JJRemote
    ( cd web && npm ci && npm run build )
    mkdir -p bin
    go build -trimpath -o bin/jjremote ./cmd/jjremote
    ./bin/jjremote -data "$HOME/.local/share/JJRemote"

打开 http://127.0.0.1:8314 。启动日志仅显示私有 token 文件路径，不输出 token 值。自行在本机打开该文件，将随机 owner-token 粘贴到登录页；不要发送到聊天或公开存储。随后创建 Session，新增两个模拟回显面板，拖动排序，测试关闭/重新打开。刷新后重新登录，布局/实例/回显应恢复。Ctrl+C 停止服务。默认仅支持 loopback，拒绝公网/Tailnet 监听；远程 TS-only 安全接入属于后续 PR。

- 历史数据在 data 目录的 SQLite 文件；选择当前用户私有目录，不要放共享磁盘。默认数据目录 ".jjremote"；二次启动复用同一个 data 参数。
- 当前只支持一个 Owner，刷新令牌不保存在浏览器存储。未实现多用户 RBAC、不开放原始终端/ADB/Telnet/Agent/文件/媒体路径。
- [PR1 API、SDK、持久化和安全边界](docs/pr1-contract.md) · [验收范围](docs/verification/pr1-workbench.md)

### 测试

    go test ./...
    go vet ./...
    # Linux: go test -race ./...
    cd web
    npm test
    npm run build
    npx playwright install chromium
    npm run test:e2e

浏览器 E2E 需要先构建上述 bin/jjremote（Windows .exe）；会自行启动/停止实际 Gateway，使用临时数据库和专属端口。Windows 已有 Edge 时也可使用环境变量 PLAYWRIGHT_CHANNEL=msedge。测试只使用模拟文本，不使用真实模型、设备或凭据。

## PR2 Codex 原生工作台（Draft）

PR2 已增加真实 Codex App Server 对话面板，仅显式启用专用 CLI / Profile 时显示。支持创建及绑定同工作区原生 thread UUID、历史、增量文字、同 ID 恢复和中断；不使用个人历史、不自动批准权限请求。运行、安全范围、API 和验收详见 [PR2 原生 Codex 契约](docs/pr2-codex.md)。PR1 模拟插件仍可独立运行；真实托管模型、其他 Agent、设备、TS 远程、视频尚未验收。
## PR3: OpenCode native chat

OpenCode 2.0.29 is an opt-in second engine in the same Agent chat panel.
Pass an absolute `-opencode-bin`, explicit loopback `-opencode-provider http://127.0.0.1:PORT/v1` and `-opencode-model MODEL`.
Use a separate private JJRemote data directory. No ambient user profile or model credentials are loaded.
See [native OpenCode setup and boundaries](docs/pr3-opencode.md) and [real-process verification](docs/verification/pr3-native-opencode.md).

## PR4: Claude Code native chat (Draft)

Claude Code 2.1.353 uses a dedicated native stream-json conversation in the same Agent chat panel.
Opt in with an absolute `-claude-bin`, explicit loopback `-claude-provider http://127.0.0.1:PORT` (no /v1 suffix) and `-claude-model claude-sonnet-4-6`.
No personal Claude settings or credentials are loaded; use a separate private data directory and an Anthropic-compatible local endpoint.
See [PR4 Claude Code setup](docs/pr4-claude.md) and [verification](docs/verification/pr4-native-claude.md).

## PR5: projection/reconnect reliability (Draft)

The same Gateway now offers authenticated local WS/WSS event replay with REST fallback and a stable snapshot watermark. See [protocol](docs/pr5-reliability.md), [verification](docs/verification/pr5-reliability.md), and [postmortems](docs/postmortem/README.md). Default listener remains loopback-only. Explicit -tls-cert/-tls-key enable local HTTPS/WSS without enabling any relay or remote listener.

## PR6: device debugging panels (Draft)

Opt in with an absolute private -device-config allowlist. UART/COM, Telnet, USB ADB limited read-only actions and controlled local terminal use isolated lifecycle and single-writer leases, observers, audit/reconnect. Default does not touch hardware. See [setup and safety](docs/pr6-device-plugins.md) and [verification](docs/verification/pr6-device-plugins.md).


See [Host / Native Session browser and scoped leases](docs/verification/pr7-host-session-browser.md) for direct HTTPS/Tailnet configuration, separate user roles, and the verification boundary.
