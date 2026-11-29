# 托管即自动上线（auto-provision）

懒猫云固定出口实例一旦被纳入托管，不需要人工点部署。vpn-probe 会在巡检时自动
完成「安装 → 暴露 → 冒烟 → 上线」整条链路。

## 触发条件

在巡检唯一出口 `inspectAndCacheVPS` 末尾调用 `maybeAutoProvision`，对满足全部条件的实例触发：

- `provider_id = lazycat`
- 判定为**固定出口线路机**（套餐/方案含 `premium`，或 category=固定出口）
- `status = not_installed`（已装好 running/stopped 的实例不重复安装）
- 实例未禁用、且有可用 IP

全球家宽网关（`Global Basic` / `Global-Residential`）永远不会被部署。

## 执行链路

1. **安装 sing-box**：目标版本 `1.14.6`；脚本内探测 libc，Alpine/musl 主机自动选
   `-musl` 资产；已装旧版会就地升级到目标版本。
2. **生成 VLESS Reality**：`flow=xtls-rprx-vision`，`sni=aws.amazon.com`，
   指纹使用 `ios`（规避 Chrome X25519MLKEM768 超大 ClientHello 在旧核心上握手失败）。
3. **暴露端口**：调用懒猫云 NAT 端口映射 API 申请/复用一个公网端口。
4. **真机冒烟**：实际握手 + 出网验证；失败时自动换一个公网端口重试一次。
5. **上线闭环**：写 `config.yaml` 的 `monitor.nodes` → 热注入调度器 →
   写入 Sub-Store 主订阅 → 立即纳入探针。

## 防抖与配额保护

- 同一实例 `inflight` 去重，不会并发部署
- 失败后 **30 分钟冷却**，避免反复安装烧掉 NAT 端口配额
- 单实例总预算 10 分钟
- 全局开关：`vps_hub.disable_auto_provision: true`

## 节点命名

`HK-HKG3-NAT-<实例ID后3位>`，例如 `HK-HKG3-NAT-919`。

用宿主节点名而不是实例名，避免「大杯」这类中文营销词进入节点名；末尾带实例号片段，
保证同一台宿主上的多台实例互不覆盖（`10674` 已占用 `HK-HKG3-NAT`）。

## bind mount 的 config.yaml

容器内 `/app/config.yaml` 是单文件 bind mount，`os.Rename` 覆盖会返回
`device or resource busy`，导致节点只进了 Sub-Store 与内存、重启即丢。
`atomicWriteFile` 对 `EBUSY`/`EXDEV` 退化为就地截断写入 + `fsync`。

## 已装实例升级二进制

`POST /api/vps/repair`：

```json
{"vps_id": "10919", "version": "1.14.6"}
```

只替换二进制，不改配置与 Reality 密钥。

## 验证记录（2026-11-29）

```
[AUTO-PROVISION] 实例 10919(HKG3大杯0.1折) 已被托管且未安装，开始自动上线：HK-HKG3-NAT-919
[AUTO-PROVISION] ✅ 10919 自动上线完成: node=HK-HKG3-NAT-919 url_port=58640 substore=true

HK-HKG3-NAT-919  Status: [ONLINE] (latency: 244ms)
                 GFW check: [不送中] (exit: HK, 216.236.60.76, 机房)
```

升级后 `sing-box version 1.14.6`，Sub-Store 主订阅节点数 4 → 5。
