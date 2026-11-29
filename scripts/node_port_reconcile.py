#!/usr/bin/env python3
"""把 vpn-probe config.yaml 里自建节点的端口，对齐到 PVM 当前 NAT 公网映射。

背景：懒猫云 NAT 机只改「公网端口 -> 私网端口」映射，节点 URL 里必须写公网端口。
运维重发布（或自愈换端口）后，config.yaml 里的旧端口就失效了，表现为
connect: connection refused，进而让「更新 VLESS / 修复」误判。

策略（宁可不改，也不猜错）：
  1. 节点 host 必须能匹配到某台 VPS 实例的 IP；
  2. 该 IP 下所有映射中，优先取 remark 含 vless/probe/hub 的；
  3. 只有唯一候选时才改写；多候选或无候选一律跳过并告警。

用法：
  python3 node_port_reconcile.py            # 预览
  python3 node_port_reconcile.py --apply    # 备份后写入 config.yaml
"""
import json
import os
import re
import shutil
import sys
import time
import urllib.error
import urllib.request
from urllib.parse import urlparse

CONFIG = "/mnt/cache/appdata/vpn-probe/config.yaml"
PVM_ENV = "/mnt/user/appdata/personal-vps-monitor/.env"
PVM_BASE = "http://127.0.0.1:3338"
UA = "Go-http-client/1.1"
HINT = re.compile(r"vless|probe|hub|sing-box", re.I)


def env_get(path, key):
    try:
        for line in open(path, encoding="utf-8"):
            if line.startswith(key + "="):
                return line.split("=", 1)[1].strip().strip('"').strip("'")
    except FileNotFoundError:
        pass
    return ""


def http(path, method="GET", token=None, body=None, timeout=30):
    r = urllib.request.Request(PVM_BASE + path, method=method,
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


def pvm_login():
    for _ in range(2):
        st, body = http("/api/auth/login", "POST",
                        body={"username": env_get(PVM_ENV, "ADMIN_USER"),
                              "password": env_get(PVM_ENV, "ADMIN_PASSWORD")})
        if st == 200:
            return json.loads(body).get("token", "")
        time.sleep(25)  # 登录失败有 IP 级锁定，稍等避免连击
    raise SystemExit("PVM login failed")


def pvm_instances(token):
    st, body = http("/api/instances", token=token)
    if st != 200:
        raise SystemExit(f"instances failed {st}: {body[:150]}")
    data = json.loads(body)
    return data.get("instances") or data.get("data") or []


def pvm_ports(token, iid):
    st, body = http(f"/api/lazycat/ports?instance_id={iid}", token=token)
    if st != 200:
        return []
    d = json.loads(body)
    return d.get("ports") or d.get("data") or []


def parse_nodes(text):
    """返回 [(line_index, ip, port)]，只认带 #tag 的 vless/vmess URL 行。"""
    out = []
    for i, line in enumerate(text.split("\n")):
        s = line.strip()
        m = re.match(r'^\s*-?\s*url:\s*"([a-z0-9]+://[^"]+)"', s) or re.match(r'^\s*-?\s*url:\s*(\S+)$', s)
        url = m.group(1) if m else None
        if not url:
            m2 = re.search(r'([a-z0-9]+://[^"\s]+#[^"\s]+)', s)
            url = m2.group(1) if m2 else None
        if not url:
            continue
        u = urlparse(url)
        if not u.hostname or not u.port:
            continue
        out.append((i, u.hostname, u.port, url))
    return out


def main():
    apply = "--apply" in sys.argv
    text = open(CONFIG, encoding="utf-8").read()
    nodes = parse_nodes(text)
    print(f"config nodes={len(nodes)}")

    token = pvm_login()
    insts = pvm_instances(token)
    ip_index = {}
    for inst in insts:
        ip = inst.get("ip") or ""
        if ip:
            ip_index.setdefault(ip, []).append(inst)

    changes = []
    for line_no, ip, port, url in nodes:
        owners = ip_index.get(ip, [])
        if not owners:
            print(f"  skip {ip}:{port} (no matching vps instance)")
            continue
        cands = []
        for inst in owners:
            for p in pvm_ports(token, inst.get("id")):
                pub, priv = p.get("public_port"), p.get("private_port")
                if pub:
                    cands.append({"inst": inst.get("id"), "pub": int(pub), "priv": priv,
                                  "remark": p.get("remark") or ""})
        if not cands:
            print(f"  skip {ip}:{port} (no nat mapping)")
            continue
        hinted = [c for c in cands if HINT.search(c["remark"])]
        pool = hinted or cands
        uniq_pub = sorted({c["pub"] for c in pool})
        if len(uniq_pub) != 1:
            print(f"  skip {ip}:{port} (ambiguous mappings {uniq_pub})")
            continue
        target = uniq_pub[0]
        if target == port:
            print(f"  ok   {ip}:{port}")
            continue
        print(f"  FIX  {ip}:{port} -> {target}  (remark={pool[0]['remark'] or 'n/a'})")
        changes.append((line_no, port, target))

    if not changes:
        print("NO_CHANGE")
        return 0
    if not apply:
        print("DRY_RUN (add --apply to write)")
        return 0

    backup = CONFIG + ".bak." + time.strftime("%Y%m%d_%H%M%S")
    shutil.copy2(CONFIG, backup)
    lines = text.split("\n")
    for line_no, old, new in changes:
        lines[line_no] = lines[line_no].replace(f":{old}?", f":{new}?").replace(f":{old}\"", f":{new}\"")
    open(CONFIG, "w", encoding="utf-8").write("\n".join(lines))
    print(f"WROTE {CONFIG} (backup {os.path.basename(backup)}) changes={len(changes)}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
