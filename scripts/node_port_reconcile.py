#!/usr/bin/env python3
"""检测 vpn-probe 节点端口与 PVM 当前 NAT 公网映射的偏差，并把修正**提交给 vpn-probe**。

本脚本只做「检测 + 提交」，不写任何文件：config.yaml 的唯一写入者是 vpn-probe 的
POST /api/v1/nodes/port（校验 → 备份 → 原子写 → 热更新 → 真实探测验证 → 失败回滚）。

背景：懒猫云 NAT 机只改「公网端口 -> 私网端口」映射，节点 URL 里必须写公网端口。
运维重发布（或自愈换端口）后，config.yaml 里的旧端口就失效了，表现为
connect: connection refused，进而让「更新 VLESS / 修复」误判。

身份判定（关键，别再按 IP 猜）：
  - 同一台宿主机可以挂多台 NAT 实例（如 216.236.60.76 同时有 #10674 与 #10919），
    按 IP 聚合会把兄弟实例的端口当成自己的，把能用的 58640 改成 25562，
    症状是握手报「Reality 公钥(pbk)、ShortID 校验失败」。
  - 因此身份 = 节点块里的 `vps_id`（配置里已有）；只有缺失 vps_id 时，才回退到
    「该 IP 下 public_port 能对上这个节点当前端口的唯一实例」，多候选一律跳过。

安全策略（宁可不改，也不猜错）：
  1. 节点在 vpn-probe 里当前 online → 端口一定是通的，绝不改写；
  2. 候选公网端口必须唯一，否则跳过并告警；
  3. 改写只替换该节点 URL 行里的端口，不重排、不动注释、不碰其它字段。

用法：
  python3 node_port_reconcile.py            # 只预览
  python3 node_port_reconcile.py --apply    # 提交给 vpn-probe 执行（它负责写盘与回滚）
"""
import json
import os
import re
import sys
import time
import urllib.error
import urllib.request
from urllib.parse import urlparse

CONFIG = os.environ.get("VPN_PROBE_CONFIG", "/mnt/cache/appdata/vpn-probe/config.yaml")
PVM_ENV = "/mnt/user/appdata/personal-vps-monitor/.env"
PVM_BASE = "http://127.0.0.1:3338"
PROBE_BASE = "http://127.0.0.1:33335"
UA = "Go-http-client/1.1"

NAME_RE = re.compile(r'^\s*-\s*name:\s*"?([^"\n]+?)"?\s*$')
URL_RE = re.compile(r'^\s*url:\s*"?([a-z0-9]+://[^"\s]+)"?\s*$')
VPSID_RE = re.compile(r'^\s*vps_id:\s*"?([^"\s]+)"?\s*$')
PUBPORT_RE = re.compile(r'^\s*public_port:\s*(\d+)\s*$')
PRIVPORT_RE = re.compile(r'^\s*private_port:\s*(\d+)\s*$')


def env_get(path, key):
    try:
        for line in open(path, encoding="utf-8"):
            if line.startswith(key + "="):
                return line.split("=", 1)[1].strip().strip('"').strip("'")
    except FileNotFoundError:
        pass
    return ""


def http(url, method="GET", token=None, body=None, timeout=30):
    r = urllib.request.Request(url, method=method,
                               data=json.dumps(body).encode() if body else None)
    r.add_header("User-Agent", UA)
    r.add_header("Content-Type", "application/json")
    if token:
        r.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(r, timeout=timeout) as resp:
            return resp.status, resp.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read(300).decode("utf-8", "replace")
    except Exception as e:  # noqa: BLE001 连接失败也要能让调用方降级处理
        return 0, str(e)


def pvm_login():
    for _ in range(2):
        st, body = http(PVM_BASE + "/api/auth/login", "POST",
                        body={"username": env_get(PVM_ENV, "ADMIN_USER"),
                              "password": env_get(PVM_ENV, "ADMIN_PASSWORD")})
        if st == 200:
            return json.loads(body).get("token", "")
        time.sleep(25)  # 登录失败有 IP 级锁定，稍等避免连击
    raise SystemExit("PVM login failed")


def pvm_instances(token):
    st, body = http(PVM_BASE + "/api/instances", token=token)
    if st != 200:
        raise SystemExit(f"instances failed {st}: {body[:150]}")
    data = json.loads(body)
    return data.get("instances") or data.get("data") or []


