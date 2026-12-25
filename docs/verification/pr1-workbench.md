# PR1 验收记录

本阶段测试仅使用模拟工作台 Provider、随机临时数据库及本机 loopback，不连接真实 Agent、设备、远程 TS 主机、视频源或生产服务。

## 自动化覆盖
- Go：静态 manifest 验证/重复 ID、未知版本、非法配置、模拟能力白名单及新增第二个 mock 的通用注册/投递；认证失败、跨 Origin/Host、跨 Session Panel 操作拒绝、错误 JSON/大小限制、未知 raw terminal 路径、闭合 Panel、布局 seq 冲突与重复 ID、SQLite 重开/权限检查、多线程并发事件连续及 100 条分页。
- Web unit：拖动排序纯函数与 Session/cursor 连续性。
- 浏览器 E2E（Playwright）：启动真实编译后的 Gateway，owner token 认证及两实例，实际 drag & drop，逐实例回显，单列/分屏与关闭重开；关闭服务、浏览器观察断线，再启动同端口同数据库，恢复后刷新并重新认证读取持久化，第二 Session 为空且互不污染，窄屏自适应。进程、临时数据均由测试清理。
- GitHub Actions 同一 suite Windows/Linux；Linux race。测试路径不产生私有设备/用户数据。

## 验收界限
通过模拟工作台代表真实前后端、SQLite 和浏览器入口可用，不代表 Codex/Claude/OpenCode、真实设备、视频或 Tailscale 跨机实现。实际 development host 本机安装及后续远程验收未进行；本机测试环境为获得授权的 Windows test host（Windows + Ubuntu WSL）。

## Windows test host 实测（2026-12-25）

| 环境 | 实际结果 |
| --- | --- |
| Windows amd64，Go 1.25.5 / Node.js 22.16 | Go 全量测试、vet、原生 EXE 构建通过；TypeScript/Vite build、2 条 Web 单元测试、真实 Edge 浏览器 E2E 通过（1 条完整场景） |
| Ubuntu WSL amd64，Go 1.23.4 | Go 全量测试、vet、race、CGO_ENABLED=0 原生 ELF 构建通过；实际本机 HTTP 启动、未认证拒绝、两个 Panel、回显、布局、更换进程后同数据库恢复及事件游标均通过 |
| npm 官方 registry audit | 修正依赖至 Vite 6.4.6 / Playwright 1.66.1 后 0 已知漏洞（该次审计） |

本机编译产物 SHA-256（仅记录实际测试文件，不作为跨语言/跨平台可重现 hash 承诺）：
- Windows jjremote.exe: 6511bb93edcd27df1f1e3cdb2931d83b268c773d0e6cf6381df5f9b59ec980f1
- Linux amd64: 37af9087e3876e1a8da0d51db5b4b68202c402af31188d5260bb5a8cc620fdfd

测试进程通过测试生命周期清理；无生产部署、未使用真实凭据/设备或内部模型。
