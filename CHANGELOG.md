# Changelog

所有重要变更记录在此。版本号遵循 [Semantic Versioning](https://semver.org/lang/zh-CN/)，
格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)。

## [Unreleased]

## [1.3.0] - 2026-12-03

### 新增

- **离线率分组规则**：仅自建节点（含线路机）按时间槽计算 30 分钟离线率（支持 `MinSlots`、`MinCoverage`、自适应缩容与抗抖动分槽），严格大于
  70% 剔除出当前分组（离线视图可见、不发布订阅），恢复需 ≤50% + 连续 2 槽在线 +
  1 轮观察 + 最短停留；样本不足保留冷却状态不动作，探针引擎错误样本不计入、单轮引擎错误
  ≥30% 冻结变更。恢复按当时送中结论归组（送中优先）。每次变更写 `group_change_log`。
  配置见 `monitor.offline_rate.*`。
- **记录与日志接口**：新增延迟序列、单节点探测记录、家宽独立记录（列表/详情）、
  分组变更日志、离线率 5 组只读 GET 接口；`monitor/status` 与 `summary` 追加离线率
  字段与计数。前端新增「记录与日志」页签（uPlot 延迟曲线、家宽记录、离线率、
  分组变更日志）。
- **链式分段记录**：链探测结果落盘 `chain_history`，分段延迟用各段直连实测并标明
  来源，失败段定位（transit/landing/exit）；整链同规则计算离线率。
- **数据层**：`probe_history` 补稳定 `node_id`、`node_type`、`fault_type`、
  `offline_reason`、`probe_kind`、`run_id` 列与索引；新增 `group_change_log`、
  `node_events`、`offline_rate_state`、`probe_history_hourly` 表；保留期清理
  （原始 30 天 / 测速 90 天 / 流水与小时聚合 180 天）。
- `AtomNode` 增加 `is_self` 与离线率字段，内外部节点在原子池可区分。
- **CI 门禁与环境诊断**：`.github/workflows/docker.yml` 增加 `pull_request` 触发、
  前端 `npm ci && npm run build` 验证与 `go vet ./... && go test -race -count=1 ./...` 门禁；
  新增 `/api/utils/env` 返回运行时 `singbox_available` 状态；`/api/substore/mode` 返回 `enabled`，
  `/api/sub/snapshot/status` 返回 `substore_enabled`。

### 变更

- **多 NAT 同宿主节点身份隔离**：以 `vps_id` 或 `(host, port, scheme)` 复合键隔离同 IP 多 NAT 实例；
  缺失显式标识时仅在同宿主唯一匹配 `private_port` 才映射 `HealPort`，多候选直接阻断并告警。
- **阿山工业风与契约对齐（P2）**：按统一规范完成全部前端页面、抽屉与顶栏版本元信息收口
  （移除 `App.css` 冗余样式、统一表单与三吸附表格、支持多线路芯片单条钻取与 IPv6 端口解析、
  对齐未测/离线/禁用 Sub-Store 态展示及 `singbox_available` 环境状态）。

### 修复

- **并发竞态与生命周期**：消除 `api`/`monitor`/`logger` 共享指针数据竞态，补齐 `Shutdown` 与
  后台协程取消退出；全仓测试包接入 `TestMain` 临时目录与环境变量隔离，零源码树污染。
- **配置持久化与单文件挂载兼容**：统一通过备份回滚与就地覆写写入配置，解决单文件 bind mount
  `rename` 报 `EBUSY` 问题；`PUT /api/substore/config` 在只读挂载时自动持久化至 `data/substore_config.json`
  并在启动时回填，同时阻止提交脱敏占位符（`******`）覆盖真实密钥。
