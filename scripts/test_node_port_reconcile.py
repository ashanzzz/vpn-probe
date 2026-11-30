#!/usr/bin/env python3
"""node_port_reconcile 的身份判定回归测试（离线，不碰真机配置）。

用本机可执行的方式跑：
  python3 scripts/test_node_port_reconcile.py
"""
import importlib.util
import os
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("npr", os.path.join(HERE, "node_port_reconcile.py"))
npr = importlib.util.module_from_spec(spec)
spec.loader.exec_module(npr)

CONFIG = """\
monitor:
  nodes:
    - name: "HK-A"
      url: "vless://uuid-a@216.236.60.76:25562?security=reality&sid=0e5b1408#HK-A"
      is_self: true
      vps_id: "10674"
      public_port: 25562

    - name: "HK-B"
      url: "vless://uuid-b@216.236.60.76:58640?security=reality&sid=3df48fb4#HK-B"
      is_self: true
      vps_id: "10919"
      public_port: 58640
"""

INSTS = [
    {"id": "10674", "ip": "216.236.60.76"},
    {"id": "10919", "ip": "216.236.60.76"},
]
PORTS = {
    "10674": [{"public_port": 25562, "private_port": 443, "remark": "vless-heal"}],
    "10919": [{"public_port": 58640, "private_port": 443, "remark": "vless-heal"}],
}


def stub(online):
    npr.pvm_login = lambda: "tok"
    npr.pvm_instances = lambda token: INSTS
    npr.pvm_ports = lambda token, iid: PORTS.get(str(iid), [])
    npr.probe_online = lambda: online
    fd, path = tempfile.mkstemp(suffix=".yaml")
    os.write(fd, CONFIG.encode())
    os.close(fd)
    npr.CONFIG = path
    return path


def run(online, argv=()):
    path = stub(online)
    sys.argv = ["node_port_reconcile.py"] + list(argv)
    rc = npr.main()
    return rc, open(path).read()


def check(label, cond):
    print(("PASS  " if cond else "FAIL  ") + label)
    if not cond:
        raise SystemExit(1)


# 1) 两条都在线 → 绝不改写（在线即端口可用）
rc, out = run({"HK-A": True, "HK-B": True}, ["--apply"])
check("online nodes are never rewritten", "vless://uuid-b@216.236.60.76:58640" in out)

# 2) 919 掉线且端口被写成兄弟实例的 25562 → 只按自己的 vps_id 纠正回 58640
broken = CONFIG.replace("@216.236.60.76:58640?security", "@216.236.60.76:25562?security")
path = stub({"HK-A": True, "HK-B": False})
open(path, "w").write(broken)
sys.argv = ["node_port_reconcile.py", "--apply"]
rc = npr.main()
fixed = open(path).read()
check("vps_id picks the right sibling mapping (25562 -> 58640)",
      "vless://uuid-b@216.236.60.76:58640" in fixed)
check("sibling node untouched", "vless://uuid-a@216.236.60.76:25562" in fixed)

# 3) 没有 vps_id 且两个实例都可能有该端口 → 不猜，跳过
no_vpsid = broken.replace('      vps_id: "10919"\n', "")
path = stub({"HK-A": True, "HK-B": False})
open(path, "w").write(no_vpsid)
sys.argv = ["node_port_reconcile.py", "--apply"]
npr.main()
kept = open(path).read()
check("missing vps_id with ambiguous owners is left alone",
      "vless://uuid-b@216.236.60.76:25562" in kept)

print("ALL PASS")
