# 版本与发布规范

本文件是 vpn-probe 版本号的唯一口径。任何「现在是什么版本」的问题，按这里列出的
四个入口查，不靠记忆、不靠镜像 tag 猜。

## 1. 版本号规则

遵循 [Semantic Versioning](https://semver.org/lang/zh-CN/)：`MAJOR.MINOR.PATCH`。

- `MAJOR`：破坏性变更（配置结构不兼容、API 语义变更、删除既有能力）
- `MINOR`：向后兼容的新能力（新接口、新面板、新同步维度）
- `PATCH`：向后兼容的缺陷修复、文案与判定口径修正

镜像标签由 CI 自动派生，**不手工打 tag**：

| 标签 | 含义 |
| :--- | :--- |
| `vX.Y.Z` | 精确版本，生产固定用这个 |
| `X.Y` / `X` | 浮动小版本 / 大版本 |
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
产出 `vX.Y.Z` / `X.Y` / `X` / `sha-<short>` 四类标签。

## 4. 部署基线

生产容器固定跟踪 `ghcr.io/ashanzzz/vpn-probe:latest`，
每次发布后必须记录「版本 / commit / digest / 部署时间」到本节，作为回滚依据。

| 版本 | commit | 镜像 digest | 部署时间 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| v1.0.2 | `da237a3` + 端口漂移校验 | 见发布记录 | 2026-11-30 | 修正线路机大盘两处假告警，新增 `[CONFIG-DRIFT]` 校验 |
| v1.0.1 | `266c256` | — | 2026-11-29 | 同宿主多实例按 `vps_id`+端口匹配 |
| v1.0.0 | `c5a565b` 之前 | — | 2026-11-29 | 首个语义化版本，版本元数据与 `/api/version` |

## 5. 回滚

```bash
docker stop vpn-probe && docker rm vpn-probe
docker run -d --name vpn-probe --restart no -p 33335:8080 \
  -e TZ=Asia/Shanghai \
  -v /mnt/cache/appdata/vpn-probe/config.yaml:/app/config.yaml \
  -v /mnt/cache/appdata/vpn-probe/data:/app/data \
  ghcr.io/ashanzzz/vpn-probe:vX.Y.Z
```

回滚镜像必须用精确版本 tag，禁止用 `latest` 回滚。
