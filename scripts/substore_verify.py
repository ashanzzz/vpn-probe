#!/usr/bin/env python3
"""Sub-Store 订阅自检：分享链接可下载 + mihomo 可解析 + 可选真实出网。

为什么需要它：
  Sub-Store 对外是 Basic Auth（部分反代还加了 UA 白名单，Python-urllib 的默认 UA
  会被 403），节点端口又会被 NAT 重发布改变。任何一次「看起来正常」的改动，都可能
  让分享链接悄悄失效。这个脚本把三件事一次查清：

    1. /download/<sub>            返回 base64 节点列表，节点数应与预期一致
    2. /download/<sub>?target=mihomo  返回 mihomo proxies YAML
    3. mihomo -t 校验配置；--egress 时再用该分享链接做 provider 真出网

用法（在 Unraid 宿主机执行）：
    python3 substore_verify.py                 # 下载 + 解析校验
    python3 substore_verify.py --egress        # 额外验证真实出网（走 HK 节点）
    python3 substore_verify.py --egress --node HK-HKG3-NAT

依赖：宿主可达 vpn-probe 配置（默认 /mnt/cache/appdata/vpn-probe/config.yaml）；
      带 mihomo 的容器（默认 metacubexd，容器内 /usr/local/bin/mihomo）。
"""
import argparse
import base64
import os
import random
import re
import subprocess
import sys
import time
import urllib.error
import urllib.request
from urllib.parse import quote

CFG = "/mnt/cache/appdata/vpn-probe/config.yaml"
UA = "Go-http-client/1.1"
SUB_NAME = "ashan-transit"
CTR = "metacubexd"
HOME = "/tmp/mihomo-verify"


def load_substore(path=CFG):
    sub, sec = {}, None
    for line in open(path, encoding="utf-8"):
        if re.match(r"^substore:", line):
            sec = 1
            continue
        if sec:
            m = re.match(r"^  (\w+):\s*(.*)$", line)
            if m:
                v = m.group(2).strip()
                if len(v) >= 2 and v[0] == v[-1] and v[0] in "\"'":
                    v = v[1:-1]
                sub[m.group(1)] = v
            elif re.match(r"^\w", line):
                break
    if not sub.get("url"):
        raise SystemExit("substore.url missing in config.yaml")
    return sub


def fetch(url, headers, timeout=90, attempts=3):
    """带重试的 GET：Sub-Store 走 Cloudflare，源站 TTFB 会抖到 30s+，单次请求不可靠。"""
    last = None
    for i in range(attempts):
        r = urllib.request.Request(url)
        r.add_header("User-Agent", UA)
        for k, v in headers.items():
            r.add_header(k, v)
        try:
            with urllib.request.urlopen(r, timeout=timeout) as resp:
                return resp.status, resp.read()
        except Exception as e:
            last = e
            if i + 1 < attempts:
                time.sleep(2 + 3 * i)
    raise RuntimeError(f"fetch failed after {attempts} attempts: {last!r}")


