# JJRemote 开发排期与验收

# 10. 开发排期（建议 20 个工作日）

以 **2 条并行开发线（后端/适配 + 前端/插件）和可用 development host、Windows test host、Mac/手机测试机** 为估算假设；Day 1 为确认开工后的第一个工作日。当前 PR1–PR3 已在 Draft 分支完成 Windows/Linux CI 验证；PR4 开发中，未合并或正式部署。若只有一个人串行开发，预留约 30–35 个工作日。专用屏幕采集/私有串口 ADB 协议未确认时，可能影响硬件功能里程碑；不阻塞其他模块。

| 工期 | PR / 模块 | 交付与验收 |
| --- | --- | --- |
| D1–D2 | PR1 基础框架 | Go Gateway、React shell、SQLite，Session/Panel/Plugin schema，鉴权基础；注册一个模拟插件，拖布局、保存并恢复。确认真实设备的视频源/串口 ADB 协议、三 CLI 版本、复用 GC 范围。 |
| D3–D6 | PR2–PR4 Agent 核心 | 三个原生 adapter 并行；至少两条各自原生会话精准发收/历史流式渲染/审批/中断；Claude 第三方真实模型、Codex/OpenCode真实原生，断线恢复。前端同一 chat panel 切换 Engine。 |
| D3–D7 | PR5 Panel & Device | docking布局、多实例、COM/UART、USB ADB、Telnet、本机 PowerShell；端口选择、原始日志落盘、只读旁观与写锁。串口ADB仅经验证设备协议后接入。 |
| D6–D8 | PR6 产物中心 | 文件列表、MD/PNG/PDF/MP4/log 预览与下载，发布 MCP/CLI；授权目录和越界测试，视频原件独立保存。 |
| D7–D10 | PR7 视频插件 | Android 或真实嵌入式设备屏幕、记录仪摄像头两路独立流；固定码流、重连，P95延迟/FPS/带宽测试；两个窗口可并排且互不阻塞。 |
| D11–D13 | **MVP 联调** | Windows development host 全功能 Web，Windows test host/手机远程；同一 Session 含3 Agent、双视频、串口/ADB/Telnet、产物，互不干扰，30分钟稳定及复联网恢复。 |
| D14–D16 | PR8/PR9 体验与桌面封装 | Electron同一build、tray/通知/安全preload，手机Tab布局，日志事件时间轴、断点续读、安全角色、私网部署说明。 |
| D17–D20 | V1 可靠性及发布 | 24h稳定性、权限负例、设备拔插/Agent崩溃、重复消息/跨会话隔离、视频延迟/日志完整性，安装包、升级回滚和操作说明。 |

第一周（D5–D6）优先演示三 Agent 原生 Web 对话和插件注册；约 D10–13 交付可操作的 Web MVP；D20 目标交付稳定 Windows V1 + Electron。未通过的硬件能力在 UI 显示不支持，不把模拟数据演示标成真机完成。

**关键依赖**：三 Harness 的官方/合法第三方配置、专用测试 Session、屏幕/摄像头源可读、可授权写入的串口/ADB测试设备、机间安全网络、允许独立测试。第一周确认屏幕实际来源（Android 与嵌入 Linux 的方法不同），否则当天调整采集插件方案。

# 11. 最终验收清单

- [ ] 三 Agent：每种≥2条原生 Session，分别进行两轮交互、消息正确对应、隔离；重连/重启后不切错会话、不重复发。第三方 Claude 真模型实际验证，不要求官方登录；区分现有任意 TUI 与工作台托管 Session。
- [ ] 远程：development host 服务本地运行，Windows test host 或 Mac 与 iPhone/PC 浏览器能访问；断网30秒和5分钟，恢复不丢历史、不重发命令，Agent继续后台运行。
- [ ] 插件：无需修改 shell 新增一个自定义模拟功耗 Panel 注册成功；同一插件多实例、拖拽布局、关闭/重开、Session 恢复验证；插件崩溃不影响工作台。
- [ ] 设备：两个串口并行读取、日志有时间戳；USB ADB 设备精准选取；串口ADB（实际桥接可用才过）、Telnet 端口交互；并行视频/终端不互相拖慢；两名用户写入权仲裁。
- [ ] 双视频：屏幕与摄像头独立播放，720p目标、录像/截图独立保存，画面/帧率/时延实测，停流与重连提示；带宽下降不拖死对话或串口。
- [ ] 文件：生成/显示/预览/下载、版本和hash一致，文件大于100MB可按Range访问（按源设备真实可用大小测试）；跨Session、路径遍历和junction越界访问全部拒绝。
- [ ] 权限：Observer 只能读，Operator 按 lease 写；设备命令和Agent审批有真实身份及审计，过期连接/重放/错误Session均拒绝。未授权来源无法访问原始 ADB、Telnet、Codex 或媒体接口。
- [ ] 打包：Windows Web、Electron同一前端同一API；全新测试账号安装、启动、连接、卸载不删除用户原始文档，24小时运行无失控资源增长；部署说明和复测证据随 release 一并交付。

