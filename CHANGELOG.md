# Changelog

所有重要变更记录在此。版本号遵循 [Semantic Versioning](https://semver.org/lang/zh-CN/)，
格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)。

## [1.0.0] - 2026-11-29

首个正式版本。项目此前以 `latest` 单标签滚动交付，从此按语义化版本发布，
镜像同时打 `vX.Y.Z` / `X.Y` / `X` / `sha-<short>` 标签。

### 核心能力

- 代理链接在线检测（TCP + `generate_204` 真实 RTT）
- 送中研判（Google NCR + Cloudflare trace 双路）
- ChatGPT / Claude / YouTube / 百度直连分流探测（仅展示，不参与分类）
- Sub-Store 4 分组自愈同步：在线自有 / 离线自有 / 在线送中 / 在线不送中
- MCP 双模式：本地 stdio 与远程 SSE/HTTP
- 快照预热与订阅拓扑校验

### VPS 资产与自愈

- 托管实例状态巡检：sing-box 版本、端口、运行状态
- VLESS + Reality 部署（`flow=xtls-rprx-vision`，iOS 指纹）
- 懒猫云 Hub 通道执行（WebSocket PTY + TOS 自动应答）
- NAT 端口申请、重发布与端口自愈
- **自动上线**：固定出口实例被纳管且未安装时，自动完成安装 → 暴露 → 冒烟 → 写配置 → 同步 Sub-Store
- 已装实例二进制升级（`POST /api/vps/repair`，只换二进制不动配置）

### 分类与安全

- 懒猫云实例按套餐/方案判定：`HKG-Premium*` = 固定出口线路机，`Global*`/`Residential` = 全球家宽
- 家宽网关硬拦截：禁止部署线路机、软件运维与生命周期操作
- 配置原子写：bind mount 单文件遇 `EBUSY`/`EXDEV` 退化为就地写入

### 工程

- 版本元数据（`version` / `commit` / `build_time`）通过 `-ldflags` 注入
- 新增 `vpn-probe version` 子命令、`GET /api/version`、`/health` 携带版本
- 前端顶栏展示构建版本徽标
- CI 按 semver 打镜像标签，tag 推送触发发布构建

### 修复

- 懒猫云实例误按「大杯」判为家宽，导致线路机被拒绝部署
- config.yaml 位于 bind mount 时写入失败（`device or resource busy`），节点重启后丢失
- 自动上线钩子挂在同步刷新路径，异步巡检不触发
- 自动上线安装的 sing-box 版本过旧（1.11.15），且 musl 主机未选 `-musl` 包
