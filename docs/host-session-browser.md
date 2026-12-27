# Host / Agent / Native Session 浏览器与连接模式（2026-12-25 用户确认）

关联：[架构](ARCHITECTURE.md) · [排期](ROADMAP.md) · [Alma 评审](alma-architecture-review.md)。这是待实现的独立功能，接在当前 PR6 设备插件之后、产物和视频全面接入之前。PR2–PR4 已实现受控专用 profile 下 native ID 的精确创建/attach/resume；不代表已接管任意个人 Desktop/TUI 中的会话。

## 1. 第一层：连接研发主机

- 每台研发主机运行一个 JJRemote Gateway。Tailscale/Headscale 优先，也可由用户选定现有 N2N overlay；客户端直接填写 HTTPS URL（TS IP / MagicDNS 或 N2N 静态 IP / 受信 DNS 名称及服务端口）。示意：`https://desktop.<tailnet-domain>:<port>`。验证正确证书，不能跳过 TLS；默认 local loopback，远程明确选择 TS 或 N2N，两者互斥。N2N 必须明确实际接口名/IPv4/CIDR，不接受默认公网监听或自动网络修改。overlay IP 不是登录凭据；仍需应用身份、权限、审计。
- Host 列表保存显式添加的主机 URL、稳定 Host ID、显示名、协议版本、能力和在线状态。首次认证后取得 Host ID，重新连接须验证同一 Host ID 与可信证书，地址可能改变。每台主机凭据独立，不共享长时 token；不扫网络、无需公网 IP/端口映射、自研 Relay/TURN。后续可提供短时一次性配对码/二维码，仅在批准的主机与权限范围内。
- Host API `GET /api/v1/host` 返回鉴权后的身份、版本和能力；`GET /api/v1/agents` 返回已配置的 engine、版本、状态、授权 profile/workspace 及 discover/read/attach/stream/send/interrupt/approval 能力。已安装但未配置或未登录、版本不支持、启动失败要明确标记，不能声称在线。探测只读，不为列举而自动启动所有 Agent 或向用户个人登录目录搜索敏感历史。

## 2. 第二层：连接原生 Session

UI 主路径：`主机列表 → 选主机 → Agent 列表 → 原生 Session/线程列表 → 选择模式 → 进入`。支持按更新时间/标题与工作目录筛选、分页、刷新；列出允许访问的当前/历史会话及状态（idle/running/approval required/offline/unsupported），显示 native ID、已纳管或外部会话、是否存在调试者。已有鉴权的 Host 才可以查看授权 profile 的元数据/历史。未枚举的 Session 不应伪造成空或不可见的“新线程”。

- 统一身份为 `hostId + engine + profileScopeId + nativeSessionId`，不可仅以标题、cwd、LabSessionID 或 panelId 定位。原生 Session 可关联一个 LabSession，多个已授权查看者的 panel 都投影同一份会话；不能因为打开 panel 而产生新 turn/新原生会话。另有明确新建按钮，才允许创建新 ID。已绑定时重开同一 binding。
- `GET /api/v1/agents/{engine}/sessions?scope=...&cursor=...` 通过原生协议列出授权范围内身份及状态；`POST /api/v1/session-connections` 提交确切身份、LabSession 关联意愿和 `mode=observer|debug`，服务端重新查精确 ID、workspace、授权和能力，防止在列表与连接之间发生替换。返回 binding、当前 mode、权限、快照 watermark 和订阅 cursor。已经存在原生会话的 attach/resume 要严格同 ID，失败就报告，不自动换 ID 或发起新会话。
- Codex：已有 App Server 的真实 thread/list/read/resume 经验，绑定确切原生 UUID 和受支持的 app-server/profile；现有私有 Desktop 实例仅在其授权接口确实支持所需操作时接管。
- OpenCode：现有指定 server / profile 下真实 session API 与 SSE，按 `ses_` 精确识别及订阅；不写 SQLite 源数据库、不通过全盘扫描或猜 ID。
- Claude Code：受控 CLI stream-json 或已证实的 native 接口，明确 UUID 与 --resume、检查会话是否已 materialize 且符合工作区；若独立活动 TUI 正占用，禁止并行 --resume 写入，只有可证实且授权的单写控制转移才能进入调试。
- 如果原生 Harness 仅支持历史读取，标记历史旁观；如可安全订阅活动但无法输入，标记实时旁观；若无受支持的安全接入点，显示“不支持连接/待授权”，不假装可调试。正执行的实际原生请求未知时保留 uncertain，不盲重发。既有个人 profile 只能由主机端明确授权后列举，不能自动导出密钥/配置、未经批准接管个人会话或把原生 profile 直接复制到另一主机。

## 3. 连接模式：一个调试者、多位旁观者

P0 产品验收及当前外部会话调试差距见 [真实原生 Session 调试验收](native-session-debug-p0.md)。历史可读或新建专用会话通过均不等于已有原生 Session 调试通过。

