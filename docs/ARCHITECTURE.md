# JJRemote 技术设计

**版本：V0.2 技术方案 / 2026-12-25，已确定 Tailscale/Headscale 优先、兼容现有 N2N 私网。**

JJRemote 是一套面向嵌入式设备与记录仪研发的多 Agent 远程工作台。开发主机运行本地 Go 服务，手机和 PC 浏览器可以远程操作。Windows 桌面版使用 Electron 封装同一套 Web 前端。它与 JJ Mini 的定位互补：JJ Mini 在设备侧提供轻量 AI Harness，JJRemote 在研发主机侧组织 Agent、设备、终端、视频与产物。

# 1. 产品定位与 V1 范围

**核心原则：工作台是插件容器，研发 Session 是统一上下文；Agent 与设备能力通过适配器接入。**

V1 在 Windows development host 交付：
- 多 Agent：Codex、Claude Code、OpenCode 原生会话的选择、创建、查看、消息发送、流式反馈、中断和权限审批；第三方配置的 Claude Code 不依赖官方登录。
- 设备：屏幕直播、摄像头直播两个独立视频 Panel；COM/UART、USB ADB、串口 ADB（以现有设备桥接协议为准）、Telnet 调试，另有 Windows 本机终端。
- Session：多个 Agent、多个设备和多个 Panel 实例可组合；切换窗口不丢任务或采集状态；浏览器断开后台仍运行；历史恢复。
- 产物：Session 内的源文件、文档、图片、视频、音频、补丁、日志可查看、预览及下载；支持关联生成该产物的 Agent 与 Turn。
- 发布：一个可运行 Go 服务、Web URL、Windows Electron 安装包；私网远程访问；后续按适配器支持 macOS/Linux，不以 V1 一次完备为前提。

**不做**：全桌面像素远控作为主方案、从浏览器直接开放任意本机文件/目录或原始调试端口、自动强制接管任意已开启的个人 Agent、为了统一而绕过各 Harness 的权限规则。

# 2. 系统架构

```mermaid
flowchart TB
  U[Web 浏览器 / 手机] -->|HTTPS / WebSocket| G[JJRemote Go Gateway]
  E[Electron 桌面外壳] -->|同一 Web 前端| G
  G --> A[Agent Hub]
  G --> D[Device Hub]
  G --> P[Plugin Registry / Panel Manager]
  G --> S[Session Store / Artifact Store / Event Journal]
  A --> C[Codex App Server]
  A --> CC[Claude Code Stream JSON / SDK]
  A --> O[OpenCode Native API]
  D --> T[串口 / ADB / Telnet Adapter]
  D --> M[Screen / Camera Sources]
  M --> W[Media Gateway: MediaMTX / WebRTC]
  W -->|两路 WebRTC| U
  W -->|两路 WebRTC| E
```

## 技术选型
- 前端：React + TypeScript + Vite，复用布局、主题和业务逻辑；xterm.js 渲染终端；原生 video 标签承载 WebRTC；选成熟的 docking/split panel 库，经 Day 1 PoC 选定。桌面四区，手机按 Tab/折叠布局。
- 后端：Go 单进程 Gateway（Windows 首发），SQLite WAL 持久化元数据/事件；终端、媒体等阻塞 IO 独立 goroutine/子进程；保留外部 adapter 进程隔离。
- 本地存储：SQLite 保存实验会话/事件索引；日志和视频以原始文件/分段文件落盘，禁止把大量视频帧写进 SQLite；文件 SHA-256 校验。
- 媒体：首版 MediaMTX 做 RTSP/RTP 等入站至 WebRTC 输出；能透传 H.264 就不转码，不兼容编码才用 FFmpeg/GStreamer 单独转码。不要把视频放在普通 JSON WebSocket 中。
- 网络：HTTPS + WSS；首选现有 Tailscale/Headscale Tailnet（TS），兼容用户已部署 N2N overlay。TS 处理 NAT 与 DERP 回退；N2N 使用明确静态接口和子网。JJRemote 不自研 Relay Server、不额外部署 TURN 作为首版依赖。WebRTC 在选定私有 overlay 上设置可达候选地址并实测；不开放公网调试口。详见 [ADR-001](adr/001-tailscale-network.md)。

