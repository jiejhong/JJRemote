# JJRemote

> 多 Agent 插件化远程设备研发工作台 · Web First / Electron 可选

JJRemote 的产品目标是研发主机上的统一工作台，未来可在手机、电脑浏览器或 Electron 桌面端远程查看及控制本机托管的 Codex、Claude Code、OpenCode 原生会话，并组合设备屏幕、摄像头直播、UART/ADB/Telnet、终端、日志及 Session 文件产物。

## 核心设计

- **一个研发 Session，多条 Agent 原生会话、多台设备、多种 Panel 实例。** 原生 session/thread ID 不替换为伪造会话。权限、断线恢复、历史和产物由主机服务管理。
- **插件化工作台。** 每个窗口以 manifest + 前端 Panel + 后端 Provider 注册。新增设备监控、功耗/OTA/FPS 等只需增加插件，不修改工作台核心。
- **Go 后端 + React/TypeScript Web 前端 + SQLite。** Electron 只复用 Web 前端并提供桌面外壳。
- **Tailscale / Headscale 优先，兼容现有受控 N2N 私网。** TS 负责现有私网连接、打洞及必要 DERP；N2N 使用用户既有明确接口和静态网段。JJRemote 不自研 Relay Server，不部署额外 TURN 作为首版依赖；应用层仍需身份、权限、TLS、审计。两路 WebRTC 媒体走选定 overlay 可达地址，实测 ICE/延迟后处理兼容问题。
- 本地真实设备与真实 Agent 适配必须独立验收。CI fixture 或模拟界面不代表设备/真实托管模型已通过。

## 文档

- [技术设计与插件契约](docs/ARCHITECTURE.md)
- [开发排期与验收标准](docs/ROADMAP.md)
- [ADR-001：Tailscale 优先、兼容 N2N，不开发独立 Relay](docs/adr/001-tailscale-network.md)

## 项目进度

- [x] PR1：插件注册、Session 管理、布局恢复与 Web 基础工作台
- [x] PR2–4：Codex、OpenCode、Claude Code 原生适配（专用受控会话）
- [x] PR5：事务事件账本、快照/增量一致性、WSS/REST 重连，不盲重发
- [x] PR6：UART/COM、Telnet、USB ADB 受限操作和本机受控终端插件
- [x] PR7：主机/Agent/原生 Session 浏览器、独占调试席位、多旁观者、审计和显式 Tailnet HTTPS
- [x] PR8：macOS 原生 CLI 生命周期、可复制启动方式、三平台 CI
- [x] PR9：受控 N2N 静态 overlay 配置及拒绝测试（真实 N2N 联调待验）
- [ ] 真实跨主机网络与物理设备联合验收；双路视频、Electron / 手机端待开发

PR1–9 已实现（各 PR 的合并状态以 GitHub 为准）。已验证 Windows/Linux 的真实原生 CLI（专用本地模型夹具）与浏览器、会话身份/历史/断线及租约隔离。实际物理设备、真实托管模型和跨机 Tailnet 不能由夹具结果代替。

## 参考

