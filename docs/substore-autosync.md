# Sub-Store 自动更新与分享链接自检

## 这条链路为什么会坏

自建节点里有 NAT 机（懒猫云 HKG-3）。这类机器对外只有 `公网端口 -> 私网端口` 映射，
节点 URL 必须写**公网端口**。三个环节任何一处不同步，就会表现成「节点挂了」：

1. **私网端口**：`sing-box` 实际监听 `30021`（`/etc/sing-box/config.json`）。
2. **NAT 映射**：PVM 里 `30021 -> 25562`（remark `vless-heal`）。
3. **节点 URL**：`config.yaml` 的 `nodes[].url` 曾经还写着 `15088`（历史端口）。

实测症状：`dial tcp 216.236.60.76:15088: connect: connection refused`，
探测判定 OFFLINE，随后自愈把「节点 URL 的端口」误当成私网端口去重发布，
于是又生出一条 `15088 -> 10815` 的无效映射和一个 `:10815` 的重复节点。

另一个坑：Sub-Store 反代对 `User-Agent` 有白名单。
`Python-urllib/3.x` 直接 403，`Go-http-client/1.1` 才 200。
所有对 Sub-Store 的脚本调用都必须显式设置该 UA。

## 现在的自动更新是什么

- `vpn-probe` 配置 `auto_sync_substore: true`：每轮探测结束后把分组节点自动 PATCH 回
  Sub-Store（日志 `[SUBSTORE] ✅ Dynamically synchronized N self-hosted monitor nodes`）。
- 端口对齐不靠猜：`scripts/node_port_reconcile.py` 读 PVM 当前映射，
  只有在**唯一候选**时才改写 `config.yaml` 的节点端口，多候选直接跳过并告警。

## 脚本

### 1. 端口对齐（先跑这个）

```bash
python3 scripts/node_port_reconcile.py            # 预览，只打印 FIX/skip
python3 scripts/node_port_reconcile.py --apply    # 备份 config.yaml 后写入
```

判定规则（宁可不改，也不猜错）：

- 节点 host 必须匹配到某台实例的 IP；
- 该 IP 下所有映射里优先取 remark 含 `vless|probe|hub|sing-box` 的；
- 唯一候选才改，`[10815, 25562]` 这种多候选一律 skip。

改完需要重启容器让配置生效：

```bash
docker restart vpn-probe
```

### 2. 订阅自检（分享链接 + mihomo）

```bash
python3 scripts/substore_verify.py                 # 下载 + mihomo -t
python3 scripts/substore_verify.py --egress        # 再验证真出网
python3 scripts/substore_verify.py --egress --node HK-HKG3-NAT
```

它做的事：

1. `GET /download/<sub>` —— base64 节点列表，核对节点数与端口；
2. `GET /download/<sub>?target=mihomo` —— 拿到 mihomo 格式；
3. `mihomo -t` —— 配置可解析（provider 路径必须落在 `-d` 目录内，否则报
   `path is not subpath of home directory`）；
4. `--egress` —— 用分享链接做 `proxy-provider`，真跑 mihomo，
   经 `打流 -> ip-api` 验证出口国家。

实测结果：

```
[1] share/base64 http=200 nodes=4
    - US-LAX-ACCK-4837-Reality         38.175.222.44:36564
    - JP-Tokyo-IIJ-Reality             156.231.113.91:33339
    - JP-Tokyo-Softbank-Reality-Vision 45.192.242.72:24444
    - HK-HKG3-NAT                      216.236.60.76:25562
[2] share/mihomo http=200 bytes=1730
[3] mihomo -t rc=0 PASS
[4] egress: HTTP/1.1 204 No Content
[5] exit-ip: {"country":"Hong Kong","isp":"Eons Data Communications Limited",...}
[6] mihomo runtime errors=0
RESULT: PASS
```

## 环境依赖

- 脚本在 **Unraid 宿主机**执行（能读 `/mnt/cache/appdata/vpn-probe/config.yaml`）。
- PVM 凭据来自 `/mnt/user/appdata/personal-vps-monitor/.env`；登录失败有约 13 分钟
  IP 级锁定，脚本只在失败时退避重试一次。
- mihomo 跑在 `metacubexd` 容器里（`/usr/local/bin/mihomo`）；
  测试实例用独立 `-d /tmp/mihomo-verify` + 随机端口，**不要动 `/data/active.yaml`**。
- 容器里没有 curl，出网测试用 `wget` + `http_proxy/https_proxy` 环境变量。

## 定时

建议每 6 小时对齐一次端口、每天凌晨跑一次 `--egress` 自检。
低频即可，脚本本身只发几个只读请求。

## 附：懒猫云实例分类（家宽 vs 线路机）

判断依据只看控制面返回的 `category`，不看实例名里的营销词：

- `固定出口` / `线路机` / `transit` → 线路机，可部署 sing-box、可做端口自愈
- `全球家宽` / `家宽` / `residential` → 家宽网关，只允许通过 `egress-subscriptions` 消费出口
- 分类缺失时才退化为名字匹配，且只认「全球家宽/家宽/residential」

踩过的坑：早期把「大杯」当作家宽特征，于是 `HKG3大杯0.1折`（10919，HKG-Premium
固定出口）被误判成家宽网关，UI 显示「全球家宽·禁止部署线路机」，部署被
`ensureTransitManageable` 直接拒绝。现在「大杯」已从特征词里移除，并由
`TestIsLazyCatResidential_RealInstances` 覆盖 11433 / 10919 / 10674 三台真实实例。