# 3. 统一 Session 数据模型

**研发工作 Session 与 Agent 原生 Session 不能混为一谈。** 一个研发 Session 可包含多个 Agent、设备和 Panel，一个原生 Agent 会话必须唯一对应实际的 Harness 身份。

| 实体 | 主键及关键关系 |
| --- | --- |
| Workspace | workspace_id、host_id、允许访问的根目录、项目/设备配置 |
| LabSession | session_id、workspace_id、标题、状态、创建/更新时间 |
| AgentBinding | agent_binding_id、session_id、engine、native_thread_id、host、cwd、profile_ref、capabilities |
| Device | device_id、host_id、IMEI或设备序列号、接口清单、连接状态 |
| PanelInstance | instance_id、session_id、plugin_id、配置、绑定 Agent/设备/产物、layout |
| Artifact | artifact_id、session_id、turn_id（可选）、相对路径、类型、大小、hash、时间、版本 |
| Event | session_id、seq、kind、source、binding/instance_id、native_turn_id、ts_host、payload_ref |
| Lease | resource_id、holder、role、expires_at、fencing_token |

后端才是会话唯一权威。页面连接时先取 snapshot，再按上次确认 seq 增量补齐并实时订阅；事件顺序和操作请求 ID 持久化。刷新页面不创建新 Agent，不重复发出消息。Agent 突然退出时应标注断开/失败并允许原 ID 恢复，不隐式新建。

例：一个“recording-device OTA 老化分析”Session 内可同时绑定 Claude Code、Codex 各一条原生会话，COM3、COM5 两个实例，前摄视频、LCD 屏幕、一个文件浏览器和统一事件时间轴。

# 4. 插件系统（最重要的架构约束）

不要把各类窗口写死在工作台主页面中。每个插件由前端 Panel 与后端 Provider 一一对应或按需共享 provider；Panel 关闭仅取消订阅，除非明确停止任务才关闭采集/设备连接。插件按类型注册，由工作台根据 manifest 创建实例、布局、授权和恢复。

```json
{
  "id": "device.serial",
  "version": "1.0.0",
  "apiVersion": 1,
  "kind": "panel",
  "title": "串口调试",
  "frontend": "SerialPanel",
  "provider": "serial",
  "capabilities": ["serial.read", "serial.write"],
  "multiInstance": true,
  "configSchema": {
    "type": "object",
    "properties": {
      "port": {"type": "string"},
      "baudRate": {"type": "integer", "default": 115200},
      "encoding": {"type": "string", "default": "utf-8"}
    },
    "required": ["port"]
  }
}
```

### 接口约定
- `listPlugins()` / `register(manifest)` / `validateConfig()` / `createInstance()` / `restoreInstance()` / `closeInstance()`。
- Panel 获得 `SessionContext{hostId, sessionId, deviceId?, agentBindingId?, permissions}`，通过 SDK 调 `invoke(method, params)` 与 `subscribe(topic, cursor)`；不能直接读服务端任意路径或直接运行 Shell。
- Provider 维护独立资源句柄、健康状态、错误和重连逻辑。跨进程插件使用版本化 RPC，消息带 instanceId 与权限声明；不支持的 API 明确返回 `unsupported`。
- 第一版采用 **内置插件静态注册 + manifest + 统一 SDK**，不引入任意动态执行外部代码。第二版才开放签名/版本校验、权限审核、隔离 sidecar 或沙箱 iframe。插件故障不应拖垮主工作台。
- 布局按 Session/用户保存，可拖拽、移动、缩放、分屏、全屏、关停与恢复；支持多实例。同一串口只由一个 Provider 打开，多 Panel 订阅但只授权一个写入者。