[Codex App Server](https://learn.chatgpt.com/docs/app-server) · [Claude Code CLI](https://code.claude.com/docs/en/cli-reference) · [OpenCode API](https://opencode.ai/docs/build/api/) · [Alma](https://github.com/yetone/alma) · [Magpie](https://github.com/yetone/magpie) · [Tailscale](https://tailscale.com/) · [MediaMTX](https://mediamtx.org/)

## 本地启动（Windows / macOS / Linux）

要求 Go 1.23+、Node.js 22（推荐）或已验证的兼容版本、现代浏览器。首次运行先构建前端；Go Gateway 直接服务同源静态 Web 资源及认证 API。

**Windows PowerShell（推荐）**

    cd JJRemote
    Push-Location web
    npm ci
    npm run build
    Pop-Location
    New-Item -ItemType Directory -Force bin
    go build -trimpath -o bin/jjremote.exe ./cmd/jjremote
    .\bin\jjremote.exe -data "$env:LOCALAPPDATA\JJRemote"

**macOS（Apple Silicon / Intel）**

在终端检查已安装的工具：`go version`、`node --version`、`npm --version`。缺少工具时可通过 [Homebrew](https://brew.sh/) 安装 Go 与 Node.js；不需要在全局安装 npm 插件。macOS test host 实测 Apple Silicon、Go 1.27.4、Node.js 26.10.0。

    cd JJRemote
    ( cd web && npm ci && npm run build )
    mkdir -p bin
    go build -trimpath -o bin/jjremote ./cmd/jjremote
    umask 077
    ./bin/jjremote -data "$HOME/Library/Application Support/JJRemote"

打开 `http://127.0.0.1:8314`。Owner token 在 `~/Library/Application Support/JJRemote/owner-token`（自行本机读取，文件 0600）；数据目录为 0700。默认无需连接 Agent 或真实设备，创建一个本地 Session 和模拟面板即可使用。若端口已被占用，可显式指定空闲本机端口，例如 `-addr 127.0.0.1:8315`；不改变系统防火墙或网络。终端按 Ctrl+C 退出；重启使用同一数据目录恢复。

macOS 个人已安装的 CLI 版本不一定与原生协议适配器兼容；请按下文专用 profile 和固定版本进行验证，不能把现有个人会话自动纳入工作台。macOS USB 串口使用 IOKit 实际枚举的 /dev/cu.* callout 字符设备路径（Linux 使用 /dev/tty*）；仅显式授权且精确 USB 身份匹配的端口可以打开。真实物理口和 DTR/RTS 尚需独立硬件验收。UART fixture 并非实机，USB ADB 需选定 exact serial。

**Linux / WSL**

    cd JJRemote
    ( cd web && npm ci && npm run build )
    mkdir -p bin
    go build -trimpath -o bin/jjremote ./cmd/jjremote
    ./bin/jjremote -data "$HOME/.local/share/JJRemote"

各平台默认打开 http://127.0.0.1:8314 。启动日志仅显示私有 token 文件路径，不输出 token 值。自行在本机打开该文件，将随机 owner-token 粘贴到登录页；不要发送到聊天或公开存储。随后创建 Session，新增两个模拟回显面板，拖动排序，测试关闭/重新打开。刷新后重新登录，布局/实例/回显应恢复；Ctrl+C 停止服务。

- 历史数据在 data 目录的 SQLite 文件；选择当前用户私有目录，不要放共享磁盘。默认数据目录 ".jjremote"；二次启动复用同一个 data 参数。
- 默认仅 loopback。可在独立授权的现有 Tailscale 或 N2N 接口上显式启用 TLS 和精确 Host 校验，两种模式互斥；不允许默认公网/通配监听，不创建 Relay/TURN，真实跨机验收待完成。
- Owner 可以给指定原生 Session 配置独立 debug 或 observer 身份，单调试者、多旁观者；不会直接开放任意终端、ADB 或未经授权的个人 Agent 会话。不用连接设备就可体验工作台。
- [PR1 API、SDK、持久化和安全边界](docs/pr1-contract.md) · [验收范围](docs/verification/pr1-workbench.md)

### 测试

    go test ./...
    go vet ./...
    # Linux/macOS: go test -race ./...
    cd web
    npm test
    npm run build
    npx playwright install chromium
    npm run test:e2e

浏览器 E2E 需要先构建上述 bin/jjremote（Windows .exe）；会自行启动/停止实际 Gateway，使用临时数据库和专属端口。Windows 已有 Edge 时也可使用环境变量 PLAYWRIGHT_CHANNEL=msedge。浏览器测试使用隔离本地模型夹具（配置对应固定原生 CLI 才运行 native 用例），设备为明确的 UART mock、Telnet/ADB loopback 或受控终端；不使用真实托管模型账号、个人凭据、物理板卡。

## PR2 Codex 原生工作台

PR2 已增加真实 Codex App Server 对话面板，仅显式启用专用 CLI / Profile 时显示。支持创建及绑定同工作区原生 thread UUID、历史、增量文字、同 ID 恢复和中断；不使用个人历史、不自动批准权限请求。运行、安全范围、API 和验收详见 [PR2 原生 Codex 契约](docs/pr2-codex.md)。PR1 模拟插件仍可独立运行；其他 Agent/设备适配见下文；真实托管模型、物理设备、跨机连接和视频尚未验收。
## PR3: OpenCode native chat

OpenCode 2.0.29 is an opt-in second engine in the same Agent chat panel.
Pass an absolute `-opencode-bin`, explicit loopback `-opencode-provider http://127.0.0.1:PORT/v1` and `-opencode-model MODEL`.
Use a separate private JJRemote data directory. No ambient user profile or model credentials are loaded.
See [native OpenCode setup and boundaries](docs/pr3-opencode.md) and [real-process verification](docs/verification/pr3-native-opencode.md).

## PR4: Claude Code native chat

Claude Code 2.1.353 uses a dedicated native stream-json conversation in the same Agent chat panel.
Opt in with an absolute `-claude-bin`, explicit loopback `-claude-provider http://127.0.0.1:PORT` (no /v1 suffix) and `-claude-model claude-sonnet-4-6`.
No personal Claude settings or credentials are loaded; use a separate private data directory and an Anthropic-compatible local endpoint.
See [PR4 Claude Code setup](docs/pr4-claude.md) and [verification](docs/verification/pr4-native-claude.md).

## PR5: projection/reconnect reliability

The same Gateway now offers authenticated local WS/WSS event replay with REST fallback and a stable snapshot watermark. See [protocol](docs/pr5-reliability.md), [verification](docs/verification/pr5-reliability.md), and [postmortems](docs/postmortem/README.md). Default listener remains loopback-only. Explicit -tls-cert/-tls-key enable local HTTPS/WSS without enabling any relay or remote listener.

## PR6: device debugging panels

Opt in with an absolute private -device-config allowlist. UART/COM, Telnet, USB ADB limited read-only actions and controlled local terminal use isolated lifecycle and single-writer leases, observers, audit/reconnect. Default does not touch hardware. See [setup and safety](docs/pr6-device-plugins.md) and [verification](docs/verification/pr6-device-plugins.md).


## PR7 Host / 原生 Session 浏览器

See [Host / Native Session browser and scoped leases](docs/verification/pr7-host-session-browser.md) for direct HTTPS/Tailnet configuration, separate user roles, and the verification boundary.

## PR8 macOS

见 [macOS test host 实机验收、原生 CLI 生命周期及 UART 边界](docs/verification/pr8-macos.md)。

## PR9 现有 N2N 私网

Tailscale 优先；已有 N2N 的用户可显式选择 N2N。详见 [N2N 静态接口配置与安全验收边界](docs/verification/pr9-n2n-overlay.md)。此功能不安装 N2N、不分配 IP、不修改路由，不开放共享公司网进行测试。

## PR10 Tailscale 远程启动（生产 HTTPS / 临时调试 HTTP）

默认 `./bin/jjremote` 只绑定 `127.0.0.1:8314`，从另一台电脑访问 TS IP 不会自动生效。确保两端已经加入用户授权的 Tailnet，且 Gateway 尚未占用端口。以下 macOS 命令在项目根目录执行（已按上文构建；Linux 可改 data 路径）。

**正常远程（推荐）：HTTPS，证书与客户端验证不可省略。** 证书 SAN 需包含 TS IP（或已明确配置的 DNS 名称），客户端必须信任签发 CA。使用已存在的证书和配套私钥，私钥仅留在主机；下列证书路径为占位，请改成自己的真实路径。

    TS_IP="$(tailscale ip -4)"
    CERT="$HOME/.config/jjremote/tls/server.pem"
    KEY="$HOME/.config/jjremote/tls/server-key.pem"
    DATA="$HOME/Library/Application Support/JJRemote"
    test -n "$TS_IP" && test -r "$CERT" && test -r "$KEY" && \
      ./bin/jjremote -addr "$TS_IP:8314" -ts-host "$TS_IP:8314" \
        -tls-cert "$CERT" -tls-key "$KEY" -data "$DATA"

另一台已入网电脑访问 `https://<TS_IP>:8314`，不要跳过 TLS 或用 curl -k。若尚未配置证书，先用本地 loopback 或下面明确短期开发模式，不能冒充生产 TLS。

**仅临时 Tailscale 调试（无需 IP TLS 证书）**：用户明确选择 `-dev-ts-http` 后，Gateway 只接受本机唯一真实分配的 Tailscale literal IP、完全相同的 Host/IP 端口和 TS 直接来源。必须同时传入 `-addr`、`-ts-host`，禁止 DNS Host、wildcard、公网、反向代理和与 N2N/TLS 混用；默认与生产模式没有变化。浏览器端仍为 HTTP（没有浏览器 TLS），只用于本人受控设备的短期测试，勿在共享、不信任网络传输敏感信息。

    TS_IP="$(tailscale ip -4)"
    DATA="$HOME/Library/Application Support/JJRemote"
    test -n "$TS_IP" && ./bin/jjremote -addr "$TS_IP:8314" \
      -ts-host "$TS_IP:8314" -dev-ts-http -data "$DATA"

访问 `http://<TS_IP>:8314`，确认页面标注调试 HTTP，再在自己的本机读取 data/owner-token 登录，勿共享或发送 token。默认不加载个人 CLI/profile，也不会自动连接实际硬件。调试结束 Ctrl+C；不要设置自启。Windows 使用相同参数，例如 `$ip=(tailscale ip -4).Trim()` 和 `.\bin\jjremote.exe -addr "${ip}:8314" -ts-host "${ip}:8314" -dev-ts-http -data "$env:LOCALAPPDATA\JJRemote"`。N2N 一律保留 TLS，见 PR9；此开发例外不适用于 N2N 或生产。

### 已有 Agent Session 目录（主动授权）

在 Host / 原生 Session 中，可通过 `-existing-profile-config` 显式配置已有 Codex、OpenCode 或 Claude Code 的真实 profile 根目录。按 Agent / profile、项目分组与更新时间浏览，显示精确可见数量、筛选加载页、展开详情复制原生 ID。默认不扫描用户目录，不修改已有会话；仅主动选择一个获授权的原生 ID 并点击旁观后，才读取该会话的用户/助手对话以及新增原生记录。Codex/Claude 以完整已写入记录刷新，OpenCode 以只读 SQLite 检查点刷新（可能滞后，不是实时 token 流）。外部 TUI 缺乏可证实的跨客户端独占控制时，调试保持禁用；已有专用纳管 Session 保留正常单写/多人旁观流程。配置格式、只读数据源及限制见 [已有 Session 目录验证说明](docs/verification/pr11-existing-session-discovery.md)。

### 受控本机交接（现有原生 ID）

已有默认个人 profile 仍为只读旁观；不直接接管任意外部 TUI。对已明确配置的专用受控原生 store，可由本机操作者先结束旧客户端、使用本机 handoff-source 命令登记同一现有 ID，确认受控原生进程退出后重新启动 Gateway。Gateway 和本机 source 共用 OS 数据锁，受控交接记录未验证或源任务结果不明确时禁止调试写入。详见 [受控交接与实际原生竞态验证](docs/verification/pr11-existing-session-discovery.md#local-controlled-source-handoff-same-native-store-no-clone)。

### 会话文件 / 产物（只读）

通过独立 `-artifact-config` 显式授权某一个研发会话或精确原生会话的导出目录；默认无授权根、不扫描项目或个人资料。详见 [文件产物配置、权限及预览边界](docs/session-artifacts.md)。