- **Sub-Store 禁用态与安全加固**：统一使用 `isSubStoreEnabled()` 运行时开关校验，禁用时
  `/api/substore/{manifest,shares,scripts,sync}`、`/api/sub/snapshot/warmup`、`/api/substore/sync-fivegroups`、
  `/api/substore/sync-threetier` 与 `/api/orchestration/chains/rebuild` 一致返回 `503 substore_disabled`；
  SSH 同步默认强制校验证书指纹（`SUBSTORE_SSH_FINGERPRINT`），`UpdateScript` 强制校验脚本名白名单并进行 POSIX 安全转义；
  `GET /api/orchestration/tabs/:id/preview` 默认脱敏节点凭据并在 `?reveal=true` 校验管理员权限；
  `GET /api/sub/:group` 增加空 store 保护（`503`）；`business` 轨道编译与发布严格排除外部机场节点；
  清理非测试源码硬编码服务商名、节点 IP/域名及 `InsecureSkipVerify: true`；修复 `CleanupDeadSocks` 精准匹配 socks 协议；
  修复 `handleHealPort`、`SetOnNodeAdded` 与 `RunSpeedTestOne` 逻辑边界；补齐 `APIServer`/`Scheduler`/`MCPServer`
  配置快照与编排器并发加锁保护。
- **探针引擎与拓扑对齐**：`CheckAbroadViaProxy` 增加应用层真实字节收发校验（含黑洞地址负向单测）；
  `buildLaunchOutbounds` 拦截 Reality Vision 直挂 VLESS-WS `detour` 并放行 SS-2022，`parseVLESS` 缺失 `fp` 默认设为 `ios`；
  阻断超期/缺失链实测回退合成在线；移除 `DetectNATRegion` 硬编码 IP 前缀与 `"JP"` 兜底，改为标签与 GeoIP 动态解析；
  `BuildTopologyOverview` 支持空 `Protocol` 从 URL scheme 兜底提取；`/api/monitor/residential/records` 优先使用 SQLite 最新实测样本并拦截零值时间戳。
- **验收契约对齐（前后端 & SubStore）**：延迟序列支持 `scope` 与稳定 `node_id`；`/api/sub/:group` 排除离线率剔除节点；
  `SyncGroups` 显式传全部已知分类实现空组清零；五组发布强制校验链两跳实测新鲜度；送中不确定状态保持上一轮结论并隔离。

## [1.2.5] - 2026-11-30

### 修复

- **VPS 版本探测永远拿不到 GitHub 数据**：`detector.go` 给 `api.github.com` 的
  子超时只有 3s，冷启动时 DNS + TLS 握手就吃掉大半，并发拉 3x-ui / Xray-core /
  Sub-Store 三个仓库时稳定超时，日志持续刷 `context deadline exceeded`。
  改为 8s。

## [1.2.4] - 2026-11-30

### 修复

- **家宽探测预算不足**：v1.2.3 把单次预算统一成 8s，但家宽实测 p50 在 2-6s，
  StarHub 甚至到 5.6s，8s 余量不够。改为按节点类型计算：家宽 `timeout + 4s`，
  线路机维持 8s；`CheckOnline` 的单次上限从 8s 放宽到 15s，避免把 12s 截断回 8s。

- **启动瞬间误报 TRANSIT-OFFLINE**：`filterActiveTransitNodes` 在首轮探测完成前
  读到的是零值结果，`Online` 全为 false，于是每次重启都刷一轮「主力直连节点离线」。
  改为检查 `TestedAt`，未探测过的节点不参与离线判定。

- **`/api/monitor/quota` 的 `split_check_limit` 写死为 1**：分流探测按
  `SplitCheckInterval` 节流（默认 30m，即每天 48 次），写死 1 会让计数永远显示超限。
  改为由配置间隔推导日配额。

## [1.2.3] - 2026-11-30

### 修复

- **家宽节点假离线**：`CheckOnline` 单次超时后直接判离线，家宽链路 p50 常在 2-4s，
  一次抖动就被记为离线，`/api/history` 里 Korea/Frontier/StarHub 等节点 40 轮出现
  11~14 次离线、15~19 次翻转。改为单次预算 `min(timeout, 8s)`、最多 2 次尝试、
  失败退避 400ms（本地沙箱端口仍未监听时 100ms 快试），并抽出 `shouldRetryProbe`
  纯函数便于单测。`engine.go` 的沙箱上下文从 `timeout+5s` 放宽到 `timeout*2+5s`，
  覆盖两次尝试。真离线节点（如 Verizon）仍稳定判离线，只是多花一次重试预算。

