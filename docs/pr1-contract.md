# PR1 工作台实现约定（v1）

PR1 只实现可实际运行的本机研发工作台，所有插件是明确标注模拟的、编译时内置 Provider。没有原生 Agent、真实设备、Shell/ADB/Telnet/视频、Electron 或远程网络服务。后续功能必须逐 PR 真实验收，不以模拟替代。

## 运行及身份边界

- HTTP 默认 `127.0.0.1:8314`；仅接受明确的 loopback IP（IPv4 或 IPv6），禁止监听公网、Tailnet 地址及所有接口。后续 TS-only HTTPS/WSS 需作为独立安全功能验收，PR1 不增加应用 Relay、TURN、端口映射或任何网络配置。
- 首次启动创建随机 32 字节的本地 owner token，保存于私有 data 目录的 `owner-token`，不打印值。API 使用 `Authorization: Bearer <owner-token>`，浏览器只在 JS 内存保留 token；页面刷新主动重新登录，非敏感的选中 Session ID 可存 localStorage。
- PR1 只有一个 Owner，尚未实现多用户身份及 Owner/Operator/Observer RBAC。Owner 可访问自己的所有 Session；Panel 操作必须匹配 URL 中所属 Session，不可通过跨 Session ID 访问或写入另一个 Panel。浏览器请求拒绝非 loopback Host / 跨 Origin，无 CORS 放行，JSON 输入限制 32 KiB，API 响应不缓存。
- 使用私有用户目录；Unix 检查 data 目录仅 owner 权限（0700）及 token/DB 私有普通文件（0600 创建）；Windows 使用当前用户配置目录和继承 ACL，不声称已实现 Win32 ACL 管理，不应放共享目录。
- `/healthz` 只返回状态，不返回路径/secret；静态 UI 非敏感，业务 API 需 token。没有原始 terminal、agent、device 或文件系统 API。

## 版本化静态插件

Manifest v1 结构见 [schema](../schemas/plugin-manifest-v1.schema.json)。后端 `internal/plugin` 注册 ID、版本、API version、Panel 前端标识、Provider、capability 列表、multiInstance、simulated、configSchema 及配对的配置校验器/纯模拟处理函数。未知版本、重复 ID、重复 capability、非模拟 Provider 均拒绝注册。

`Registry.Invoke` 校验精确 plugin ID+version+capability；当前 Demo echo 的输入只允许 `{"text":"..."}`（1–500 字），不执行任何命令，只返回带“模拟回显：”前缀的文字。新模拟插件可通过后端静态注册和前端 `web/src/plugins/registry.ts` 注册组件及创建表单字段接入，Session Store、Gateway 路由与通用工作台不按 plugin ID 分支。实际 schema 字段由后端校验器执行，JSON Schema 是版本化元数据，不是动态代码。

SDK v1：`PanelContext{sessionId,instanceId,permissions}`、`invoke(method,params)`、`subscribe("session.events",cursor)`。订阅为有界 REST cursor 拉取；不是实时 WebSocket server。Shell 获取 snapshot 后每 900 ms 读取事件页，断线持续尝试，在有变化/缺口/游标冲突时取得一致快照。不会在网络错误后自动重放写操作。Provider 安全权限由 Gateway 校验，不能相信前端权限提示。

## API

以下 JSON API 需 Bearer token；全路径前缀 `/api/v1`。

| 方法 | 路径 | 输入 |
| --- | --- | --- |
| GET | /plugins | — |
| GET / POST | /sessions | POST `{title}` |
| GET | /sessions/{sid}/snapshot | Session、Panel 全量一致快照 |
| GET | /sessions/{sid}/events?after_seq=N | 升序至多 100 条，`latestSeq,hasMore` |
| POST | /sessions/{sid}/panels | `{pluginId,config}` |
| POST | /sessions/{sid}/panels/{pid}/close | `{}` |
| POST | /sessions/{sid}/panels/{pid}/reopen | `{}` |
| PUT | /sessions/{sid}/layout | `{expectedSeq,columns:1或2,order:[全部打开的Panel ID]}` |
| POST | /sessions/{sid}/panels/{pid}/invoke | `{method,params}` |

401 无效认证；400 格式/参数不合法；404 Session/Panel 不存在或归属不符；409 乐观并发冲突、闭合 Panel，或游标超过最新序号；422 未支持的插件/版本/方法。禁止未知 JSON 字段、尾随文档及非 JSON 对象。关闭/重开同一状态幂等。布局写入需符合 snapshot 的 seq 以及打开 Panel ID 的完整无重复集合；失败事务不改变任何排序。

## 持久化与布局

SQLite WAL + foreign_keys + synchronous=FULL，schema user_version=1。Session 保存标题、列数、单 Session 最后 seq；Panel 保存所属 ID、plugin ID/version、配置、排序、关闭标志、最近模拟回显；每次有效变更与事件同一事务提交，seq 从 1 开始连续递增。两种布局与排序、关闭/重开状态在刷新与 Gateway 重启后恢复。拖动卡片的 ⠿ 或方向按钮调整顺序；宽屏单列/双列，窄屏自动单列。关闭保留原实例及数据，每 Session 最多 64 个（含关闭），PR1 未提供实例永久删除。

PR1 事件是模拟工作台的有界读取日志，不是设备串口/媒体流；SQLite 中不保存媒体帧或真实模型输出。长期事件 retention、资源租约、TLS/Tailnet、真实 Agent 与设备适配在后续阶段落地。
