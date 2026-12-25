# ADR-001：仅使用 Tailscale / Headscale 进行远程组网

状态：已决策（2026-12-25）

## 决策

- JJRemote 不构建、不部署自有应用层 Relay Server；不为 MVP 另建 TURN 服务。
- 开发主机和远程客户端均加入用户授权的 TS Tailnet（可用 Headscale 控制面）。Tailscale 负责地址身份、NAT 穿透、必要的 DERP 转发；我们不重复实现打洞和消息中继。
- Web/Electron 访问 Go Gateway 的 Tailnet 地址/经用户配置的内网域名，保留应用层身份、短期授权、资源 lease、审计和 HTTPS/WSS。TS 网络隔离不能代替应用鉴权。
- WebRTC 的信令与 2 路媒体使用 Tailnet 可达地址，实际候选、连接、码率和延迟须在两台主机及手机实测。如 TS 走 DERP，显示链路/媒体质量而不是增加不可控的自建代理。
- 原始 ADB 5037/5555、Telnet、Codex RPC、COM 控制、媒体服务管理口不暴露给网页或公网；Gateway 按授权代理。没有 TS 连通性则告知用户接入其 Tailnet，不自动启用公网隧道。
- 本机开发默认 127.0.0.1。部署者显式绑定已验证 Tailnet 接口，TLS 证书正确校验，控制接口无默认匿名访问。

## 验收

- DESKTOP ↔ REDMI/Mac/手机 Tailnet 内 Web、WSS、文件下载和双路 WebRTC 成功；观察 30 分钟与断网恢复。
- 验证不同 Tailnet 身份和不同 Session 之间访问拒绝；篡改 token、跨站 WebSocket、原始设备端口访问、过期 lease 不能取得控制权。
- 按实际网络条件记录 TS 直连/DERP、ICE 成功、有效带宽、画面延迟，网络不满足时明确提示和降码率，不擅自开放端口。

参考：[Tailscale 文档](https://tailscale.com/kb/)、[Headscale](https://github.com/juanfont/headscale)、[MediaMTX WebRTC](https://mediamtx.org/docs/read/webrtc)。