- **Business 快照每轮 warmup 报错**：硬编码列表里的 `Business` 在 Sub-Store manifest
  中并不存在（只有小写 `business`），导致每 2 分 20 秒刷一次
  `fetch rendered file 'Business' failed ... unsupported protocol scheme ""`。
  收敛为常量 `defaultSnapshotFiles` 并去掉 `Business`，10 处调用点统一引用。

- **删除自定义分组后快照残留**：`ashan-transit-priority` 删除后仍以 `failed` 状态挂在
  `/api/sub/snapshot/status`。新增 `SnapshotManager.Remove`，删除分组时同步清理内存
  缓存、元数据与磁盘快照文件；默认 share 不受影响。

## [1.2.2] - 2026-11-30

### 修复

- **端口变更备份落在容器可写层，容器重建即丢**：`/app/config.yaml` 是单文件挂载，备份写它旁边
  （`/app/config.yaml.bak.*`）不进持久化目录。改为写入 `data/config-backups/`（即宿主
  `appdata/vpn-probe/data/config-backups/`），可用 `VPN_PROBE_CONFIG_BACKUP_DIR` 覆盖。

### 验证

- 真机闭环实测（临时 dummy 节点，已清理）：端口未变 → `unchanged`；改成死端口 → 写盘 → 探测失败
  → `422 verification_failed / rolled_back:true`，文件回滚到原端口；在线节点 → `409 node_online`。

## [1.2.1] - 2026-11-30

### 修复

- **`/api/v1/nodes/port` 写盘在 bind mount 上必然失败**：原实现用「临时文件 + rename」做原子写，
  但生产里 `config.yaml` 是单文件 bind mount（`/mnt/cache/appdata/... -> /app/config.yaml`），
  对挂载文件 rename 直接 `device or resource busy`，实测任何端口修正都会 500。
  改为 O_TRUNC 就地写（调用方已有备份），写入失败就地回滚原内容，不留半截文件。

## [1.2.0] - 2026-11-30

### 新增

- **配置单一写入入口 `POST /api/v1/nodes/port`**：config.yaml 的节点端口从此只允许通过这个接口改。
  链路：校验参数 → 节点在线则拒绝（端口已被真实握手证明可用）→ 备份（文件名带来源标签
  `-api-port-<节点>`）→ 原子写（保留注释与其它字段，不用 yaml.Marshal 重写）→ 热更新内存与调度器
  → 真实 `ProbeOne` 验证 → 失败自动回滚并返回 422。审计记 `update_node_port`。

### 变更

- **端口对齐脚本改为「只检测 + 提交」，不再自己写文件**（`scripts/node_port_reconcile.py`）：
  检测到偏差后 POST 给 vpn-probe 执行，不再 `cp` 备份、不再 `docker restart`。
  这样同一份配置永远只有一个写入者、一套备份命名、一套审计。

## [1.1.0] - 2026-11-30

### 新增

- **`monitor.nodes` 支持 `private_port`**：公网端口会变、`vps_id` 可能缺失，但 NAT 私网端口是实例的
  真实身份。补上它之后，即使 vps_id 丢了也能用 `(host, private_port)` 精确反查当前公网端口。
  已写入实测值：`HK-HKG3-NAT` 25562→30021、`HK-HKG3-NAT-919` 58640→8443。
- **`/health` 暴露 `config_warnings`**：`port-drift` 与 `duplicate-endpoint` 不再只打 stderr，
  随健康检查一起可被监控采集（实测发现：只写 stderr 的话，重启后没人看得到）。

### 修复

- **端口对齐脚本的身份判定加固**（`scripts/node_port_reconcile.py`）：原逻辑按 IP 聚合 NAT 映射，
  并用 `remark` 含 vless/probe 作为候选提示——实测 10674 的映射带 `vless-heal`、10919 真正在用的
  `58640->8443` 反而没备注，于是把 919 能用的 58640 改成了兄弟实例的 25562，表现为
  「Reality 公钥/ShortID 校验失败」。改为 `vps_id` → `(host, private_port)` → 当前端口唯一回退
  三级身份判定，跨实例不再参考 remark；在线节点直接跳过；写回后 `/api/probe` 验证失败自动回滚。

