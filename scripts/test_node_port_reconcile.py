#!/usr/bin/env python3
"""node_port_reconcile 的身份判定回归测试（离线，不碰真机配置）。

覆盖的核心事故：216.236.60.76 上同时挂着 #10674（25562->30021，remark=vless-heal）
和 #10919（58640->8443，无 remark）。旧逻辑按 IP 聚合 + 按 remark 挑候选，
会把 919 能用的 58640 改成 10674 的 25562。

跑法：python3 scripts/test_node_port_reconcile.py
"""
import importlib.util
import os
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("npr", os.path.join(HERE, "node_port_reconcile.py"))
npr = importlib.util.module_from_spec(spec)
spec.loader.exec_module(npr)

# 真实 PVM 映射（2026-11-30 实测）
INSTS = [
    {"id": "10674", "ip": "216.236.60.76"},
    {"id": "10919", "ip": "216.236.60.76"},
]
PORTS = {
    "10674": [{"public_port": 25562, "private_port": 30021, "remark": "vless-heal"}],
    "10919": [
        {"public_port": 48294, "private_port": 22, "remark": ""},
        {"public_port": 38844, "private_port": 443, "remark": ""},
        {"public_port": 58640, "private_port": 8443, "remark": ""},
        {"public_port": 51588, "private_port": 4443, "remark": ""},
        {"public_port": 19635, "private_port": 5443, "remark": ""},
        {"public_port": 15011, "private_port": 6443, "remark": ""},
        {"public_port": 10671, "private_port": 7443, "remark": ""},
    ],
}

BASE = """\
monitor:
  nodes:
    - name: "HK-A"
      url: "vless://uuid-a@216.236.60.76:25562?security=reality&sid=0e5b1408#HK-A"
      is_self: true
      vps_id: "10674"
      public_port: 25562
      private_port: 30021

    - name: "HK-B"
      url: "vless://uuid-b@216.236.60.76:{port}?security=reality&sid=3df48fb4#HK-B"
      is_self: true
{vps}      public_port: {port}
{priv}"""


def node_b(port=58640, vps_id="10919", private_port=8443):
    return BASE.format(
        port=port,
        vps='      vps_id: "%s"\n' % vps_id if vps_id else "",
        priv="      private_port: %d\n" % private_port if private_port else "",
    )


POSTS = []


def stub(online, config_text):
    npr.pvm_login = lambda: "tok"
    npr.pvm_instances = lambda token: INSTS
    npr.pvm_ports = lambda token, iid: PORTS.get(str(iid), [])
    npr.probe_online = lambda: online

    def fake_http(url, method="GET", token=None, body=None, timeout=30):
        if url.endswith("/api/v1/nodes/port"):
            POSTS.append(body)
            return 200, '{"status":"updated","old_port":25562,"new_port":58640,"verified":true,"latency_ms":210,"backup":"x.bak"}'
        return 0, "test-offline"

    npr.http = fake_http
    fd, path = tempfile.mkstemp(suffix=".yaml")
    os.write(fd, config_text.encode())
    os.close(fd)
    npr.CONFIG = path
    return path


def run(online, config_text):
    POSTS.clear()
    stub(online, config_text)
    sys.argv = ["node_port_reconcile.py", "--apply"]
    npr.main()
    return list(POSTS)


def check(label, cond):
    print(("PASS  " if cond else "FAIL  ") + label)
    if not cond:
        raise SystemExit(1)


# 1) 在线节点绝不改写：一条 POST 都不该发出去
posts = run({"HK-A": True, "HK-B": True}, node_b(port=58640))
check("online nodes are never rewritten", posts == [])

# 2) 事故复现：919 被写成兄弟实例的 25562，而 10674 的映射恰好带 vless-heal 备注。
#    必须只按自己的 vps_id 提交 58640，不能被 remark 带偏。
posts = run({"HK-A": True, "HK-B": False}, node_b(port=25562))
check("remark=vless-heal on the sibling must not hijack the port",
      len(posts) == 1 and posts[0]["name"] == "HK-B" and posts[0]["new_public_port"] == 58640)
check("sibling node never submitted", all(p["name"] != "HK-A" for p in posts))

# 3) 没有 vps_id，但 private_port=8443 → 仍能唯一定位到 10919
posts = run({"HK-A": True, "HK-B": False}, node_b(port=25562, vps_id=None, private_port=8443))
check("private_port alone identifies the instance",
      len(posts) == 1 and posts[0]["new_public_port"] == 58640)

# 4) vps_id 和 private_port 都没有 → 不猜，不提交
posts = run({"HK-A": True, "HK-B": False}, node_b(port=25562, vps_id=None, private_port=None))
check("no identity => refuse to guess", posts == [])

print("ALL PASS")
