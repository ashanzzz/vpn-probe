# Changelog

所有重要变更记录在此。版本号遵循 [Semantic Versioning](https://semver.org/lang/zh-CN/)，
格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)。

## [1.0.3] - 2026-11-30

### 修复

- **同主机多实例「静默漏报」**：主机卡片只展示主力线路的 RTT，同 IP 上另一台实例
  （懒猫 HKG `#10919:58640`）单独掉线时页面毫无提示——修掉假告警后暴露的反向缺陷。
  现在每条线路 chip 各自带状态点与 `RTT` / `离线`，掉线实例直接标红并显示「离线」。
- **救援节点混入线路列表**：`lines` 原先在判定 `is_rescue` 之前就 push，CF-WS 救援节点会被
  当作一条普通线路列出。改为只登记直连线路。
- **沙箱冷启动瞬时失败**：高并发巡检时 sing-box 偶发来不及在窗口内监听端口，实测两条 HK
  线路同时报 `【引擎异常】启动沙箱失败 (wait for proxy port xxx ready)`。改为对「端口未就绪」
  换端口重试一次，非瞬时错误（配置/启动参数）不重试。

### 变更

- 副标题由「VLESS Reality 主力 + CF-WS 自动救援」改为「主力直连优先，全断才切 CF-WS 救援」，
  与聚合逻辑一致；统计卡「应急热备/排查」改为「全断才切救援」。

## [1.0.2] - 2026-11-30

### 修复

- **自建线路机大盘误判 CF-WS 救援节点**：旧判定用 `original_url.includes("ws")`，而所有自建线路机的
  SNI 都是 `aws.amazon.com`（含子串 `ws`），导致每一条 Reality 主力线路都被当成 CF-WS 应急节点，
  主机卡片丢失主力线路、并凭空渲染出「CF-WS 443 已自动接管」。改为只认 `is_rescue`、
  `CF-WS` 命名与真正的 `type=ws` / `network=ws` 传输参数。
- **主机级状态用单条线路代表整机**：同一 IP 上挂多台实例（懒猫 HKG `#10674` / `#10919`）时，
  只要其中一条掉线，整台主机就被标成「全部阻断 (CF救活接管)」，与下方线路列表自相矛盾。
  改为按全部直连线路聚合：任一在线即主机可用，全部直连失效才进入阻断态，并区分
  `CF救活接管` / `端口阻断` / `跨境拥塞` / `节点离线`。
- **配置端口漂移无告警**：`monitor.nodes[].public_port` 与 URL 端口不一致时静默放过。新增
  `CheckPortDrift()` 启动/热载硬校验，不一致即打印 `[CONFIG-DRIFT]`，并补单元测试。

### 变更

- 同 IP 多实例在主机卡片上按「实例ID:端口」逐条展示（如 `#10674:25562` / `#10919:58640`）。

### 运维

- HKG-919（实例 `10919`）URL 端口由 `25562` 修正为 `58640`。此前该端口指向兄弟实例 `#10674`，
  握手被对方 Reality 服务拒绝，探针报「公钥/ShortID 校验失败」，实际是端口写错而非密钥损坏。
- 修复后 5 条自建线路全部在线，`ashan-transit` 自建-线路机分组恢复为 5 条。

## [1.0.1] - 2026-11-29

### 修复

- VPS 管理：`monitor.nodes` 改为按 `vps_id` + 公网端口匹配，同宿主多实例（懒猫 HKG）不再互相覆盖同一个节点。
- 自建线路机大盘：补齐懒猫 HKG 实例线路（实例名不含 4837/IIJ 等关键词，此前被整批漏掉），并为聚合条目补类型定义。
- Sub-Store manifest 增加缓存，VPS 列表接口改为非阻塞，首屏不再被慢接口拖住。

### 工程

- 新增 `/api/version` 与带版本信息的 `/health` 覆盖测试。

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
