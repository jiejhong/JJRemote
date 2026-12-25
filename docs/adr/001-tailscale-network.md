# ADR-001：Tailscale 优先，兼容现有 N2N 私网，不自建 Relay

状态：已决策（2026-12-25）；22:04 用户修订先前 TS-only 决策。

## 决策

- Tailscale / Headscale 是首选远程组网，使用已有地址、ACL、NAT 穿透、必要时 DERP。另支持用户已部署的 N2N 私有 overlay，静态地址配置由用户现有 N2N 工具负责。JJRemote 不开发、安装或配置任何 Relay Server、N2N supernode 或额外 TURN。
- 控制、日志、文件和媒体使用相同的应用层身份、权限、TLS、审计和独占写租约。网络路径不是登录凭据。Web/Electron 以直接 HTTPS/WSS URL 访问 Gateway；不区分原生 Agent 协议的上游网络。
- 默认 127.0.0.1。远程必须显式选择一种 overlay 模式。TS 校验本机实际 Tailscale IP 和精确 Host；N2N 要求操作员明确指定已受控的现有接口名、唯一静态 IPv4 地址及精确 /24 到 /30 子网，不把整个 an arbitrary public /8 或任意公网地址视为私网。
- N2N 在启动及每次新 HTTP 请求/WSS 握手时校验实际接口处于 UP、非 loopback、地址唯一且掩码/网络匹配；直接来源 IP 必须属于显式子网，拒绝伪造代理头、其他网段、广播/网段地址、无 TLS、错误 Host/Origin。接口不匹配则拒绝，不更改系统接口、路由、hosts、ACL、防火墙。配置人必须确认接口确是现有受控 N2N overlay；应用不宣称能验证驱动/社区成员身份或控制操作系统入站路由。
- 真实 HTTPS/WSS 与 WebRTC 仍要求正确 TLS 证书、应用鉴权、会话范围、网络 ACL；不开放原始 ADB、Telnet、Agent RPC 或媒体设备端口到公网。
- 媒体后续单独验证：TS 路径记录 direct/DERP，N2N 路径记录实际 edge/supernode 可达性与 ICE、解码、延迟，不用任何模拟媒体证明真机连通。跨主机/手机验收仅在用户授权的隔离网络中进行。

## 验收

- 本地默认启动、受控合成 TS/N2N 地址/接口验证、HTTPS Host/Origin、直接来源、scope/RBAC 与租约拒绝；错误配置无 listener。
- 独立隔离的真实 TS 与 N2N 联调，桌面/手机跨机 HTTPS/WSS、恢复、未来文件与双路视频另验。不擅自绑定公司共享地址或创建网络。

参考：[Tailscale](https://tailscale.com/kb/) · [Headscale](https://github.com/juanfont/headscale) · [N2N](https://github.com/ntop/n2n) · [MediaMTX WebRTC](https://mediamtx.org/docs/read/webrtc)。
