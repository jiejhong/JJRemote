# TS-only 媒体路径预验（未执行）

本探针不属于 PR1 的功能范围；在已授权的测试主机空闲时，作为 PR7 双视频开发前的兼容性门槛。只使用明确标注为模拟的 H.264 测试图与 UTC 时间戳，禁止采集真实设备或私人屏幕。保持 ADR-001：不部署 JJRemote Relay Server 或额外 TURN，不改主机全局防火墙、DNS 或现有网络。

## 条件

- development host/测试主机与远端浏览器在同一预期 Tailscale / Headscale Tailnet，验证双方身份和路由，而不是只看域名。
- 单路 MediaMTX 临时实例与 H.264 Baseline (无 B-frame) 720p25 模拟源。使用测试专用 TLS 信令入口、随机授权令牌及 Tailnet 可达媒体地址；静态 UDP 候选优先，实际配置以已安装版本为准。禁止公网监听，禁止绕过 TLS。
- 验证 MediaMTX 的 webrtcAdditionalHosts 包含 Tailnet 可达地址，媒体端口只向已授权 Tailnet 客户端开放，不公开管理接口。若现有权限不允许配置媒体端口，记录阻塞，不修改全局权限。

## 60 秒可复测证据

1. **信令**：记录 WHEP/HTTPS 状态、TLS 验证和连接时间。HTTP 成功只表示信令，不算画面通过。
2. **媒体**：浏览器 RTCPeerConnection.getStats() 记录选中 candidate pair（地址及协议、candidateType）并检查实际 Tailnet 可达路径，采集 0、15、30、60 秒 inbound-rtp 的 bytesReceived、framesDecoded、framesDropped、framesPerSecond。要求解码帧计数持续增长，并肉眼确认标注的 UTC 时钟持续更新；不是仅判断 video 标签存在。
3. **TS 路径**：同一测试窗口留存 tailscale ping/status 的 direct/DERP 证据（脱敏并区分 TS DERP 与 WebRTC ICE candidate type）；记录 RTT、有效码率及画面 P95 延迟。TS 可能是 DERP，浏览器 ICE 不应因此被错误描述为 TURN。
4. **重连与隔离**：关闭页面、重开仅恢复测试流；不同 Tailnet 身份/失效令牌拒绝连接，其他主机服务不受影响。完成后关闭临时源、监听和测试实例，保留报告。
5. **分类结果**：信令成功但无解码帧=排查 ICE、Tailnet 可达地址及媒体路由；解码成功但性能不达标=比对 direct/DERP、码率、编码和终端能力；两者均通过才进入双路视频试验。出画不代表双路并发或真实设备画面/PTS 已通过。

官方依据：[MediaMTX WebRTC 连通性](https://mediamtx.org/docs/features/webrtc-specific-features)（信令与媒体独立、静态 UDP、补充可达地址）；[Tailscale 连接类型](https://tailscale.com/docs/reference/connection-types)（直连/转发路径与性能不同）。