| 首批插件 ID | 职责 |
| --- | --- |
| agent.chat | 任意 Engine 聊天、工具事件、审批与状态 |
| video.screen | 设备屏幕 WebRTC；可选经授权的控制输入 |
| video.camera | 设备摄像头 WebRTC、选择前/后摄、快照 |
| device.serial | UART 原始字节、文本日志、受控输入 |
| device.adb | 绑定 serial 的 adb shell / logcat / 文件操作 |
| device.serial-adb | 专用串口桥接，仅在已有协议验证后启用 |
| device.telnet | TCP/Telnet 终端，经服务器代理 |
| host.terminal | Windows ConPTY PowerShell，可选 Linux PTY |
| session.files | 项目文件、产物列表、预览、下载 |
| session.timeline | 同一时间轴联动 Agent / 串口 / 视频 / 产物 |

后续插件：功耗、OTA、示波器/逻辑分析仪、帧率/码率、设备状态、浏览器、禅道/Daily Build。

# 5. 多 Agent 接入

采用 `AgentAdapter` 接口而非统一 TUI 文本解析。优先原生协议，只有工具未提供 API 且用户明确选择时才启用自管 PTY 兼容模式。

```go
type AgentAdapter interface {
    Capabilities(ctx Context) (Capabilities, error)
    ListSessions(ctx Context) ([]NativeSession, error)
    Create(ctx Context, spec SessionSpec) (Binding, error)
    Attach(ctx Context, nativeID string) (Binding, error)
    History(ctx Context, binding Binding, cursor string) (HistoryPage, error)
    Send(ctx Context, msg Input) (TurnReceipt, error)
    Subscribe(ctx Context, binding Binding, cursor string) (<-chan Event, error)
    Interrupt(ctx Context, binding Binding, turnID string) error
    ReplyApproval(ctx Context, req ApprovalReply) error
}
```

接口是设计契约；各 Harness 能力不同，Attach 或 ReplyApproval 可能不支持，前端依据 capability 禁用，不伪造成功。各适配器基于实际安装版本的 schema 生成客户端。