def pvm_ports(token, iid):
    st, body = http(f"{PVM_BASE}/api/lazycat/ports?instance_id={iid}", token=token)
    if st != 200:
        return []
    d = json.loads(body)
    return d.get("ports") or d.get("data") or []


def probe_online():
    """读 vpn-probe 实时状态，返回 {node_name: online}；拿不到就返回空表。"""
    token = env_get(CONFIG, "auth_token")
    if not token:
        m = re.search(r'^\s*auth_token:\s*"?([^"\s]+)"?', open(CONFIG, encoding="utf-8").read(), re.M)
        token = m.group(1) if m else ""
    st, body = http(PROBE_BASE + "/api/monitor/status?reveal=true", token=token, timeout=20)
    if st != 200:
        return {}
    try:
        data = json.loads(body)
    except json.JSONDecodeError:
        return {}
    out = {}
    for name, item in data.items():
        res = (item or {}).get("last_result") or {}
        if "online" in res:
            out[name] = bool(res.get("online"))
    return out


def parse_nodes(text):
    """按节点块解析：name / url / vps_id / public_port / url 行号 / host / port。"""
    lines = text.split("\n")
    nodes = []
    cur = None
    for i, line in enumerate(lines):
        m = NAME_RE.match(line)
        if m:
            if cur:
                nodes.append(cur)
            cur = {"name": m.group(1).strip(), "line": None, "url": "", "vps_id": "",
                   "public_port": 0, "private_port": 0}
            continue
        if cur is None:
            continue
        mu = URL_RE.match(line)
        if mu and cur["line"] is None:
            cur["url"], cur["line"] = mu.group(1), i
            continue
        mv = VPSID_RE.match(line)
        if mv:
            cur["vps_id"] = mv.group(1).strip()
            continue
        mp = PUBPORT_RE.match(line)
        if mp:
            cur["public_port"] = int(mp.group(1))
            continue
        mq = PRIVPORT_RE.match(line)
        if mq:
            cur["private_port"] = int(mq.group(1))
    if cur:
        nodes.append(cur)

    out = []
    for n in nodes:
        if not n["url"] or n["line"] is None:
            continue
        u = urlparse(n["url"])
        if not u.hostname or not u.port:
            continue
        n["ip"], n["port"] = u.hostname, u.port
        out.append(n)
    return out


def pick_candidates(token, node, insts_by_ip, ports_cache):
    """按身份定位实例，返回该实例的全部映射。

    身份优先级（越靠前越硬）：
      1. vps_id —— 配置里写死的实例号，最可靠；
      2. (host, private_port) —— NAT 私网端口是实例的真实身份，公网端口会变它不变；
      3. 回退：当前公网端口能对上的唯一实例（只为兼容没有 vps_id/private_port 的老节点）。
    注意：绝不拿 remark 当跨实例线索——实测 10674 的映射带 `vless-heal`、
    10919 真正在用的 58640->8443 反而没备注，按备注挑会挑到别人家的端口。
    """
    ip = node["ip"]
    owners = insts_by_ip.get(ip, [])
    if not owners:
        return None, "no matching vps instance"

    def ports_of(inst):
        iid = inst.get("id")
        if iid not in ports_cache:
            ports_cache[iid] = pvm_ports(token, iid)
        return ports_cache[iid]

    if node["vps_id"]:
        target_inst = next((i for i in owners if str(i.get("id")) == str(node["vps_id"])), None)
        if not target_inst:
            return None, f"vps_id {node['vps_id']} not found on {ip}"
        scope, why = [target_inst], f"vps_id={node['vps_id']}"
    elif node.get("private_port"):
        hits = [i for i in owners
                if any(int(p.get("private_port") or 0) == node["private_port"] for p in ports_of(i))]
        if len(hits) != 1:
            return None, (f"private_port {node['private_port']} matched {len(hits)} instances on {ip}"
                          " (refuse to guess)")
        scope, why = hits, f"private_port={node['private_port']}"
    else:
        hits = [i for i in owners
                if any(int(p.get("public_port") or 0) == node["port"] for p in ports_of(i))]
        if len(hits) != 1:
            return None, f"ambiguous instance for {ip}:{node['port']} (candidates={len(hits)})"
        scope, why = hits, f"ip+port fallback {ip}:{node['port']}"

    cands = []
    for inst in scope:
        for p in ports_of(inst):
            pub, priv = p.get("public_port"), p.get("private_port")
            if not pub:
                continue
            cands.append({"inst": inst.get("id"), "pub": int(pub), "priv": priv,
                          "remark": p.get("remark") or ""})
    if not cands:
        return None, f"no nat mapping ({why})"
    return {"cands": cands, "why": why}, ""