def sh(cmd, timeout=120):
    p = subprocess.run(cmd, shell=True, capture_output=True, text=True, timeout=timeout)
    return p.returncode, (p.stdout or "").strip(), (p.stderr or "").strip()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--sub", default=SUB_NAME, help="要校验的 Sub-Store 订阅名（默认 ashan-transit）")
    ap.add_argument("--egress", action="store_true", help="用分享链接做 provider 真出网")
    ap.add_argument("--node", default="HK-HKG3-NAT", help="出网要走的节点名（默认 HK-HKG3-NAT）")
    ap.add_argument("--target-http", default="https://www.gstatic.com/generate_204")
    args = ap.parse_args()

    c = load_substore()
    base = c["url"].rstrip("/")
    auth = {"Authorization": "Basic " + base64.b64encode(
        f"{c['username']}:{c['password']}".encode()).decode()}
    enc = quote(args.sub)
    ok = True

    try:
        st, body = fetch(f"{base}/download/{enc}", auth)
    except Exception as e:
        print(f"[1] share/base64 FAIL {e}")
        print("RESULT: FAIL")
        return 1
    nodes = []
    if st == 200:
        txt = body.decode("utf-8", "replace").strip()
        try:
            dec = base64.b64decode(txt + "=" * (-len(txt) % 4)).decode("utf-8", "replace")
            nodes = [l for l in dec.split("\n") if l.strip()]
        except Exception as e:
            print("FAIL decode base64:", e)
            ok = False
    else:
        print(f"FAIL share link http={st}")
        ok = False
    print(f"[1] share/base64 http={st} nodes={len(nodes)}")
    for n in nodes:
        tag = n.split("#")[-1]
        m = re.search(r"@([^@/]+?)(\?|$)", n)
        print(f"    - {tag:32s} {m.group(1) if m else '?'}")

    try:
        st2, body2 = fetch(f"{base}/download/{enc}?target=mihomo", auth)
    except Exception as e:
        print(f"[2] share/mihomo FAIL {e}")
        print("RESULT: FAIL")
        return 1
    print(f"[2] share/mihomo http={st2} bytes={len(body2)}")
    if st2 != 200:
        print("FAIL mihomo target not available")
        return 1

    os.makedirs(HOME, exist_ok=True)
    open(HOME + "/ashan.yaml", "wb").write(body2)
    open(HOME + "/live.yaml", "wb").write(body2)
    port = random.randint(18400, 18599)
    open(HOME + "/config.yaml", "w").write(
        f"mixed-port: {port}\nallow-lan: false\nmode: rule\nlog-level: info\n"
        "proxy-providers:\n  live:\n    type: file\n"
        f"    path: {HOME}/live.yaml\n"
        "proxy-groups:\n"
        f"  - name: OUT\n    type: select\n    use:\n      - live\n    filter: \"{args.node}\"\n"
        "rules:\n  - MATCH,OUT\n")

    sh(f"docker exec {CTR} mkdir -p {HOME}")
    sh(f"docker exec {CTR} sh -c 'pkill -f {HOME}/config.yaml || true; sleep 1'")
    rc, o, e = sh(f"docker cp {HOME}/live.yaml {CTR}:{HOME}/live.yaml")
    if rc != 0:
        print("docker cp live.yaml failed:", e[:200])
        return 1
    rc, o, e = sh(f"docker cp {HOME}/config.yaml {CTR}:{HOME}/config.yaml")
    if rc != 0:
        print("docker cp config.yaml failed:", e[:200])
        return 1

    rc, out, err = sh(f"docker exec {CTR} /usr/local/bin/mihomo -t -f {HOME}/config.yaml -d {HOME}")
    txt = (out + " " + err).replace("\n", " | ")
    passed = rc == 0
    print(f"[3] mihomo -t rc={rc} {'PASS' if passed else 'FAIL'}")
    if not passed:
        print("   ", txt[:300])
        ok = False

    if args.egress:
        sh(f"docker exec {CTR} rm -f {HOME}/run.log")
        sh(f"docker exec -d {CTR} sh -c '/usr/local/bin/mihomo -f {HOME}/config.yaml -d {HOME} > {HOME}/run.log 2>&1'")
        deadline = time.time() + 30
        ready = False
        while time.time() < deadline:
            rc_chk, out_chk, _ = sh(
                f"docker exec {CTR} sh -c 'grep -q \"Initial configuration complete\" {HOME}/run.log 2>/dev/null && echo READY'"
            )
            if rc_chk == 0 and "READY" in out_chk:
                ready = True
                break
            time.sleep(0.5)
        if not ready:
            print("[4] egress FAIL mihomo did not finish starting within 30s")
            ok = False
        rc, out, _ = sh(
            f"docker exec {CTR} sh -c 'http_proxy=http://127.0.0.1:{port} https_proxy=http://127.0.0.1:{port} "
            f"wget -q -O - --timeout=12 --tries=1 {args.target_http} -S 2>&1 | head -3'")
        print("[4] egress:", (out or "(empty)").replace("\n", " | ")[:200])
        if "204" not in out and "200" not in out:
            ok = False
        rc, ip, _ = sh(f"docker exec {CTR} sh -c 'http_proxy=http://127.0.0.1:{port} "
                       f"wget -q -O - --timeout=12 --tries=1 http://ip-api.com/json 2>/dev/null | head -c 200'")
        print("[5] exit-ip:", ip[:200])
        if not ip.strip() or '"countryCode":"CN"' in ip or '"status":"success"' not in ip:
            print("   FAIL invalid or direct CN exit-ip")
            ok = False
        _, log, _ = sh(f"docker exec {CTR} sh -c 'cat {HOME}/run.log'")
        errs = [l for l in log.splitlines() if re.search(r"level=(error|fatal)", l)]
        print(f"[6] mihomo runtime errors={len(errs)}")
        if errs:
            ok = False
            print("   ", errs[0][:200])
        sh(f"docker exec {CTR} sh -c 'pkill -f {HOME}/config.yaml || true'")

    print("RESULT:", "PASS" if ok else "FAIL")
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