| Engine | 首选方案 | 绑定与验证 |
| --- | --- | --- |
| Codex | 官方 [App Server](https://learn.chatgpt.com/docs/app-server)，Go 管理 stdio JSONL 或版本匹配的本地安全连接；initialize、thread list/read/start/resume、turn/start、事件与审批 | 绑定真实 thread ID/turn ID，busy 时排队或显式 steer；已开启 Desktop 线程须证明同一原生会话可接入，否则明确不支持接管 |
| OpenCode | 官方 [Server API](https://opencode.ai/docs/build/api/)，HTTP 请求+原生事件流；版本检测，按已安装版本 API 使用 | 绑定实际 session ID；读取历史、发 prompt、订阅 message/turn 状态；既有 GC 原生适配可作为参考 |
| Claude Code | [CLI Stream JSON / Agent SDK](https://code.claude.com/docs/en/cli-reference)，由 JJRemote 托管原生进程，保留原 session UUID；进程退出后显式 resume 原 ID | 第三方 API 网关可用（Windows test host 真实模型已验证）；官方 Channels 需要 Anthropic 认证，可做可选模式。未验证任意既开 TUI，不能直接声称支持。API 受控权限审批，不自动跳过 |

同机三个 Engine 可共用 DeviceHub/ArtifactStore，但分别绑定原生身份；模型下拉菜单按各自 Provider 返回。对于会话正在运行的送达策略要区别排队、用户显式打断、勿重复提交。私密 Provider key 不传给浏览器或其他机器。

参考源码：[Alma](https://github.com/yetone/alma) 的 Go/WS、Herdr 托管终端、共享 ledger 与文件发布（不复用其自建 Relay 方案）；[Alma 终端适配](https://github.com/yetone/alma/blob/e5fb076953c012d50d95c442c84137422164cc1e/server-go/internal/herdr/corecall2.go#L561-L677)；[Magpie 原生 Codex](https://github.com/yetone/magpie/blob/cc0891154c139b0d8827d7bf9b2d602ff4feb161/internal/provider/codex_continue.go#L310-L367)；复用 prior native-agent integration 已开发的原生绑定、心跳/投递状态和相关测试设计（PR21/22/26 等；其中 PR26 尚 Draft、本机真模型通过、跨机补验待完成）。尽量复用经过验证的 adapter 模块，不 fork 整套 Alma，不复制其 Relay；涉及源码复用需保留 MIT 与第三方授权声明。

# 6. 设备、双路视频与远程调试

## 6.1 统一设备接口
Device Registry 管理设备连接能力（设备序列号/IMEI、主机、COM、ADB serial、Telnet endpoint、视频源）；支持断开重连并标注 stale/online。设备控制与 Agent 运行独立，可同时显示多个 Device。设备配置中保存连接参数引用，而不是向网页返回凭据。

- UART：Windows COM 口读取原始 bytes、按配置解码并写入时间戳日志；环形缓存保证慢客户端不会拖垮采集，落盘后支持检索和导出。写入由 lease 仲裁；不同 COM 可并行。
- USB ADB：本机 ADB server，仅在用户授权的设备序列号下启动 shell/logcat。调试权限由设备原有机制与 Gateway 控制，不对外暴露 ADB 5037/5555。串口 ADB 按现有桥接协议适配，普通 UART 不是标准 ADB。
- Telnet：Windows Agent 本机发起连接，WSS 代理控制；仅指定设备和端口，明文 Telnet 局限于可信设备网络，优先设备已有 SSH 或安全调试服务。
- PowerShell：Windows ConPTY 托管终端，浏览器显示 ANSI 字节流。打开本机终端需专门权限。

## 6.2 两路独立视频
- 屏幕：Android 使用 [scrcpy](https://github.com/Genymobile/scrcpy)，固定并测试 client/server 版本（其内部 wire 协议会变化）；嵌入 Linux 设备优先现有 framebuffer/DRM/屏幕导出接口（需验证来源、权限与性能），或外部 HDMI/USB 视频采集设备。若没有可靠屏幕导出，使用独立摄像头观察物理屏幕作为明确标注的替代源；不能假装有屏幕镜像。
- 摄像头：优先现有记录仪预览码流，若 recording-device 私有 Wi-Fi 预览协议需写 adapter，接入现有 H.264/H.265 码流；IP 摄像头如 RTSP、USB UVC 则由相应采集服务接入。摄像头与屏幕不应混为同一个 stream ID。
- 转发：[MediaMTX](https://mediamtx.org/docs/read/webrtc) 做 RTP/RTSP 到 WebRTC/WHEP，接入专用私网，不兼容编码才转码。优先 H.264 减少浏览器兼容风险；不要求设备在直播中转码。
- 目标：屏幕 720p 10–15fps、摄像头 720p 25fps；局域网/优质私网端到端 P95 ≤500ms 为首版验收目标（实际按实测调整），错误/空闲屏幕、重连、丢帧、编码兼容均单独标注，不能用增加延迟掩盖卡顿。两路各自限带宽、缺帧反馈，低带宽可降分辨率。控制通道必须可靠且不与视频帧队列共用。
- 采集与回看：快照/录像输出为 session artifact，按设备和 stream ID 分段记录 UTC+设备时间。仅记录用户启用的源，视频文件保存限制和自动清理策略明确；不得无意采集隐私画面。

## 6.3 时间轴和 AI 能力
统一记录 Host UTC/monotonic、设备时钟偏差及采集时间；串口行、视频截图、Agent Turn、OTA/电源事件关联 Session timeline。MCP 在后续暴露 `device_list`、`screen_snapshot`、`camera_snapshot`、`serial_read`、`serial_write`、`adb_exec`、`artifact_publish` 等有限能力，AI 可定位时间、读日志、截屏、分析；写命令须 lease 与权限批准。危险操作如刷机、断电、重启需明确确认，日志文本/设备回显不应直接被当作可信指令。

# 7. Session 文件与产物中心

文件面板分「工作区（授权根目录，只读浏览为默认）」和「会话产物（独立 artifacts 目录）」。AI 通过 `artifact_publish`（MCP / CLI / API）登记文件，附 session_id、native_turn_id、source、路径、hash、MIME、大小、创建时间。可用文件 watcher 监控本会话专用产物目录并延迟去重登记，禁止全磁盘扫描。文件显示状态生成中、可用、失败、已归档。

- Markdown/文本/C/C++/Go：在线阅读，高亮，日志搜索；PDF/图片：内嵌预览；MP4、音频：原生媒体播放器与 HTTP Range；TS/非浏览器兼容格式：按需保留原件并另生成低成本预览；Office 文件 V1 下载原件，支持安全的服务端只读转换/预览作为 V1.1。大文件流式下载，不加载到浏览器内存。
- 文件访问只按授权的 Artifact ID；检查路径规范化、Windows junction/reparse point、软链接和目录边界；不能通过路径遍历访问 `.codex` 登录文件、系统盘或其他 Session。
- 用户可下载原件、生成分享链接（需授权/过期），V1 默认不公开。记录版本和哈希，避免同名文件误覆盖；未完成的产物不得错误显示为完整文件。

**交付验收**：一个 Agent 生成 Markdown、PNG、视频、日志、补丁各一份，面板自动出现、预览或原始下载一致、链接只在本 Session 授权下有效；关闭面板重开仍能列出。

# 8. Web / Electron 双形态、API 与安全

## 8.1 前端布局
电脑页面四区：左边 Agent 会话列表/对话；中间上方可自由拖拽的两路视频；中间下方多 Tab 调试窗口；右边文件和产物。底部可打开时间轴。顶部显示主机、设备、实验 Session、连接状态、Agent 运行/待审批数量、控制权。手机端不缩小四栏，而是按 Agent / 视频 / 调试 / 文件切 Tab，可单击最大化或画中画。

Electron 使用同一套 Web build，允许连接本机或远程 Gateway。桌面主进程只负责受控启动/停止本地 Go 服务、系统托盘、通知、本地文件打开、窗口与更新；API 和权限仍由 Go 服务负责。Renderer 禁用 Node integration，启用 contextIsolation/sandbox，最小化 preload IPC，验证 IPC 来源；不加载任意不可信 Web 页面。在浏览器直接使用同一套登录、文件和终端体验。依据 [Electron 安全指南](https://www.electronjs.org/docs/latest/tutorial/security) 实现。

## 8.2 API 建议
```text
GET  /api/v1/hosts
GET/POST /api/v1/sessions
GET  /api/v1/sessions/:id/snapshot
GET  /api/v1/sessions/:id/events?after_seq=N
WS   /ws/v1/sessions/:id        # 事件多路复用与命令收发
GET  /api/v1/plugins
POST /api/v1/sessions/:id/panels
POST /api/v1/agents/:binding/messages
POST /api/v1/approvals/:id/reply
POST /api/v1/devices/:id/leases
GET  /api/v1/sessions/:id/artifacts
GET  /api/v1/artifacts/:id/content
POST /api/v1/artifacts/publish
POST /api/v1/media/:streamId/whep # 授权代理示意
```

事件封装示例：`{seq, sessionId, source, instanceId, agentBindingId?, nativeTurnId?, type, ts, payload}`，类型包括 message.delta、message.completed、tool.started、tool.completed、approval.required、agent.status、serial.rx、device.status、media.status、artifact.created。真实 Harness request ID 与统一 requestId 映射；消息重试要先确认是否被接受，未知结果不自动重播。串口命令亦不盲目重送。大日志分块，丢失窗口提示 seq 缺口，并可回读文件。

## 8.3 安全与运维
- 仅 TS 私网。所有远程入口 HTTPS/WSS，登录会话与短时令牌；RBAC 至少 Owner / Operator / Observer，按主机、Session、Agent、设备、插件授予 observer/read/write 权限。
- Agent approval 请求按 native ID 一次响应，后台无人审批时等待或拒绝；不把权限提升为 bypass。Observer 不可调用串口写、Shell、ADB、Telnet、上传或控制屏幕，也不应获得其他 Session 文件。
- Token 只留服务端/安全存储；日志脱敏；连接关闭时释放写 lease，超时/重连可重新获取并拒绝过期令牌。来源检查、限流、审计、撤销和会话隔离必须做负例测试。
- 健康检查 /healthz、结构化日志、Daemon/子进程管理、版本协商、连接测试、诊断导出。Windows 以正常用户权限运行，只有实际所需设备驱动才单独获取授权；异常退出不得留下无主端口或进程。

# 9. 工程结构与测试策略

建议独立仓 `JJRemote`，按模块组织；后端与前端协议版本一起发布。先用现有 GC adapter 的接口和测试参考，不把两个项目强耦合。

```text
JJRemote/
  cmd/jjremote/             # Go 启动入口
  internal/gateway/         # HTTP、WSS、认证、路由
  internal/session/         # SQLite / EventJournal / Lease
  internal/plugin/          # registry、manifest、生命周期
  internal/agent/{codex,claude,opencode}/
  internal/device/{serial,adb,serialadb,telnet,terminal}/
  internal/media/           # 源适配、MediaMTX控制/鉴权
  internal/artifact/        # 受限文件服务、preview/index
  web/src/{shell,plugins,sdk,api,components}/
  desktop/                  # Electron主进程/preload/打包
  schemas/                  # versioned protocol
  tests/{unit,integration,e2e,bench}/
  docs/                     # ADR、部署指南、验收记录
```

测试分四层：adapter 协议 fixture（快速模拟）→真实 CLI/本机设备联调→两台电脑与手机跨网验收→持续30分钟和24小时稳定性测试。GitHub Actions：Windows/Linux 构建、Go test/vet/race（环境支持时）、前端类型检查/单元/E2E、Electron build、依赖及必要的密钥扫描。所有 PR 做最小可复测的增量测试；真实设备/真实模型验收由独立 staging 执行，不以 CI 夹具替代。

关键故障注入：浏览器断网30秒/5分钟、Gateway重启、Agent忙/拒绝/崩溃、不同原生ID错发保护、设备拔插、串口占用、视频源停止、路径越界、慢客户端、两人同时写、超过文件配额。确认无重复提交/串话、原native ID恢复、其他 Panel不被故障拖跨。

# 网络架构决策

**Tailscale 优先、兼容 N2N。** 用户于 2026-12-25 22:04 修订先前 TS-only 要求，仍不开发独立 JJRemote Relay Server。控制、文件、媒体通过用户授权的现有 overlay；开发默认 loopback。TS 模式精确验证 Tailscale IP，N2N 模式要求运营方指定现有真实接口、唯一静态 IPv4 地址和 /24–/30 精确子网，启动和每次 HTTP 请求/WSS 握手再检查接口；远程必须 TLS、精确 Host/Origin、应用身份/权限/审计。N2N 直接来源 CIDR 校验不代替操作系统 ACL。两种模式互斥，无自动网络安装/路由/ACL 修改；不将 an arbitrary public /8 整体认作私网。媒体路由与 ICE/延迟后续分别实测；无自研 relay/TURN 或公网入口。

# 10. Alma 借鉴后的工程约束（2026-12-25 确认）

完整评审见 [Alma 架构借鉴与落地建议](alma-architecture-review.md)。以下作为 JJRemote 后续实现及验收的约束，已通过的基础框架不重写。

## 10.1 单一权威状态账本

- Gateway 持有权威业务状态与 SQLite 事件日志，业务状态更新和对应事件在同一个事务中提交；任何客户端不独立维护可写业务数据库。事件采用 Session 内递增 `seq`，身份层级为 `LabSessionID / AgentBindingID / nativeSessionID / turnID / itemID`，命令携带稳定 `clientRequestID`；不依赖不同电脑的物理时钟排序。
- Snapshot 与事件游标必须来自同一一致性边界，并带 `watermarkSeq`，客户端从 watermark 后恢复事件；来自较早请求的快照、缓存元数据更新、重复事件均不得覆盖较新已收到的回复。删除/回滚须显式 tombstone 或权威版本切换；乐观发送由稳定 request key 与最终服务端记录合并。发现 seq 缺口先恢复并校验，不能悄悄跳过。
- 断线恢复不是重新发送 Agent 请求：持续保存请求接受与原生 turn 确认状态，对不确定执行显示明确状态，查询历史后人工决定，不自动重播。命令、设备写、审批和租约使用独立幂等标识与真实身份。

## 10.2 独立 Gateway、原生 Agent 与插件生命周期

- Go Gateway 是常驻服务；浏览器及桌面壳只做展示、输入和订阅。关闭界面或暂时断网不得中断活跃任务；受控 Agent、终端、媒体和设备采集进程分别管理、按需创建、带健康检查和可观测启动/退出原因。闲置回收不得结束活跃任务或丢失原生身份；Gateway 退出/主机崩溃的恢复能力须按各 Harness 实际限制验证。
- HTTP/REST 提供查询、快照、回放和控制；WSS 作为低延迟推送，与 REST 共用事件结构和校验；断开可从已确认游标继续。发送端与订阅端通过授权 scope 严格隔离；缓压、慢客户端、超大文件/媒体数据不得阻塞 Agent 和控制事件。
- 插件 manifest 需声明 capabilities、调用输入与权限分类，通过简短索引按需发现详细 CLI/MCP schema 或技能文档。读/写/危险命令拥有独立 ACL、租约与审批；不因动态加载能力而扩大权限。先验证是否真的减少无用上下文，不预承诺 token 或 cache 命中率。

## 10.3 同契约测试、真实验收与事故复盘

- Go 和 TS 共享可版本化协议样例、schema、测试向量；若后续增加原生 UI，新增端沿用此测试矩阵。最少涵盖事件乱序和重复、旧快照晚到、切换会话、乐观气泡、删除/回滚、丢失或重复 delta、断线恢复、未确认请求、并发/权限与设备写租约。
- 在 docs/postmortem/ 记录实际事故：版本、最小复现、影响、证据、根因或未定项、修复提交、回归测试与复测状态。在改相关模块之前检索已有复盘；新回归必须加入 CI。无证据不得捏造根因或实测通过。
- 两路视频独立流与控制/日志事件隔离，保持既有 Tailscale/Headscale 或明确授权 N2N 私网，不自建 Relay Server；实际直连/DERP、WHEP/ICE、解码与时延必须验证。

## 10.4 UI 技术选型

V1 保留 React/TypeScript，Electron 使用同一套 Web build 的瘦壳。Alma 原生 Go/MyGo 与 WASM 是后续性能对比对象；不提前引入第二套 UI、不盲目迁移。基于真实双视频+Agent+串口负载比较启动时间、内存 PSS/RSS、CPU/GPU、帧率、输入延迟、移动端与插件开发成本，再决定是否调整。Tailscale 优先及现有 N2N 兼容的网络决策不受此选型影响。

# 11. 主机和原生会话双层连接（用户确认 2026-12-25）

[Host / Agent / Native Session 浏览器设计](host-session-browser.md) 为独立模块，区分 Host 地址与鉴权、Engine 能力发现、原生 Session 连接。身份为 hostId + engine + profileScopeId + nativeSessionId；连接必须附着原 ID，不自动换线程。用户明确要求两种模式：调试模式，每条原生 Session 在 Gateway 参控入口最多一个持有独占写租约的客户端；旁观模式，多用户仅实时观看，禁止交互注入、审批、中断及状态修改。授权和写租约 (fence) 由 Gateway 执行，原生 TUI/Desktop 若无法安全协调独占控制，只能旁观或提示不支持调试。客户端关闭不杀后台任务，未知请求不盲重发。使用已有受控 TS/N2N overlay、事件账本、游标回放和权限体系。