def main():
    apply = "--apply" in sys.argv
    text = open(CONFIG, encoding="utf-8").read()
    nodes = parse_nodes(text)
    print(f"config nodes={len(nodes)}")

    token = pvm_login()
    insts = pvm_instances(token)
    insts_by_ip = {}
    for inst in insts:
        ip = inst.get("ip") or ""
        if ip:
            insts_by_ip.setdefault(ip, []).append(inst)
    online = probe_online()
    ports_cache = {}

    changes = []
    for node in nodes:
        ip, port = node["ip"], node["port"]
        tag = f"{ip}:{port}"

        # 铁律一：在线即端口可用，绝不改写
        if online.get(node["name"]) is True:
            print(f"  ok   {tag} [{node['name']}] online, port works")
            continue

        picked, err = pick_candidates(token, node, insts_by_ip, ports_cache)
        if err or picked is None:
            print(f"  skip {tag} [{node['name']}] {err or 'no candidate'}")
            continue
        cands, why = picked["cands"], picked["why"]

        # 当前端口本身就在该实例的映射里 → 已对齐
        if any(c["pub"] == port for c in cands):
            print(f"  ok   {tag} [{node['name']}] ({why})")
            continue

        # 目标端口：私网端口对得上的映射优先（这才是这个节点自己的入站）；
        # 拿不准就不改，宁可报 ambiguous 也不猜。
        if node.get("private_port"):
            pool = [c for c in cands if int(c.get("priv") or 0) == node["private_port"]]
        else:
            pool = cands
        uniq_pub = sorted({c["pub"] for c in pool})
        if len(uniq_pub) != 1:
            print(f"  skip {tag} [{node['name']}] ambiguous mappings {uniq_pub} ({why})")
            continue
        target = uniq_pub[0]
        print(f"  FIX  {tag} -> {target} [{node['name']}] ({why}, remark={pool[0]['remark'] or 'n/a'})")
        changes.append((node["line"], port, target, node["name"]))

    if not changes:
        print("NO_CHANGE")
        return 0
    if not apply:
        print("DRY_RUN (add --apply to submit to vpn-probe)")
        return 0

    # 单一写入入口：本脚本只负责「检测 + 提交」，绝不自己写 config.yaml。
    # 真正的写入由 vpn-probe 的 /api/v1/nodes/port 完成（校验→备份→原子写→热更新→
    # 真实探测验证→失败回滚），这样配置永远只有一个写入者、一套审计。
    token = re.search(r'^\s*auth_token:\s*"?([^"\s]+)"?', text, re.M)
    token = token.group(1) if token else ""
    failed = []
    for line_no, old, new, name in changes:
        st, body = http(PROBE_BASE + "/api/v1/nodes/port", "POST", token=token,
                        body={"name": name, "new_public_port": new, "reason": "pvm-nat-reconcile"},
                        timeout=180)
        try:
            d = json.loads(body)
        except json.JSONDecodeError:
            d = {"error": body[:120]}
        if st == 200 and d.get("status") == "updated":
            print(f"  APPLIED {name}: {d.get('old_port')} -> {d.get('new_port')} "
                  f"verified={d.get('verified')} {d.get('latency_ms')}ms (backup {d.get('backup')})")
        elif st == 409:
            print(f"  REFUSED {name}: 节点在线，端口可用，拒绝改写")
        elif st == 422:
            print(f"  ROLLED_BACK {name}: {d.get('detail') or d.get('error')}")
            failed.append(name)
        else:
            print(f"  FAILED {name}: http {st} {d}")
            failed.append(name)
    if failed:
        print(f"APPLY_FAILED {failed}")
        return 2
    print("APPLY_OK")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
