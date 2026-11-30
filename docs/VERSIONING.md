# 版本与发布规范

本文件是 vpn-probe 版本号的唯一口径。任何「现在是什么版本」的问题，按这里列出的
四个入口查，不靠记忆、不靠镜像 tag 猜。

## 1. 版本号规则

遵循 [Semantic Versioning](https://semver.org/lang/zh-CN/)：`MAJOR.MINOR.PATCH`。

- `MAJOR`：破坏性变更（配置结构不兼容、API 语义变更、删除既有能力）
- `MINOR`：向后兼容的新能力（新接口、新面板、新同步维度）
- `PATCH`：向后兼容的缺陷修复、文案与判定口径修正

镜像标签由 CI 自动派生，**不手工打 tag**。注意 git tag 带 `v` 前缀（`v1.0.2`），
镜像标签由 `docker/metadata-action` 的 semver 规则去掉前缀（`1.0.2`），两者不是同一个字符串：

| 镜像标签 | 含义 |
| :--- | :--- |
| `1.0.2` | 精确版本（由 git tag `v1.0.2` 派生），生产固定用这个 |
| `1.0` / `1` | 浮动小版本 / 大版本 |
| `sha-<short>` | 每次 master 推送的提交快照 |
| `latest` | master 最新构建 |

## 2. 当前版本查询（四个权威入口）

1. **CLI**：`vpn-probe version` → 版本 / commit / 构建时间
2. **HTTP**：`GET /api/version`；`GET /health` 也带版本字段
3. **UI**：控制台顶栏徽标（tag 构建显示 `vX.Y.Z`，master 构建显示 `dev-<sha>`）
4. **镜像元数据**：`docker inspect <容器> --format '{{index .Config.Labels "org.opencontainers.image.version"}}'`
   （同时有 `org.opencontainers.image.revision` = 完整 commit）

## 3. 发布流程

```bash
# 1. 变更合并到 master 并通过 CI（Unit Tests & Security Audit）
# 2. 更新 CHANGELOG.md：新版本小节置顶，写清修复/变更/运维动作
# 3. 更新 README 顶部「当前版本」
# 4. 打 tag 并推送（触发 semver 镜像构建）
git tag -a vX.Y.Z -m "vX.Y.Z"
git push origin vX.Y.Z
```

CI 在 tag 推送时以 `GITHUB_REF_NAME` 作为构建版本注入 `-ldflags`，
产出 `X.Y.Z` / `X.Y` / `X` / `sha-<short>` / `latest` 五类镜像标签。

## 4. 部署基线

生产容器固定跟踪**精确版本 tag**（当前 `ghcr.io/ashanzzz/vpn-probe:1.0.2`），
每次发布显式升级；`latest` 只用于临时验证，不作为生产基线。
每次发布后必须把「版本 / commit / digest / 部署时间」写进下表，作为回滚依据。

| 版本 | commit | 镜像 digest | 部署时间 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| v1.2.5 | `89a0165` | `sha256:edc982d5a8230b064d660856f29c4ad49238158bcb4872f82a186a49e100b4d6` | 2026-11-30 20:05 | GitHub release 探测超时 3s -> 8s |
| v1.2.4 | `eea115b` | 已下线 | 2026-11-30 19:31 | 家宽探测预算 +4s；启动误报与 quota 限额 |
| v1.2.3 | `5448211` | `sha256:c5abc77fc8d770c49d3631f2814327ef43d5c9acd1b5233f66e97c7f2676fd8f` | 2026-11-30 18:50 | 家宽探测有限重试；快照列表收敛为常量；删除分组清理残留快照 |
| v1.2.2 | `6f7d975` | `sha256:fc90029095f205ff552b721b3b401609eb40c5636b8269dc824c36d6b9275414` | 2026-11-30 11:27 | 端口变更备份落持久化目录 data/config-backups |
| v1.2.1 | `8c1828b` | `sha256:c9fefc3dd80cf6ea529299339fb596aa85d9a7407a45ae4ab861ec96476f407f` | 2026-11-30 11:09 | 端口写入改就地写，修复 bind mount rename EBUSY |
| v1.2.0 | `4e3a6c4` | `sha256:c7ce70a050857e74dd8fab9b47b443a3a3c06f71b5c8e0cc44e3a99871671107` | 2026-11-30 10:55 | 节点端口单一写入入口 /api/v1/nodes/port |
| v1.1.0 | `aa95115` | `sha256:05b46e0e3db39171eaf3c9cb7372e905cd8d7c162adcf739473994b23a0696f6` | 2026-11-30 10:28 | private_port 身份字段 + /health 暴露配置告警；端口对齐三级身份判定 |
| v1.0.9 | `8287da7` | `sha256:beb27366e81c0c7eae041a17788b0a3b33caa73736aef67bb3ff231d61f78dc5` | 2026-11-30 09:10 | 新增同宿主多实例端口串台校验；修正 919 端口回归 |
| v1.0.8 | `ff65042` | `sha256:fe749febe602793490601b183200ceda61be878f06c89215dfc1f45dcd1cf978` | 2026-11-30 08:41 | 指纹排除链式原子，修复稳定窗口永不满足 |
| v1.0.7 | `1931d12` | `sha256:abc266ae2a7e6013c3a47a58212cf42b47d9a621dad66ef21dd9bf662d9badd1` | 2026-11-30 08:22 | 自动重发加 120s 稳定窗口与在途作业判重 |
| v1.0.6 | `226ce16` | `sha256:7fe2f174dad5ae8c118d26e37eace65aee8481b2e4bca4a9b45b01893b4a7200` | 2026-11-30 08:17 | 策略组名单随节点集漂移自动重发 |
| v1.0.5 | `bea0192` | `sha256:f8f82a61cc284b807fa45e32ab294a49fdf4ad12ca70e79c1b3fa3c891e8fc2e` | 2026-11-30 02:05 | 状态徽标禁止折行 |
| v1.0.4 | `5957ab9` | `sha256:469807945384b40385f9889237ed14df3de53701a2a50943e84e09f945153c2f` | 2026-11-30 01:42 | 去掉救援态「已自动接管」无条件断言、chip tooltip 同源 |
| v1.0.3 | `aa77753` | `sha256:8211b3a6beddddd879b28bc6fda947caf5a32494d2b23c6acf27aad0990d1d78` | 2026-11-30 01:12 | 多实例逐条线路状态（修静默漏报）、沙箱冷启动重试、死文案清理 |
| v1.0.2 | `be5e5a1` | `sha256:95465557bb8b17a35c5dee5926aa53ef66d46117aa1c1abd8e38458e2013c2b1` | 2026-11-30 00:32 | 修正线路机大盘两处假告警，新增 `[CONFIG-DRIFT]` 端口漂移校验 |
| v1.0.1 | `266c256` | — | 2026-11-29 19:10 | 同宿主多实例按 `vps_id` + 端口匹配 |
| v1.0.0 | `c5a565b` 之前 | — | 2026-11-29 18:07 | 首个语义化版本，版本元数据与 `/api/version` |

## 5. 回滚

```bash
docker stop vpn-probe && docker rm vpn-probe
docker run -d --name vpn-probe --restart no -p 33335:8080 \
  -e TZ=Asia/Shanghai \
  -v /mnt/cache/appdata/vpn-probe/config.yaml:/app/config.yaml \
  -v /mnt/cache/appdata/vpn-probe/data:/app/data \
  ghcr.io/ashanzzz/vpn-probe:X.Y.Z
```

回滚镜像必须用精确版本 tag（`1.0.2`，不带 v 前缀），禁止用 `latest` 回滚。