## 网络范围确认

PR1 默认 loopback；V1 首选 Tailscale/Headscale，兼容用户现有 N2N 私网，无 JJRemote 自有 Relay Server。N2N 显式接口和静态 CIDR 支持在 PR9 实现，只通过合成接口/拒绝测试；真实 TS/N2N 独立隔离跨机验收后再部署。WebRTC 候选地址设为实际选定 overlay 可达地址并独立测试。不要开放原始调试端口。

## 第一阶段 PR1 的可交付最小范围

Go 服务、React/TypeScript Web shell、静态 manifest/统一插件 SDK、SQLite Session/Panel 持久化、实例新增/关闭、拖动布局保存、一个明确标注 Mock 的 demonstration Panel、基础身份权限与事件流。默认只监听 loopback；测试至少覆盖非法 manifest、重复 ID、错误 Session 访问、布局恢复、并发操作、重启恢复；Windows/Linux CI。真实 Agent 与媒体不在 PR1 宣称完成。

## Alma 评审后新增的 P0 可靠性门槛（用户已确认 2026-12-25）

保持三原生引擎 → 可靠性门槛 → 设备、产物、双视频 → MVP → 桌面封装的顺序。原表 PR 编号表示模块规划，实际 GitHub PR 编号因独立可靠性增量而顺延；首周演示目标不当作已经验收，工期在可靠性门槛实际结果后修订。具体设计见 [架构约束](ARCHITECTURE.md#10-alma-借鉴后的工程约束2026-12-25-确认) 和 [技术评审](alma-architecture-review.md)。

| 阶段 | 验收 |
| --- | --- |
| PR4 | Claude Code 真实 CLI、原生 UUID、两会话、精确 attach/resume、流式、interrupt、授权拒绝和真实 browser；夹具与真实第三方模型分开记录。 |
| 独立可靠性 PR（设备 PR 前） | SQLite 事务事件日志及 snapshot watermark、统一 Go/TS 合并契约、WSS 推送及游标重放。实现并测试会话错投、旧 snapshot 晚到、delta 重复/乱序、连接中断/重连、乐观发送合并、tombstone、未确认命令不自动重发、浏览器关闭后台任务继续。每次故障记录具体证据和复盘。 |
| 设备/产物/视频插件 | 复用同一权威 Session、权限、event envelope 与后台生命周期；按需加载 capabilities；测试两个视频流与串口及 Agent 同时运行不互相阻塞，文件下载/命令不得因重连重复。 |
| MVP 真机 | development host + Windows test host/Mac + 手机在 TS/Headscale 私网联调；断网30s/5min 后恢复，真实设备视频帧、时延、FPS与日志完整性独立验证。 |
| Electron/V1 | 复用同一 Web/API，瘦客户端无独立业务数据库；在真实双视频+Agent+串口负载下记录启动、PSS/RSS、CPU/GPU、帧率/延迟；对照实验而非提前改写 Go/MyGo。 |

- [ ] 旧快照不能抹去较新流式数据；事件/快照使用服务端单调序号而不是客户端墙钟；重复消息/乐观气泡只有一个有效身份。
- [ ] 客户端关闭或断开时后台运行不中断；进程崩溃后的未知接受状态不盲重发，准确展示原生恢复边界。
- [ ] 统一事件契约和跨端回归测试进入 CI，真实问题须有对应复盘及防复发用例。
- [ ] 通过真实 TS direct/DERP 路径的鉴权、媒体与控制并行测试；无另建 Relay/TURN 或公网调试端口。

## 新增 Host / Native Session Browser 门槛（2026-12-25 用户确认）

当前 PR6 设备插件开发保持原范围。其后优先完成 [主机/原生 Session 浏览器](host-session-browser.md)，然后产物和视频插件全面接入。实际后续 PR 编号顺延。

- [ ] 通过已配置 TS IP/DNS 与 HTTPS/WSS 认证连接指定研发主机，支持明确添加、保存、切换多个主机；错误 Host ID/凭据拒绝；无自建 Relay。
- [ ] 主机 → Agent 类型 → 授权原生 Session 列表 → 点击连接现有 ID，显示已安装/可连接/忙碌/权限/不支持等实际状态，精确 attach/resume，不自动创线程替代。已有活跃外部 TUI 如无安全接口不得冒称可调试。
- [ ] 每条原生 Session 一名调试者、多名旁观者，独占写租约及 fence 后端强制；跨 Host、跨 Session、Observer 写入、旧 lease 等负例全拒绝；两个并发申请只有一个成功，断线回收并可显式交接，后台任务继续且不重发命令。
- [ ] 至少两台主机/三个客户端、每种引擎至少两条已存在专用原生 Session，实际 Web 界面验收，区分 fixture/hosted model/任意个人 Desktop TUI 与真实跨机可达性。