用户明确要求两个连接模式，人数限制由 Gateway 权威执行，而不是浏览器按钮是否显示。

| 模式 | 人数 | 能力 |
| --- | --- | --- |
| 调试（debug） | 同一原生 Session 最多 1 个有效调试客户端（含同一用户的多个浏览器 tab） | 看历史、订阅实时输出、发送消息/原生注入、在授权范围内 interrupt/approval；按能力及权限再判断设备写入。 |
| 旁观（observer） | 多个同时在线（可按负载设资源上限，但非单人限制） | 仅授权范围内读历史/实时输出/状态，禁止发送消息、输入终端、回复审批、中断、删除、更改会话、设备写或其他状态改变。 |

- 每个原生身份维持一个原子的独占写 lease（owner/userID、clientConnectionID、leaseID、fence/generation、expiry）。日志或多个 panel 的重复绑定不会产生第二套 lease。旁观者请求调试，只有当前无人持有且主机确认可独占写时，原子获得写租约；否则显示调试占用和是否能申请转移。Owner 的正常管理权限不是直接绕过写租约的理由；明确释放/转移才改变 holder。多端进行并发申请必须恰有一个成功。
- 客户端 heartbeat 续约，超时有界地回收，显式退出或转移立即撤销；每个写命令携带 lease ID 和 fence，Gateway 在实际执行前再次核权限、scope、过期及版本，拒绝陈旧控制者。旧连接重连只能再申请调试权；如果其他人已接手，保持 observer。不得以 URL 参数或前端修改模式提升权限。
- 调试者离开或网络中断时，已接受的原生任务可继续后台运行；所有已接受/未知请求按稳定 requestID/turnID 查证，不因 lease 变更自动重送或取消。新调试者看到真实 busy/uncertain/待审批，再遵循 harness 状态机；命令只有在原生运行条件允许时才执行。
- 单写保证覆盖 JJRemote 管理的入口。**对一个仍可通过未受控本地 TUI/Desktop 输入的原生进程，不能承诺全局单写。** 必须确证原生接口支持所有权/输入仲裁，或让原持有人显式解除/交接，才允许远程 debug；否则仅 observer/不可接入。禁止抢鼠标、清空本地草稿、杀掉原用户进程或启动第二个相同 session 的 writer。
- 每位用户登录身份独立。Observer 不能访问隐私未授权的其他 Session/文件，也不能请求写租约、借 API 或 WSS 绕过限制，除非其角色明确信任为可申请调试者。每条命令审计 Host、原生 ID、身份、mode、lease fence 与 requestID；不记凭据。

## 4. 验收门槛

1. development host + Windows test host（或 Mac）至少两台已授权研发主机：客户端可手动添加 TS IP / DNS、切换 Host、显示 Host ID/在线/断线，错误 Host ID、证书或 token 拒绝。没有额外 Relay，不暴露公网。手机 Web 客户端使用同一协议。
2. 每个引擎至少两条已存在的原生 Session（专用测试 profile，不读取私人历史），列表分页选择准确，点击 A 与 B 时 native ID、历史及后续消息不串线；刷新/断线保留同一 binding；列表内未配置/不支持/未登录会明确提示。另测存在但仍由外部 TUI 使用的 Session：如果无法证实可安全接管，调试拒绝，旁观能力如实标记。
3. 三个独立客户端身份、同一原生 Session 同时测试：两个同时申请 debug 只一个成功，至少两名 observer 同时看到实时增量且所有写接口均 403/冲突；未获授权的用户连读也失败。不同原生 Session可各有一名调试者。不同 LabSession 对同一 native ID 不可绕过限制。
4. 调试者断网，任务继续；lease 过期后另一授权操作员获唯一控制权，原客户端重连仍可旁观但旧 lease/fence 写被拒绝；明确转移测试，busy/uncertain 不重复请求。记录实际原生 model fixture 调用数和持久事件 seq、真实浏览器 UI，真实 hosted 模型和私网跨机结果分开标注。
5. 使用 PR5 已验证的 snapshot watermark、WSS/REST 回放和 stable requestID；测试重连、重复消息、事件缺口、Observer 慢客户端不阻塞 debug。权限检查在 Gateway，包含 REST 与 WSS 命令路径。用 CI、真实浏览器和真实 CLI 逐项验收，不声称未测的实际个人 Desktop/TUI 已可接管。

目标体验：手机或者电脑选择一台研发主机，准确显示可用 Agent 和它的现有原生会话；选中原来的 Session 后，在明确旁观/调试模式下看实时进度或继续研发，不需要每次另开新线程，也不用切换到物理研发主机桌面。

PR9 新增 [N2N 精确接口配置](verification/pr9-n2n-overlay.md)，不改变 HostID/engine/profile/nativeID 身份、租约和 observer 权限；跨机真实验收在独立授权网络上进行。