## [1.0.9] - 2026-11-30

### 修复

- **同宿主多实例「端口串台」新增启动校验**：`HK-HKG3-NAT-919` 的 URL 一度被写成兄弟实例的
  `25562`（public_port 声明本身也没跟着改），握手打到别人的 Reality 服务，报
  「公钥/ShortID 校验失败」——看起来像密钥损坏，实际是端口串台；`CheckPortDrift` 只比对
  `public_port`，对这种两边一起错的情况无能为力。新增 `CheckDuplicateEndpoints()`：不同节点
  撞同一 `host:port` 且 UUID/ShortID 不同即打印 `[CONFIG-DUPLICATE-ENDPOINT]`。

### 运维

- 修正 `HK-HKG3-NAT-919` 的 URL 端口 `25562 → 58640`（第 2 次出现该回归，怀疑由外部自愈/同步
  脚本改写 config.yaml 引起，已加校验便于下次第一时间定位）。

## [1.0.8] - 2026-11-30

### 修复

- **指纹把链式原子算进去，稳定窗口永远等不到**：链式原子每轮巡检随「线路机拉家宽」探测成败
  出现/消失（50 条链路逐轮抖动），集合每分钟变一次，`1.0.7` 的 120s 稳定窗口因此永不满足，
  自动重发退化成不触发。指纹改为只统计 transit / residential 原子，排除 chain——链式名单本来
  就在每次发布时按当时真实探测结果重建，不需要指纹驱动。

## [1.0.7] - 2026-11-30

### 修复

- **自动重发缺少稳定窗口，导致发布风暴**：1.0.6 一发现指纹不同就入队。实测启动后每 60s 入队一次
  （rev 32 → 33…），因为巡检进行中节点集每轮都在变（链式原子随家宽探完才出现），还可能把
  「全是待巡检」的空名单写进订阅。改为要求同一指纹**连续稳定 120s**、且当前没有在途作业
  （queued/running/verifying）才入队。

## [1.0.6] - 2026-11-30

### 修复

- **策略组名单不会随节点集变化自动重发（本次真正的根因）**：`vpnUserGroups` 只在「手改组定义」时
  发布，节点集变化（新增线路机、救活节点提升、送中翻转）不触发重发。实测最新发布作业停在
  `2026-11-28T14:26`，而 `HK-HKG3-NAT-919` 是之后才加的——它在探针里在线、在 proxies 里存在、
  `香港节点`/`手动选择` 都能看到，唯独「自建-线路机」组名单里没有，客户端永远选不到。
- 新增策略组名单漂移自动重发：每 60s 以发布时的同一套 filter 求值得到「profile/组名 → 成员」
  集合，压成有序指纹；与上次成功发布/已入队指纹不一致即自动入队发布，启动时先比对一次补历史欠账。
  失败不记指纹，下一轮继续重试；入队后记 `Requested` 避免每轮重复排队。

### 工程

- 新增 `internal/api/policy_autosync.go` + 单元测试（成员顺序无关、加节点必变、跨组跨 profile 不碰撞、
  状态文件往返）。

## [1.0.5] - 2026-11-30

### 修复

- 救援态主机状态徽标 `🔴 直连全断 (CF-WS 在线)` 在 116px 盒内折成两行（第二行只剩「线)」），
  正常态单行为 18px 高，观感不一致。状态徽标加 `whitespace-nowrap shrink-0`。

## [1.0.4] - 2026-11-30

### 修复

- **「已自动接管 / 活跃分发中」属于无条件假告警**：旧逻辑只要该主机直连全断且 CF-WS 节点在线，
  就宣称流量已切到救援通道。但流量是否切换由客户端决定，后端拿不到这个证据。改为只陈述可证事实：
  `🔴 直连全断 (CF-WS 在线)`、`直连全断 · 救援在线`、`可切至 CF-WS`。
- **线路 chip 与 tooltip 双数据源**：chip 读 `last_result.online`，tooltip 读 `diagnostic.status_text`，
  探测结果不同步时会出现「离线」chip 配「正常双向互通」提示。tooltip 改为以同一状态优先，离线时统一前置「离线」。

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
